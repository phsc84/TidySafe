// Package ingest is the agent that brings uploads from the iCloud folder into the inbox (SPEC
// §22.4). It runs as the admin user and has a closed action set (I16): copy a completed upload
// into the inbox, rename the original into _ingested/YYYY-MM/, move it from there to the Mac's Trash
// when the user has deleted the document or taken it back, remove its own temp files. Every
// step is journaled by the daemon first (I7); without the daemon the agent does nothing.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/fsx"
)

// callTimeout bounds one socket call; the daemon itself answers "timeout" after 60 s.
const callTimeout = control.HandlerTimeout + 10*time.Second

// Options configure the agent. Loaded is the policy already loaded from PolicyPath.
type Options struct {
	PolicyPath string
	Loaded     *config.Loaded
	Version    string
	Clock      clock.Clock
	Logger     *slog.Logger
	// Call sends a command to the daemon; nil: the control socket of the policy.
	Call func(ctx context.Context, cmd string, args any) (json.RawMessage, error)
	// Lstat is replaceable in tests (dataless files cannot be created there).
	Lstat func(path string) (fsx.Info, error)
	Trash string // "": ~/.Trash
}

// Agent is the ingest agent. It is used by one goroutine.
type Agent struct {
	opts   Options
	p      *config.Policy
	clk    clock.Clock
	log    *slog.Logger
	stamp  policyStamp
	logged map[string]string // topic → last message, so a lasting condition is logged once

	needHello      bool
	reportedSource bool // source_ok of the last hello
	mismatch       bool // the daemon works with other folders
	lastBeat       time.Time
	pending        int
	notDownloaded  int
	left           int // uploads that are not taken over (left.go)

	files    map[string]*fileState // uploads in the folder, by name
	discards map[string]*retry     // originals that could not be moved to the Trash, by path

	hurry time.Time // until then the user waits for an upload (C236)
}

// fileState is what the agent remembers about one upload.
type fileState struct {
	id       fsx.Identity
	seen     time.Time       // id first seen, with its content on this Mac
	since    time.Time       // the same, but again after an attempt that found it changed or not readable
	reported map[string]bool // ingest_deferred reasons already sent
	attempts int             // failed attempts with this id
	next     time.Time       // no attempt before this time
	queued   bool            // ready, but not its turn in the last scan
	other    bool            // no upload: a folder, a symlink or a hard link
}

// backoff after a failed attempt; the last one repeats.
var backoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

type policyStamp struct {
	size  int64
	mtime time.Time
}

func stampOf(path string) policyStamp {
	fi, err := os.Stat(path)
	if err != nil {
		return policyStamp{}
	}
	return policyStamp{fi.Size(), fi.ModTime()}
}

// New returns an agent that says hello in its first round.
func New(o Options) *Agent {
	if o.Clock == nil {
		o.Clock = clock.System{}
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.NewJSONHandler(io.Discard, nil))
	}
	if o.Lstat == nil {
		o.Lstat = fsx.Lstat
	}
	return &Agent{opts: o, p: o.Loaded.Policy, clk: o.Clock, log: o.Logger, stamp: stampOf(o.PolicyPath),
		logged: map[string]string{}, needHello: true, files: map[string]*fileState{}, discards: map[string]*retry{}}
}

// Run works until ctx is cancelled. A file in progress is finished first.
func (a *Agent) Run(ctx context.Context) {
	for {
		a.Round(ctx)
		if !a.pause(ctx) {
			return
		}
	}
}

// Round is one pass of §22.4.3: hello and reconciliation if needed, the upload folder, heartbeat.
func (a *Agent) Round(ctx context.Context) {
	a.reloadPolicy()
	if !a.p.Ingest.Enabled {
		a.say("state", "ingest is disabled in the policy")
		a.needHello = true
		return
	}
	a.say("state", "ingest is enabled")

	unlock, err := a.openSource()
	if errors.Is(err, errLocked) {
		a.say("source", "another ingest agent is running")
		return // the other agent also sends the heartbeats
	}
	if err != nil {
		a.say("source", "upload folder not accessible: "+reason(err))
	} else {
		defer unlock()
		a.say("source", "upload folder accessible")
	}
	sourceOK := err == nil
	if a.needHello || sourceOK != a.reportedSource {
		a.hello(ctx, sourceOK)
	}
	works := sourceOK && !a.mismatch && a.inboxOK()
	if works && !a.needHello {
		a.scan(ctx)
	}
	a.heartbeat(ctx, sourceOK && !a.mismatch, !works)
}

// reloadPolicy follows changes of the policy file like the daemon (§7.4).
func (a *Agent) reloadPolicy() {
	st := stampOf(a.opts.PolicyPath)
	if st == a.stamp {
		return
	}
	a.stamp = st
	l, err := config.Load(a.opts.PolicyPath)
	if err != nil {
		a.log.Error("policy rejected; the previous one stays active", "error", err.Error())
		return
	}
	a.log.Info("policy loaded")
	a.p, a.needHello = l.Policy, true
}

// openSource checks that ingest.source is a readable directory without symlinks and locks it
// against a second agent, which would take this one's temp files for leftovers.
func (a *Agent) openSource() (unlock func(), err error) {
	src := a.p.Ingest.Source
	if err := fsx.CheckCanonical(src); err != nil {
		return nil, err
	}
	f, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	if _, err := f.ReadDir(1); err != nil && !errors.Is(err, io.EOF) { // macOS privacy protection refuses here
		f.Close()
		return nil, err
	}
	if err := lockDir(f); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

func (a *Agent) inboxOK() bool {
	if err := fsx.CheckCanonical(a.p.Paths.Inbox); err != nil { // e.g. the volume is not mounted
		a.say("inbox", "inbox not accessible: "+reason(err))
		return false
	}
	a.say("inbox", "inbox accessible")
	return true
}

// hello registers with the daemon and reconciles what an earlier run left open.
func (a *Agent) hello(ctx context.Context, sourceOK bool) {
	a.needHello = true
	var res control.IngestHelloResult
	if err := a.call(ctx, "ingest_hello", control.IngestHelloArgs{Version: a.opts.Version, SourceOK: sourceOK}, &res); err != nil {
		return
	}
	a.needHello, a.reportedSource, a.lastBeat = false, sourceOK, time.Time{}
	for _, f := range a.files { // a new daemon has forgotten them
		f.reported = map[string]bool{}
	}
	own := control.IngestConfig{Inbox: a.p.Paths.Inbox, Source: a.p.Ingest.Source, DoneSubdir: a.p.Ingest.DoneSubdir}
	if a.mismatch = res.Config != own; a.mismatch {
		a.say("config", "daemon and agent use different folders; restart the daemon after a policy change")
		return
	}
	a.say("config", "daemon and agent use the same folders")
	if sourceOK && a.inboxOK() {
		a.reconcile(ctx, res.Open)
	}
}

// heartbeat says that the agent is there; the answer names the originals to discard. canDiscard: the
// upload folder is there and locked by this agent. blocked: the agent cannot take anything over.
func (a *Agent) heartbeat(ctx context.Context, canDiscard, blocked bool) {
	now := a.clk.Now()
	if !a.lastBeat.IsZero() && now.Sub(a.lastBeat) < a.p.Ingest.HeartbeatInterval.D() {
		return
	}
	var res control.IngestHeartbeatResult
	if a.call(ctx, "ingest_heartbeat", control.IngestHeartbeatArgs{Pending: a.pending, NotDownloaded: a.notDownloaded, Left: a.left, Blocked: blocked}, &res) != nil {
		return // again in the next round
	}
	a.lastBeat = now
	if res.Hello {
		a.needHello = true
	} else if canDiscard {
		a.discard(ctx, res.Discard)
	}
}

// call sends one command and decodes the answer. The call is not cancelled with ctx: once a
// file is started, its result must reach the journal.
func (a *Agent) call(ctx context.Context, cmd string, args, res any) error {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
	defer cancel()
	raw, err := a.sender()(cctx, cmd, args)
	if err == nil && res != nil {
		err = json.Unmarshal(raw, res)
	}
	if err != nil {
		a.say("daemon", "daemon: "+reason(err))
		return err
	}
	a.say("daemon", "daemon answers")
	return nil
}

// sender is how a command gets to the daemon.
func (a *Agent) sender() func(ctx context.Context, cmd string, args any) (json.RawMessage, error) {
	if a.opts.Call != nil {
		return a.opts.Call
	}
	socket := a.p.Control.Socket
	return func(ctx context.Context, cmd string, args any) (json.RawMessage, error) {
		return control.Call(ctx, socket, cmd, args)
	}
}

// result reports the outcome of an intent. If that fails, the intent stays open in the journal
// and the next hello returns it for reconciliation.
func (a *Agent) result(ctx context.Context, r control.IngestResultArgs) error {
	err := a.call(ctx, "ingest_result", r, nil)
	if err != nil {
		a.needHello = true
	}
	return err
}

// stopped looks at the kill switch directly, for steps that need no new intent (I10, I16).
func (a *Agent) stopped() bool {
	_, err := os.Lstat(a.p.Runtime.KillSwitchFile)
	return !errors.Is(err, fs.ErrNotExist)
}

// say logs a message about a topic when it changes. Messages contain no file names (§22.2).
func (a *Agent) say(topic, msg string) {
	if a.logged[topic] != msg {
		a.logged[topic] = msg
		a.log.Info(msg)
	}
}

// reason is an error without paths.
func reason(err error) string {
	var pe *control.Error
	var pathErr *fs.PathError
	var linkErr *os.LinkError
	switch {
	case errors.Is(err, control.ErrUnreachable):
		return "not reachable"
	case errors.As(err, &pe):
		return pe.Error()
	case errors.Is(err, fs.ErrNotExist):
		return "not found"
	case errors.As(err, &pathErr):
		return pathErr.Err.Error()
	case errors.As(err, &linkErr):
		return linkErr.Err.Error()
	case errors.Is(err, fsx.ErrNotCanonical):
		return "not a folder, or reached through a symlink"
	}
	return "unexpected error"
}
