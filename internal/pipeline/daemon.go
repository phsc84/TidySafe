// Package pipeline is the daemon: the worker that owns the journal and the index (§5.2), the
// halted state and kill switch (§12.6, I9, I10), reload (§7.4), health (§5.2) and the commands of
// the control socket. The run loop (§8.1, run.go) scans the inbox on every tick.
package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/llm"
)

// Options configure a daemon. Loaded is the policy already loaded from PolicyPath (S1).
type Options struct {
	PolicyPath     string
	Loaded         *config.Loaded
	Version        string
	Clock          clock.Clock
	Logger         *slog.Logger
	Prober         Prober        // nil: the real probes, with the policy in force
	Proposer       Proposer      // nil: the model server of the policy
	HealthInterval time.Duration // 0: 60 s (§5.2)
	StopTimeout    time.Duration // 0: 30 s (§6.4)
	IndexSlice     time.Duration // 0: 20 s per index_archive call; negative: one file (tests)
	NoSocket       bool          // tests that call Handle directly
	NoHealthLoop   bool          // tests that apply probes themselves
	SkipChecks     bool          // tests of the worker mechanics only; never in production
	Self           string        // tidysafe binary for internal-exec; "" = os.Executable (tests set the test binary)
	CheckVolume    func() error  // replaces the executor's volume check (tests on non-archive volumes)
}

// journalWriter is the part of *journal.Journal the daemon uses (replaceable in tests).
type journalWriter interface {
	Append(journal.Event) (journal.Record, error)
	Tail() (int64, string)
	Close() error
}

// Daemon is a running TidySafe daemon.
type Daemon struct {
	opts     Options
	cfg      *config.Loaded
	clk      clock.Clock
	log      *slog.Logger
	prober   Prober
	stateDir string
	auditDir string
	dbPath   string

	j     journalWriter
	ix    *index.Index
	apply func(journal.Record) error // ix.Apply; replaceable in tests

	// Worker-owned state.
	halted        *HaltState
	journalBroken bool
	indexBroken   bool
	killSwitch    bool
	killKnown     bool
	modelDigest   string
	fingerprint   string
	fingerprintOf config.FingerprintInput
	policyStamp   stamp
	configBad     bool
	health        map[string]componentState
	errorCount    int // consecutive per-file errors (circuit breaker, §12.6); reset by resume

	// Run loop state (§8.1–§8.3), worker-owned.
	run            *runner
	rulesStamp     stamp
	rulesSHA256    string
	senderKey      []byte
	pendingRun     string // run id of the current scan, before its first event
	pendingTrigger string
	currentRun     string // run id once run_started was journaled

	// What other goroutines read (view.go).
	view       atomic.Pointer[View]
	readMu     sync.RWMutex
	readDB     *sql.DB
	started    time.Time
	diskFreeMB uint64

	ingest ingestState // what the daemon knows about the ingest agent (§22.4)

	attentionCounts map[string]int // by kind, of the last attentionTick

	queue   chan job
	quick   chan job        // ingest commands and page images: also served between two files of a scan (§8.1)
	probes  chan job        // health results: nobody waits for them, so they interrupt nothing (C234)
	look    chan struct{}   // the user asks the ingest agent to look into the upload folder now (C236)
	again   chan struct{}   // a scan is due at once: one made way for the user's commands, or the agent has brought a file
	ctx     context.Context // ends with Run
	srv     *control.Server
	stopped chan struct{}
}

type job struct {
	fn    func() (any, error)
	reply chan jobResult
}

type jobResult struct {
	v   any
	err error
}

type stamp struct {
	size  int64
	mtime time.Time
}

func statStamp(path string) stamp {
	fi, err := os.Stat(path)
	if err != nil {
		return stamp{}
	}
	return stamp{size: fi.Size(), mtime: fi.ModTime()}
}

func (d *Daemon) closeStores() {
	d.closeRead()
	if d.ix != nil {
		d.ix.Close()
	}
	if d.j != nil {
		d.j.Close()
	}
}

// Run runs the worker, the health goroutine and the control socket until ctx is cancelled.
// Then it finishes the current step (at most StopTimeout), logs daemon_stopped with reason and
// closes everything (§6.4).
func (d *Daemon) Run(ctx context.Context, reason func() string) error {
	d.ctx = ctx
	if d.srv != nil {
		go d.srv.Serve()
	}
	hctx, hcancel := context.WithCancel(ctx)
	defer hcancel()
	if !d.opts.NoHealthLoop {
		go d.healthLoop(hctx)
	}

	interval := d.cfg.Policy.Runtime.ScanInterval.D()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		for {
			select {
			case <-ctx.Done():
				return
			case jb := <-d.queue:
				d.runJob(jb)
			case jb := <-d.quick:
				d.runJob(jb)
			case jb := <-d.probes:
				d.runJob(jb)
			case <-tick.C:
				d.guarded("scan", d.tick)
			case <-d.again:
				for waiting := true; waiting; { // first what the user asked for
					select {
					case jb := <-d.queue:
						d.runJob(jb)
					default:
						waiting = false
					}
				}
				d.guarded("scan", func() {
					d.runScan("timer", false)
					d.attentionTick()
					d.publish()
				})
			}
			interval = d.scanInterval(tick, interval)
		}
	}()
	<-ctx.Done()
	if d.srv != nil {
		d.srv.Close() // no new commands
	}
	select {
	case <-workerDone:
	case <-time.After(d.opts.StopTimeout):
		d.log.Error("worker did not stop in time", "timeout", d.opts.StopTimeout.String())
	}
	sig := "context"
	if reason != nil {
		sig = reason()
	}
	d.appendEvent("", event.DaemonStopped{Signal: sig})
	d.closeStores()
	close(d.stopped)
	return nil
}

func (d *Daemon) runJob(jb job) {
	defer func() {
		if r := recover(); r != nil {
			d.panicked("command", r)
			jb.reply <- jobResult{err: control.Errorf(control.CodeInternal, "command failed")}
		}
	}()
	v, err := jb.fn()
	d.publish() // before the answer: the next page shows the result
	jb.reply <- jobResult{v: v, err: err}
}

// submit runs fn in the worker and waits for its result (§5.2).
func (d *Daemon) submit(ctx context.Context, fn func() (any, error)) (any, error) {
	return d.submitTo(ctx, d.queue, fn)
}

// submitChange is submit for what the user does with documents in the window. The attention items are
// evaluated before the answer, so the next page does not show one that has just ended (C202).
func (d *Daemon) submitChange(ctx context.Context, fn func() (any, error)) (any, error) {
	return d.submit(ctx, func() (any, error) {
		v, err := fn()
		if err == nil {
			d.attentionTick()
		}
		return v, err
	})
}

// runQuick runs the ingest commands that are waiting, so the agent does not time out during a
// long scan. They move nothing and do not depend on the scan. Worker only.
func (d *Daemon) runQuick() {
	for {
		select {
		case jb := <-d.quick:
			d.runJob(jb)
		default:
			return
		}
	}
}

// beside runs fn, which only reads, and serves the quick commands meanwhile: the ingest agent and page images
// do not wait for a document that takes minutes to read (C234). Worker only.
func (d *Daemon) beside(fn func()) {
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		fn()
	}()
	for {
		select {
		case r := <-done:
			if r != nil {
				panic(r) // the worker deals with it
			}
			return
		case jb := <-d.quick:
			d.runJob(jb)
		}
	}
}

func (d *Daemon) submitTo(ctx context.Context, queue chan job, fn func() (any, error)) (any, error) {
	jb := job{fn: fn, reply: make(chan jobResult, 1)}
	select {
	case queue <- jb:
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
		return nil, control.Errorf(control.CodeBusy, "the worker queue is full")
	}
	select {
	case r := <-jb.reply:
		return r.v, r.err
	case <-ctx.Done():
		return nil, ctx.Err() // the command still completes in the worker
	}
}

// Do runs fn in the worker. Tests and the CLI's in-process paths use it.
func (d *Daemon) Do(ctx context.Context, fn func() (any, error)) (any, error) {
	return d.submit(ctx, fn)
}

// tick is the scan-interval step (§8.1): state checks, the inbox scan, then the archive
// reconciliation when it is due (§12.7).
func (d *Daemon) tick() {
	defer d.publish()
	d.checkKillSwitch()
	if st := statStamp(d.opts.PolicyPath); st != d.policyStamp {
		d.reload("file_change")
	}
	d.runScan("timer", false)
	d.purgeTick()
	d.cacheTick()
	d.syncTick()
	d.runQuick() // a waiting heartbeat counts before the check
	d.ingestTick()
	d.attentionTick()
}

func (d *Daemon) healthLoop(ctx context.Context) {
	t := time.NewTicker(d.opts.HealthInterval)
	defer t.Stop()
	probe := func() {
		defer func() { // tried again at the next interval; the last result stays
			if r := recover(); r != nil {
				d.log.Error("health probe panicked", "reason", fmt.Sprintf("%T", r))
			}
		}()
		r := runProbes(ctx, d.prober)
		d.submitTo(ctx, d.probes, func() (any, error) { d.applyHealth(r); return nil, nil })
	}
	for {
		probe()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// appendEvent journals an event and projects it into the index. A journal failure halts with
// journal_failure, an index failure with index_failure (I7). After an index failure the journal
// keeps being written; the index is repaired by catch-up or reindex.
func (d *Daemon) appendEvent(fileID string, data event.Data) (journal.Record, error) {
	return d.appendAs(journal.Event{Actor: journal.ActorDaemon, FileID: fileID, Data: data})
}

func (d *Daemon) appendAs(ev journal.Event) (journal.Record, error) {
	if d.journalBroken {
		return journal.Record{}, errors.New("pipeline: journal unavailable")
	}
	if ev.Data == nil {
		ev.Data = map[string]any{}
	}
	rec, err := d.j.Append(ev)
	if err != nil {
		d.journalBroken = true
		d.log.Error("journal append failed", "event", ev.Event, "error", err.Error())
		d.halt(HaltJournalFailure, "append")
		return journal.Record{}, err
	}
	if !d.indexBroken {
		if err := d.apply(rec); err != nil {
			d.indexBroken = true
			d.log.Error("index apply failed", "seq", rec.Seq, "error", err.Error())
			d.halt(HaltIndexFailure, "apply")
		}
	}
	return rec, nil
}

// halt enters the persistent halted state (§12.6): halted event (if the journal works),
// halt.json written atomically. Halting again while halted changes nothing.
func (d *Daemon) halt(reason, detail string) {
	if d.halted != nil {
		return
	}
	h := HaltState{Reason: reason, Since: d.clk.Now().UTC().Format(journal.TimeLayout), Detail: detail}
	d.halted = &h // set first: appendEvent below may fail and must not recurse
	if rec, err := d.appendEvent("", event.Halted{Reason: reason, Detail: detail}); err == nil {
		h.Seq = rec.Seq
	}
	if err := writeHalt(d.stateDir, h); err != nil {
		d.log.Error("cannot write halt.json", "error", err.Error())
	}
	d.log.Error("halted", "reason", reason, "detail", detail)
	d.publish()
}

// haltOfJournal is the halt that the journal has without a resumed after it, if halt.json is not there: it
// could not be written, or was deleted. Only the user ends a halt (I9, C151).
func (d *Daemon) haltOfJournal() *HaltState {
	h := HaltState{Detail: "halt.json was missing"}
	if !d.row(`SELECT COALESCE(detail, 'unknown'), since, seq FROM attention WHERE kind = 'halted'`, nil, &h.Reason, &h.Since, &h.Seq) {
		return d.halted // nil, or the index could not be read
	}
	if err := writeHalt(d.stateDir, h); err != nil {
		d.log.Error("cannot write halt.json", "error", err.Error())
	}
	return &h
}

// Halted returns the halted state (nil when not halted). Worker only.
func (d *Daemon) Halted() *HaltState { return d.halted }

// checkKillSwitch logs kill_switch once per change (§19.3, I10).
func (d *Daemon) checkKillSwitch() {
	present := killSwitchPresent(d.cfg.Policy.Runtime.KillSwitchFile)
	if d.killKnown && present == d.killSwitch {
		return
	}
	wasKnown := d.killKnown
	d.killSwitch, d.killKnown = present, true
	if present || wasKnown || !d.indexBroken && d.attentionActive("kill_switch") { // removed while TidySafe was not running (C181)
		d.appendEvent("", event.KillSwitch{Present: present})
	}
}

// logConfigLoaded computes the fingerprint and logs config_loaded (§7.4, §8.5).
func (d *Daemon) logConfigLoaded(trigger string) error {
	l := d.cfg.Policy.Classification.LLM
	in := config.FingerprintInput{
		PolicySHA256: d.cfg.SHA256, RulesSHA256: d.rulesSHA256, Provider: l.Provider, Model: l.Model,
		ModelDigest: d.modelDigest, PromptSHA256: llm.PromptSHA256, TidysafeVersion: d.opts.Version,
	}
	fp, err := config.Fingerprint(in)
	if err != nil {
		return err
	}
	d.fingerprint, d.fingerprintOf = fp, in
	d.appendEvent("", event.ConfigLoaded{PolicySHA256: d.cfg.SHA256, RulesSHA256: d.rulesSHA256, Mode: d.cfg.Policy.Runtime.Mode,
		Model: l.Model, ModelDigest: d.modelDigest, PromptSHA256: llm.PromptSHA256, Fingerprint: fp, Trigger: trigger})
	return nil
}

// Stopped is closed when Run has finished.
func (d *Daemon) Stopped() <-chan struct{} { return d.stopped }
