package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/journal"
)

// Handle is the control socket handler (§17.1). Commands run in the worker; commands of later
// milestones answer not_implemented.
func (d *Daemon) Handle(ctx context.Context, c control.Command) (any, error) {
	var fn func() (any, error)
	switch c.Name {
	case "status":
		fn = d.status
	case "reload":
		fn = func() (any, error) {
			if err := d.reload("socket"); err != nil {
				return nil, err
			}
			return map[string]any{"fingerprint": d.fingerprint}, nil
		}
	case "resume":
		fn = func() (any, error) { return d.resume(c.Peer) }
	case "reindex":
		fn = d.reindex
	case "retry":
		a, _ := c.Args.(*control.RetryArgs)
		if a == nil {
			return nil, control.Errorf(control.CodeBadRequest, "retry needs a file_id")
		}
		fn = func() (any, error) { return d.retry(a.FileID, c.Peer) }
	case "resolve":
		a, _ := c.Args.(*control.ResolveArgs)
		if a == nil {
			return nil, control.Errorf(control.CodeBadRequest, "resolve needs arguments")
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
		fn = func() (any, error) { return wrapField(d.Resolve(a.ReviewID, a.Action, v, a.Version, c.Peer.ActorID())) }
	case "undo":
		a, _ := c.Args.(*control.UndoArgs)
		if a == nil {
			return nil, control.Errorf(control.CodeBadRequest, "undo needs a target")
		}
		fn = func() (any, error) { return d.Undo(a.Target, "cli", c.Peer.ActorID()) }
	case "index_archive":
		var args control.IndexArchiveArgs
		if a, _ := c.Args.(*control.IndexArchiveArgs); a != nil {
			args = *a
		}
		fn = func() (any, error) { return d.indexArchive(ctx, args) }
	case "eval_archive":
		var args control.EvalArchiveArgs
		if a, _ := c.Args.(*control.EvalArchiveArgs); a != nil {
			args = *a
		}
		fn = func() (any, error) { return d.evalArchive(ctx, args) }
	case "rules_read":
		fn = d.rulesRead
	case "rules_save":
		a, _ := c.Args.(*control.RulesSaveArgs)
		if a == nil {
			return nil, control.Errorf(control.CodeBadRequest, "rules_save needs arguments")
		}
		fn = func() (any, error) {
			s, err := d.saveRules([]byte(a.Text), a.Version, c.Peer.ActorID())
			if errors.Is(err, ErrRulesInvalid) {
				err = nil // the problems are the answer
			}
			return s, err
		}
	case "run_once":
		dry := false
		if a, ok := c.Args.(*control.RunOnceArgs); ok {
			dry = a.DryRun
		}
		fn = func() (any, error) { return d.runScan("run_once", dry), nil }
	case "ingest_hello", "ingest_intent", "ingest_result", "ingest_deferred", "ingest_discarded", "ingest_heartbeat":
		fn, err := d.ingestCommand(c)
		if err != nil {
			return nil, err
		}
		return d.submitTo(ctx, d.quick, fn)
	default:
		return nil, control.Errorf(control.CodeNotImplemented, "%s comes with a later milestone", c.Name)
	}
	return d.submit(ctx, fn)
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
	db := d.ix.DB()
	rows, err := db.Query(`SELECT kind, severity, since, COALESCE(detail, '') FROM attention ORDER BY severity, kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a AttentionItem
		if err := rows.Scan(&a.Kind, &a.Severity, &a.Since, &a.Detail); err != nil {
			return nil, err
		}
		s.Attention = append(s.Attention, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	lastSeen, err := SeenSeq(db)
	if err != nil {
		return nil, err
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM events WHERE notable = 1 AND seq > ?`, lastSeen).Scan(&s.UnseenNotable); err != nil {
		return nil, err
	}
	rs, err := db.Query(`SELECT status, COUNT(*) FROM files GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	for rs.Next() {
		var st string
		var n int
		if err := rs.Scan(&st, &n); err != nil {
			return nil, err
		}
		s.Counts[st] = n
	}
	return s, rs.Err()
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
	}
	if err := d.finishMoves(); err != nil {
		return nil, err
	}
	since := d.halted.Since
	if err := removeHalt(d.stateDir); err != nil {
		return nil, err
	}
	d.halted = nil
	d.errorCount = 0
	if _, err := d.appendAs(journal.Event{Event: "resumed", Actor: journal.ActorUser, ActorID: peer.ActorID(),
		Data: map[string]any{"halted_since": since}}); err != nil {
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
	if wasBroken || d.attentionActive("chain_mismatch") {
		d.setAttention("chain_mismatch", false, "critical", "")
	}
	seq, _, _ = d.ix.Tail()
	return map[string]any{"last_seq": seq}, nil
}

func (d *Daemon) attentionActive(kind string) bool {
	return one[int](d, `SELECT COUNT(*) FROM attention WHERE kind = ?`, kind) > 0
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
	if err != nil {
		d.appendEvent("config_rejected", "", map[string]any{"file": d.opts.PolicyPath, "error": err.Error()})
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
	d.cfg = l
	if err := d.logConfigLoaded(trigger); err != nil {
		return err
	}
	if l.Policy.Runtime.Mode != oldMode {
		d.appendEvent("mode_changed", "", map[string]any{"from": oldMode, "to": l.Policy.Runtime.Mode})
	}
	if d.configBad {
		d.setAttention("config_rejected", false, "critical", "")
		d.configBad = false
	}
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
