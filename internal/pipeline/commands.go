package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
)

// Handle is the control socket handler (§17.1). Commands run in the worker; commands of later
// milestones answer not_implemented.
func (d *Daemon) Handle(ctx context.Context, c control.Command) (any, error) {
	switch c.Name {
	case "ingest_hello", "ingest_intent", "ingest_result", "ingest_deferred", "ingest_discarded", "ingest_heartbeat":
		fn, err := d.ingestCommand(c)
		if err != nil {
			return nil, err
		}
		return d.submitTo(ctx, d.quick, fn)
	}
	if c.Name == "ingest_wait" { // beside the worker: it only waits
		a, err := neededArgs[control.IngestWaitArgs](c, "arguments")
		if err != nil {
			return nil, err
		}
		return d.ingestWait(ctx, time.Duration(a.MaxMS)*time.Millisecond), nil
	}
	fn, err := d.command(ctx, c)
	if err != nil {
		return nil, err
	}
	return d.submit(ctx, fn)
}

// command returns what the worker does for a command of the user.
func (d *Daemon) command(ctx context.Context, c control.Command) (func() (any, error), error) {
	switch c.Name {
	case "status":
		return d.status, nil
	case "reload":
		return func() (any, error) {
			if err := d.reload("socket"); err != nil {
				return nil, err
			}
			return map[string]any{"fingerprint": d.fingerprint}, nil
		}, nil
	case "resume":
		return func() (any, error) { return d.resume(c.Peer) }, nil
	case "reindex":
		return d.reindex, nil
	case "retry":
		a, err := neededArgs[control.RetryArgs](c, "a file_id")
		return func() (any, error) { return d.retry(a.FileID, c.Peer) }, err
	case "resolve":
		return d.resolveCommand(c)
	case "undo":
		a, err := neededArgs[control.UndoArgs](c, "a target")
		return func() (any, error) { return d.Undo(a.Target, "cli", c.Peer.ActorID()) }, err
	case "index_archive":
		return func() (any, error) { return d.indexArchive(ctx, args[control.IndexArchiveArgs](c)) }, nil
	case "eval_archive":
		return func() (any, error) { return d.evalArchive(ctx, args[control.EvalArchiveArgs](c)) }, nil
	case "rules_read":
		return d.rulesRead, nil
	case "rules_save":
		a, err := neededArgs[control.RulesSaveArgs](c, "arguments")
		return func() (any, error) {
			s, err := d.saveRules([]byte(a.Text), a.Version, c.Peer.ActorID())
			if errors.Is(err, ErrRulesInvalid) {
				err = nil // the problems are the answer
			}
			return s, err
		}, err
	case "run_once":
		return func() (any, error) { return d.runScan("run_once", args[control.RunOnceArgs](c).DryRun), nil }, nil
	}
	return nil, control.Errorf(control.CodeNotImplemented, "%s is not known to this version", c.Name)
}

// args are the arguments of a command that can do without them.
func args[T any](c control.Command) T {
	if a, _ := c.Args.(*T); a != nil {
		return *a
	}
	var none T
	return none
}

// neededArgs are the arguments of a command that needs what.
func neededArgs[T any](c control.Command, what string) (*T, error) {
	a, _ := c.Args.(*T)
	if a == nil {
		return nil, control.Errorf(control.CodeBadRequest, "%s needs %s", c.Name, what)
	}
	return a, nil
}

func (d *Daemon) resolveCommand(c control.Command) (func() (any, error), error) {
	a, err := neededArgs[control.ResolveArgs](c, "arguments")
	if err != nil {
		return nil, err
	}
	var v *ResolveValues
	if len(a.Values) > 0 {
		v = &ResolveValues{}
		dec := json.NewDecoder(bytes.NewReader(a.Values))
		dec.DisallowUnknownFields()
		if err := dec.Decode(v); err != nil {
			return nil, control.Errorf(control.CodeBadRequest, "values: unknown or invalid field")
		}
	}
	return func() (any, error) { return wrapField(d.Resolve(a.ReviewID, a.Action, v, a.Version, c.Peer.ActorID())) }, nil
}

// StatusResult is the status answer (§17.1).
type StatusResult struct {
	Mode          string          `json:"mode"`
	Halted        *HaltState      `json:"halted"`
	KillSwitch    bool            `json:"kill_switch"`
	LastRun       any             `json:"last_run"` // M1
	Counts        map[string]int  `json:"counts"`
	Attention     []AttentionItem `json:"attention"`
	UnseenNotable int             `json:"unseen_notable"`
	LastSeq       int64           `json:"last_seq"`
	LastHash      string          `json:"last_hash"`
	Fingerprint   string          `json:"fingerprint"`
	IndexOK       bool            `json:"index_ok"`
	Ingest        *IngestStatus   `json:"ingest"` // null if ingest is disabled
}

// AttentionItem is one active attention row.
type AttentionItem struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Since    string `json:"since"`
	Detail   string `json:"detail,omitempty"`
}

func (d *Daemon) status() (any, error) {
	d.checkKillSwitch()
	seq, hash := d.j.Tail()
	s := StatusResult{
		Mode: d.cfg.Policy.Runtime.Mode, Halted: d.halted, KillSwitch: d.killSwitch,
		Counts: map[string]int{}, Attention: []AttentionItem{}, LastSeq: seq, LastHash: hash,
		Fingerprint: d.fingerprint, IndexOK: !d.indexBroken, Ingest: d.ingestStatus(),
	}
	if d.indexBroken {
		return s, nil // the index cannot be trusted; journal tail and halt state are still exact
	}
	err := d.rows(`SELECT kind, severity, since, COALESCE(detail, '') FROM attention ORDER BY severity, kind`, nil, func(scan func(...any) error) error {
		var a AttentionItem
		err := scan(&a.Kind, &a.Severity, &a.Since, &a.Detail)
		s.Attention = append(s.Attention, a)
		return err
	})
	if err != nil {
		return nil, err
	}
	lastSeen, err := SeenSeq(d.ix.DB())
	if err != nil {
		return nil, err
	}
	if _, err := d.find(`SELECT COUNT(*) FROM events WHERE notable = 1 AND seq > ?`, []any{lastSeen}, &s.UnseenNotable); err != nil {
		return nil, err
	}
	err = d.rows(`SELECT status, COUNT(*) FROM files GROUP BY status`, nil, func(scan func(...any) error) error {
		var st string
		var n int
		err := scan(&st, &n)
		s.Counts[st] = n
		return err
	})
	return s, err
}

// resume leaves the halted state (§12.6): no kill switch; after journal or index problems the
// journal and the index must agree again (run reindex first). Logged with the user as actor.
func (d *Daemon) resume(peer control.Peer) (any, error) {
	d.checkKillSwitch()
	if d.killSwitch {
		return nil, control.Errorf(control.CodeKillSwitch, "the kill-switch file is present; it must be removed first (the CLI command tidysafe resume does that)")
	}
	if d.halted == nil {
		return map[string]any{"halted": false}, nil
	}
	if d.journalBroken {
		return nil, control.Errorf(control.CodeConflict, "the journal failed; restart the daemon after fixing the cause")
	}
	if d.indexBroken {
		jseq, jhash := d.j.Tail()
		if _, err := d.ix.SyncWithJournal(d.auditDir, jseq, jhash); err != nil {
			return nil, control.Errorf(control.CodeConflict, "journal and index disagree; run tidysafe reindex first")
		}
		d.indexBroken = false
		d.endAttention("chain_mismatch", "critical")
	}
	d.seedRate()
	if err := d.finishMoves(); err != nil {
		return nil, err
	}
	since := d.halted.Since
	if err := removeHalt(d.stateDir); err != nil {
		return nil, err
	}
	d.halted = nil
	d.errorCount = 0
	if _, err := d.appendAs(journal.Event{Actor: journal.ActorUser, ActorID: peer.ActorID(), Data: event.Resumed{HaltedSince: since}}); err != nil {
		return nil, err
	}
	return map[string]any{"halted": false}, nil
}

// finishMoves examines the moves without a result before the daemon goes on (§12.5). If one cannot be
// examined yet, the daemon stays halted with its reason. One that is found missing or in conflict gets its
// result and a new reason, which the user has to resume once more after looking into it.
func (d *Daemon) finishMoves() error {
	if d.run == nil || d.indexBroken {
		return nil
	}
	old := d.halted
	d.halted = nil // so that recover can halt with its own reason
	d.recover()
	if d.halted == nil {
		d.halted = old
		return nil
	}
	return control.Errorf(control.CodeConflict, "still halted: %s; run tidysafe status", d.halted.Reason)
}

// reindex rebuilds the index from the journal (§16.3). The old database is kept as .bak-<ts>.
// It does not resume a halted daemon; that stays the user's decision.
func (d *Daemon) reindex() (any, error) {
	if d.journalBroken {
		return nil, control.Errorf(control.CodeConflict, "the journal failed; restart the daemon first")
	}
	d.closeRead() // an open reader would keep the old -wal file in use
	defer d.openRead()
	d.ix.Close()
	ix, err := index.Rebuild(d.dbPath, d.auditDir, d.clk.Now())
	if err != nil {
		d.indexBroken = true
		if reopened, oerr := index.Open(d.dbPath); oerr == nil {
			d.ix, d.apply = reopened, reopened.Apply
		}
		d.halt(HaltIndexFailure, "reindex")
		return nil, fmt.Errorf("reindex: %w", err)
	}
	d.ix, d.apply = ix, ix.Apply
	seq, hash, _ := ix.Tail()
	jseq, jhash := d.j.Tail()
	if seq != jseq || hash != jhash {
		d.indexBroken = true
		return nil, control.Errorf(control.CodeInternal, "rebuilt index does not end at the journal tail")
	}
	wasBroken := d.indexBroken
	d.indexBroken = false
	if wasBroken {
		d.setAttention("chain_mismatch", false, "critical", "")
	} else {
		d.endAttention("chain_mismatch", "critical")
	}
	seq, _, _ = d.ix.Tail()
	return map[string]any{"last_seq": seq}, nil
}

func (d *Daemon) attentionActive(kind string) bool {
	return one[int](d, `SELECT COUNT(*) FROM attention WHERE kind = ?`, kind) > 0
}

// endAttention ends an item whose cause is gone, also one from before the start (C176).
func (d *Daemon) endAttention(kind, severity string) {
	if !d.indexBroken && d.attentionActive(kind) {
		d.setAttention(kind, false, severity, "")
	}
}

// reload re-reads the policy (§7.4). An invalid policy keeps the old one and logs
// config_rejected with attention; a valid one logs config_loaded and, if the mode changed,
// mode_changed. Paths, the control socket, the secrets file and ui.bind need a restart.
func (d *Daemon) reload(trigger string) error {
	d.policyStamp = statStamp(d.opts.PolicyPath)
	l, err := config.Load(d.opts.PolicyPath)
	if err == nil {
		err = restartOnly(d.cfg.Policy, l.Policy)
	}
	if err == nil && l.Policy.Runtime.Mode != d.cfg.Policy.Runtime.Mode {
		err = archiveWritable(l.Policy)
	}
	if err == nil {
		err = d.categoriesInUse(l.Policy)
	}
	if err != nil {
		d.appendEvent("", event.ConfigRejected{File: d.opts.PolicyPath, Error: err.Error()})
		if !d.configBad {
			d.setAttention("config_rejected", true, "critical", "policy")
			d.configBad = true
		}
		return control.Errorf(control.CodeBadRequest, "policy rejected; the previous policy stays active: %v", err)
	}
	oldMode := d.cfg.Policy.Runtime.Mode
	if d.cfg.Policy.Ingest != l.Policy.Ingest {
		d.ingest.hello = false // the agent compares its settings again (§22.4.3)
	}
	if d.run != nil && !sameCategories(d.cfg.Policy, l.Policy) {
		d.rulesStamp = stamp{} // the rules file is read again: it may only be valid with the new ones (C183)
	}
	if d.run != nil && (!maps.Equal(d.cfg.Policy.Accounts, l.Policy.Accounts) || !maps.Equal(d.cfg.Policy.Clients, l.Policy.Clients) ||
		!maps.Equal(d.cfg.Policy.Contracts, l.Policy.Contracts)) {
		d.run.keys = keyCheck{due: true} // whose the documents are (C253)
	}
	d.cfg = l
	d.applySettings()
	if err := d.logConfigLoaded(trigger); err != nil {
		return err
	}
	if l.Policy.Runtime.Mode != oldMode {
		d.appendEvent("", event.ModeChanged{From: oldMode, To: l.Policy.Runtime.Mode})
	}
	d.endAttention("config_rejected", "critical")
	d.configBad = false
	return nil
}

// errRestartRequired: a reload changed settings that are only read at start.
var errRestartRequired = errors.New("paths, control, secrets or ui.bind changed; restart the daemon to apply them")

func restartOnly(old, new *config.Policy) error {
	if !reflect.DeepEqual(old.Paths, new.Paths) || !reflect.DeepEqual(old.Control, new.Control) || old.Secrets != new.Secrets || old.UI.Bind != new.UI.Bind {
		return errRestartRequired
	}
	return nil
}

// categoriesInUse refuses a policy without a category that a rule files into (SPEC-mac, *Extending the
// set*): the rule would only make errors, and the next start would be refused (S12). A rules file that
// is changed already and fits the new policy is fine; the next scan reads it (C183).
func (d *Daemon) categoriesInUse(p *config.Policy) error {
	if d.run == nil || d.run.rules == nil {
		return nil
	}
	for _, r := range d.run.rules.File.Rules {
		if _, ok := p.Categories[r.Set.Category]; ok {
			continue
		}
		if _, err := checkRulesFile(filepath.Join(p.Paths.RulesRepo, RulesFile), p); err != nil {
			return fmt.Errorf("the rule %s files into the category %q, which the policy does not have any more; change the rule first", r.ID, r.Set.Category)
		}
		return nil
	}
	return nil
}

func sameCategories(a, b *config.Policy) bool {
	if len(a.Categories) != len(b.Categories) {
		return false
	}
	for id := range a.Categories {
		if _, ok := b.Categories[id]; !ok {
			return false
		}
	}
	return true
}

// Reload re-reads the policy; call it through Do (worker only).
func (d *Daemon) Reload(trigger string) error { return d.reload(trigger) }

// wrapField turns form validation errors into bad_request for the socket (the UI maps
// FieldErrors to 422 itself).
func wrapField(r ResolveResult, err error) (any, error) {
	var fe FieldErrors
	if errors.As(err, &fe) {
		return nil, control.Errorf(control.CodeBadRequest, "%s", fe.Error())
	}
	return r, err
}
