package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/secrets"
)

// Start opens journal and index, verifies them against each other, prepares state_dir and
// logs daemon_started and config_loaded. It does not run the worker; call Run.
func Start(opts Options) (*Daemon, error) {
	if opts.Loaded == nil {
		return nil, errors.New("pipeline: no policy")
	}
	opts.fillDefaults()
	stateDir := opts.Loaded.Policy.Paths.StateDir
	d := &Daemon{
		opts: opts, cfg: opts.Loaded, clk: opts.Clock, log: opts.Logger, prober: opts.Prober,
		stateDir: stateDir, auditDir: filepath.Join(stateDir, "audit"),
		dbPath: filepath.Join(stateDir, "tidysafe.db"),
		health: map[string]componentState{}, queue: make(chan job, 64), quick: make(chan job, 64), stopped: make(chan struct{}),
		again: make(chan struct{}, 1), probes: make(chan job, 1), look: make(chan struct{}, 1), ctx: context.Background(), attentionCounts: map[string]int{},
	}
	if d.prober == nil {
		d.prober = defaultProber{policy: d.policyInForce}
	}
	if err := d.prepareState(); err != nil {
		return nil, err
	}
	if err := d.openStores(); err != nil {
		return nil, err
	}
	if err := d.begin(); err != nil {
		d.closeStores()
		return nil, err
	}
	return d, nil
}

func (o *Options) fillDefaults() {
	if o.Clock == nil {
		o.Clock = clock.System{}
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.NewJSONHandler(io.Discard, nil))
	}
	if o.HealthInterval == 0 {
		o.HealthInterval = time.Minute
	}
	if o.IndexSlice == 0 {
		o.IndexSlice = indexSlice
	}
	if o.StopTimeout == 0 {
		o.StopTimeout = 30 * time.Second
	}

}

// prepareState makes the folders below state_dir, refuses to start if a check fails, and reads the
// sender key.
func (d *Daemon) prepareState() error {
	// state_dir itself is never created (S2, App. J.1 step 3); its subdirectories are.
	if fi, err := os.Stat(d.stateDir); err == nil && fi.IsDir() {
		for _, sub := range []string{"audit", "log", "tmp"} {
			if err := os.MkdirAll(filepath.Join(d.stateDir, sub), 0o700); err != nil {
				return fmt.Errorf("pipeline: %w", err)
			}
		}
	}
	if !d.opts.SkipChecks {
		results := RunChecks(CheckEnv{PolicyPath: d.opts.PolicyPath, Loaded: d.cfg, UID: os.Getuid()})
		if failed := Refusing(results); len(failed) > 0 {
			return &CheckError{Failed: failed} // §6.7: refuse start
		}
	}
	if err := cleanTmp(d.stateDir); err != nil {
		return err
	}
	key, _, err := secrets.EnsureSenderKey(d.stateDir, os.Getuid(), nil)
	if err != nil {
		return err // §10.8: created at first start, checked afterwards
	}
	d.senderKey = key
	return nil
}

// openStores opens the journal and the index; neither stays open after an error.
func (d *Daemon) openStores() error {
	j, repair, err := journal.Open(d.auditDir, d.clk)
	if err != nil {
		return fmt.Errorf("pipeline: journal: %w", err) // S7: without a journal nothing starts
	}
	d.j = j
	if repair != nil {
		d.log.Warn("journal tail repaired", "bytes", repair.Bytes, "saved_as", repair.SavedAs)
	}
	ix, err := index.Open(d.dbPath)
	if err != nil {
		j.Close()
		return fmt.Errorf("pipeline: index: %w", err)
	}
	d.ix, d.apply = ix, ix.Apply
	return nil
}

// begin brings the index up to the journal, journals the start, recovers open intents and opens
// the control socket. A journal and an index that disagree halt the daemon; it still answers.
func (d *Daemon) begin() (err error) {
	if d.halted, err = readHalt(d.stateDir); err != nil {
		return err
	}
	jseq, jhash := d.j.Tail()
	res, syncErr := d.ix.SyncWithJournal(d.auditDir, jseq, jhash)
	if syncErr != nil {
		d.indexBroken = true // never project into a mismatched index
		d.log.Error("journal and index disagree", "error", syncErr.Error())
	} else if res.Replayed > 0 {
		d.log.Info("index caught up with the journal", "records", res.Replayed)
	}

	d.started = d.clk.Now()
	d.ingest = ingestState{lastSign: d.started, deferred: map[string]bool{}}

	d.modelDigest = d.cfg.Policy.Classification.LLM.ModelDigest
	if info, err := d.prober.LLM(context.Background()); err == nil && d.modelDigest == "" {
		d.modelDigest = info.Digest // S11 at start; the health goroutine keeps probing
	}
	d.policyStamp = statStamp(d.opts.PolicyPath)
	d.appendEvent("", event.DaemonStarted{Version: d.opts.Version, GoVersion: runtime.Version(), PID: os.Getpid()})
	if err := d.initRun(); err != nil {
		return err
	}
	if err := d.logConfigLoaded("start"); err != nil {
		return err
	}
	if syncErr != nil {
		var me *index.MismatchError
		detail := "chain_mismatch"
		if errors.As(syncErr, &me) {
			detail = me.Detail
		}
		d.setAttention("chain_mismatch", true, "critical", detail)
		d.halt(HaltChainMismatch, detail)
	} else {
		d.endAttention("chain_mismatch", "critical")
	}
	d.endAttention("config_rejected", "critical") // the policy in force is the one in the file
	if d.halted == nil && !d.indexBroken {
		d.halted = d.haltOfJournal()
	}
	if d.halted != nil {
		d.log.Warn("daemon is halted", "reason", d.halted.Reason)
	}
	d.checkKillSwitch()
	d.seedRate()
	if d.halted == nil && !d.indexBroken && !d.journalBroken {
		d.recover()                                   // §8.1, §12.5: open intents before the first scan
		if err := d.dropWrongAccounts(); err != nil { // tried again at the next start
			d.log.Error("keys of own accounts not checked", "error", err.Error())
		}
	}
	d.openRead()
	d.publish()

	if d.opts.NoSocket {
		return nil
	}
	c := d.cfg.Policy.Control
	d.srv, err = control.Listen(c.Socket, c.AllowedUIDs, d.Handle)
	return err
}
