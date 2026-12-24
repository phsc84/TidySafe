// Package pipeline is the daemon: the worker that owns the journal and the index (§5.2), the
// halted state and kill switch (§12.6, I9, I10), reload (§7.4), health (§5.2) and the commands of
// the control socket. The run loop (§8.1, run.go) scans the inbox on every tick.
package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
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
	"github.com/phsc84/tidysafe/internal/secrets"
)

// Options configure a daemon. Loaded is the policy already loaded from PolicyPath (S1).
type Options struct {
	PolicyPath     string
	Loaded         *config.Loaded
	Version        string
	Clock          clock.Clock
	Logger         *slog.Logger
	Prober         Prober        // nil: NewProber(policy)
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
	again   chan struct{}   // a scan made way for the user's commands and has to go on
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

// Start opens journal and index, verifies them against each other, prepares state_dir and
// logs daemon_started and config_loaded. It does not run the worker; call Run.
func Start(opts Options) (*Daemon, error) {
	if opts.Loaded == nil {
		return nil, errors.New("pipeline: no policy")
	}
	if opts.Clock == nil {
		opts.Clock = clock.System{}
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewJSONHandler(io.Discard, nil))
	}
	if opts.HealthInterval == 0 {
		opts.HealthInterval = time.Minute
	}
	if opts.IndexSlice == 0 {
		opts.IndexSlice = indexSlice
	}
	if opts.StopTimeout == 0 {
		opts.StopTimeout = 30 * time.Second
	}
	p := opts.Loaded.Policy
	if opts.Prober == nil {
		opts.Prober = NewProber(p)
	}
	d := &Daemon{
		opts: opts, cfg: opts.Loaded, clk: opts.Clock, log: opts.Logger, prober: opts.Prober,
		stateDir: p.Paths.StateDir, auditDir: filepath.Join(p.Paths.StateDir, "audit"),
		dbPath: filepath.Join(p.Paths.StateDir, "tidysafe.db"),
		health: map[string]componentState{}, queue: make(chan job, 64), quick: make(chan job, 64), stopped: make(chan struct{}),
		again: make(chan struct{}, 1), ctx: context.Background(), attentionCounts: map[string]int{},
	}
	// state_dir itself is never created (S2, App. J.1 step 3); its subdirectories are.
	if fi, err := os.Stat(d.stateDir); err == nil && fi.IsDir() {
		for _, sub := range []string{"audit", "log", "tmp"} {
			if err := os.MkdirAll(filepath.Join(d.stateDir, sub), 0o700); err != nil {
				return nil, fmt.Errorf("pipeline: %w", err)
			}
		}
	}
	if !opts.SkipChecks {
		results := RunChecks(CheckEnv{PolicyPath: opts.PolicyPath, Loaded: opts.Loaded, UID: os.Getuid()})
		if failed := Refusing(results); len(failed) > 0 {
			return nil, &CheckError{Failed: failed} // §6.7: refuse start
		}
	}
	if err := cleanTmp(d.stateDir); err != nil {
		return nil, err
	}
	key, _, err := secrets.EnsureSenderKey(d.stateDir, os.Getuid(), nil)
	if err != nil {
		return nil, err // §10.8: created at first start, checked afterwards
	}
	d.senderKey = key
	j, repair, err := journal.Open(d.auditDir, d.clk)
	if err != nil {
		return nil, fmt.Errorf("pipeline: journal: %w", err) // S7: without a journal nothing starts
	}
	d.j = j
	if repair != nil {
		d.log.Warn("journal tail repaired", "bytes", repair.Bytes, "saved_as", repair.SavedAs)
	}
	ix, err := index.Open(d.dbPath)
	if err != nil {
		j.Close()
		return nil, fmt.Errorf("pipeline: index: %w", err)
	}
	d.ix, d.apply = ix, ix.Apply

	if d.halted, err = readHalt(d.stateDir); err != nil {
		d.closeStores()
		return nil, err
	}
	jseq, jhash := j.Tail()
	res, syncErr := ix.SyncWithJournal(d.auditDir, jseq, jhash)
	if syncErr != nil {
		d.indexBroken = true // never project into a mismatched index
		d.log.Error("journal and index disagree", "error", syncErr.Error())
	} else if res.Replayed > 0 {
		d.log.Info("index caught up with the journal", "records", res.Replayed)
	}

	d.started = d.clk.Now()
	d.ingest = ingestState{lastSign: d.started, deferred: map[string]bool{}}

	d.modelDigest = p.Classification.LLM.ModelDigest
	if info, err := d.prober.LLM(context.Background()); err == nil && d.modelDigest == "" {
		d.modelDigest = info.Digest // S11 at start; the health goroutine keeps probing
	}
	d.policyStamp = statStamp(opts.PolicyPath)
	d.appendEvent("", event.DaemonStarted{Version: opts.Version, GoVersion: runtime.Version(), PID: os.Getpid()})
	if err := d.initRun(); err != nil {
		d.closeStores()
		return nil, err
	}
	if err := d.logConfigLoaded("start"); err != nil {
		d.closeStores()
		return nil, err
	}
	if syncErr != nil {
		var me *index.MismatchError
		detail := "chain_mismatch"
		if errors.As(syncErr, &me) {
			detail = me.Detail
		}
		d.setAttention("chain_mismatch", true, "critical", detail)
		d.halt(HaltChainMismatch, detail)
	}
	if d.halted == nil && !d.indexBroken {
		d.halted = d.haltOfJournal()
	}
	if d.halted != nil {
		d.log.Warn("daemon is halted", "reason", d.halted.Reason)
	}
	d.checkKillSwitch()
	if d.halted == nil {
		d.startRecovery() // §8.1, §12.5: open intents before the first scan
	}
	d.openRead()
	d.publish()

	if !opts.NoSocket {
		srv, err := control.Listen(p.Control.Socket, p.Control.AllowedUIDs, d.Handle)
		if err != nil {
			d.closeStores()
			return nil, err
		}
		d.srv = srv
	}
	return d, nil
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

	tick := time.NewTicker(d.cfg.Policy.Runtime.ScanInterval.D())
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
		d.submit(ctx, func() (any, error) { d.applyHealth(r); return nil, nil })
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
	if present || wasKnown {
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
