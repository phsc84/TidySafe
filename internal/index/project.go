package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/phsc84/tidysafe/internal/journal"
)

type loc struct {
	Root string `json:"root"`
	Path string `json:"path"`
}

type projector struct {
	ctx     context.Context
	tx      *sql.Tx
	rec     journal.Record
	notable bool
}

func (p *projector) exec(q string, args ...any) error {
	if _, err := p.tx.ExecContext(p.ctx, q, args...); err != nil {
		return err
	}
	return nil
}

func (p *projector) setMeta(key, value string) error {
	return p.exec(`INSERT INTO meta(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
}

func (p *projector) meta(key string) (string, error) { return metaGet(p.ctx, p.tx, key) }

func (p *projector) seq() string { return strconv.FormatInt(p.rec.Seq, 10) }

func (p *projector) fileID() string {
	if p.rec.FileID == nil {
		return ""
	}
	return *p.rec.FileID
}

// decode converts the generic record data into the event's typed struct.
func (p *projector) decode(v any) error {
	b, err := json.Marshal(p.rec.Data)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("data: %w", err)
	}
	return nil
}

func (p *projector) needFile() (string, error) {
	id := p.fileID()
	if id == "" {
		return "", errors.New("event needs a file_id")
	}
	return id, nil
}

func (p *projector) bumpRefs() error { return p.setMeta("refs_version", p.seq()) }

func (p *projector) addStat(key string, n int64) error {
	if n == 0 {
		return nil
	}
	day := p.rec.TS[:10] // UTC day of the record: replay-stable
	return p.exec(`INSERT INTO stats_daily(day, key, value) VALUES (?, ?, ?)
		ON CONFLICT(day, key) DO UPDATE SET value = value + excluded.value`, day, key, n)
}

func nullIf(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// apply runs the event-specific projection, then inserts the events row.
func (p *projector) apply() error {
	if err := p.project(); err != nil {
		return err
	}
	data, err := journal.Canonicalize(p.rec.Data)
	if err != nil {
		return err
	}
	str := func(s *string) any {
		if s == nil {
			return nil
		}
		return *s
	}
	return p.exec(`INSERT INTO events(seq, ts, run_id, event, actor, actor_id, file_id, data, notable)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.rec.Seq, p.rec.TS, str(p.rec.RunID), p.rec.Event, p.rec.Actor, str(p.rec.ActorID),
		str(p.rec.FileID), string(data), boolInt(p.notable))
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (p *projector) project() error {
	switch p.rec.Event {
	case "file_detected":
		return p.fileDetected()
	case "extraction_done":
		return p.extractionDone()
	case "classification":
		return p.classification()
	case "decision":
		return p.decision()
	case "action_result":
		return p.actionResult()
	case "review_created":
		return p.reviewCreated()
	case "review_resolved":
		return p.reviewResolved()
	case "retry":
		p.notable = true
		id, err := p.needFile()
		if err != nil {
			return err
		}
		return p.exec(`UPDATE files SET status = 'inbox', last_seq = ? WHERE file_id = ?`, p.rec.Seq, id)
	case "undo", "rule_created", "rules_edited", "config_rejected", "journal_repaired", "error":
		p.notable = true
	case "archive_moved":
		return p.archiveMoved()
	case "archive_removed":
		return p.archiveRemoved()
	case "archive_added":
		return p.archiveAdded()
	case "attention_changed":
		return p.attentionChanged()
	case "halted", "resumed", "kill_switch":
		return p.haltState()
	case "seen":
		var d struct {
			ToSeq int64 `json:"to_seq"`
		}
		if err := p.decode(&d); err != nil {
			return err
		}
		if err := p.setMeta("last_seen_seq", strconv.FormatInt(d.ToSeq, 10)); err != nil {
			return err
		}
		return p.setMeta("last_seen_at", p.rec.TS)
	case "ingest_started":
		p.notable = true
		return p.setMeta("ingest_state", "running")
	case "ingest_stopped":
		p.notable = true
		var d struct {
			Reason string `json:"reason"`
		}
		if err := p.decode(&d); err != nil {
			return err
		}
		return p.setMeta("ingest_state", "stopped:"+d.Reason)
	case "ingest_result":
		return p.ingestResult()
	case "ingest_discarded":
		return p.ingestDiscarded()
	case "run_finished":
		var d struct {
			Counts map[string]int64 `json:"counts"`
		}
		if err := p.decode(&d); err != nil {
			return err
		}
		for _, k := range []string{"filed", "review", "duplicate", "deferred", "skipped", "errors"} {
			if err := p.addStat("run_"+k, d.Counts[k]); err != nil {
				return err
			}
		}
	case "config_loaded":
		return p.configLoaded()
	case "mode_changed":
		p.notable = true
		var d struct {
			To string `json:"to"`
		}
		if err := p.decode(&d); err != nil {
			return err
		}
		return p.setMeta("mode", d.To)
	case "health":
		var d struct {
			OK bool `json:"ok"`
		}
		if err := p.decode(&d); err != nil {
			return err
		}
		p.notable = !d.OK
	}
	// Other events (daemon_started, run_started, file_skipped, action_intent, mkdir, …) only
	// go into events.
	return nil
}

func (p *projector) attentionChanged() error {
	p.notable = true
	var d struct {
		Kind     string `json:"kind"`
		Active   bool   `json:"active"`
		Severity string `json:"severity"`
		Detail   string `json:"detail"`
	}
	if err := p.decode(&d); err != nil {
		return err
	}
	return p.setAttention(d.Kind, d.Active, d.Severity, d.Detail)
}

func (p *projector) setAttention(kind string, active bool, severity, detail string) error {
	if kind == "" {
		return errors.New("attention without kind")
	}
	if !active {
		return p.exec(`DELETE FROM attention WHERE kind = ?`, kind)
	}
	return p.exec(`INSERT INTO attention(kind, severity, since, detail, seq) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(kind) DO UPDATE SET severity = excluded.severity, detail = excluded.detail, seq = excluded.seq`,
		kind, severity, p.rec.TS, nullIf(detail), p.rec.Seq)
}

// haltState maps halted/resumed and kill_switch to the attention kinds of the same name (§16.3).
func (p *projector) haltState() error {
	p.notable = true
	var d struct {
		Reason  string `json:"reason"`
		Present bool   `json:"present"`
	}
	if err := p.decode(&d); err != nil {
		return err
	}
	switch p.rec.Event {
	case "halted":
		return p.setAttention("halted", true, "critical", d.Reason)
	case "resumed":
		return p.setAttention("halted", false, "", "")
	default:
		return p.setAttention("kill_switch", d.Present, "critical", "")
	}
}

// configLoaded keeps the fingerprint and mode for the dry-run memo and approvals; it is notable
// when the policy or the rules changed (§19.2).
func (p *projector) configLoaded() error {
	var d struct {
		PolicySHA256 string `json:"policy_sha256"`
		RulesSHA256  string `json:"rules_sha256"`
		Mode         string `json:"mode"`
		Fingerprint  string `json:"fingerprint"`
	}
	if err := p.decode(&d); err != nil {
		return err
	}
	oldPolicy, err := p.meta("policy_sha256")
	if err != nil {
		return err
	}
	oldRules, err := p.meta("rules_sha256")
	if err != nil {
		return err
	}
	p.notable = oldPolicy != d.PolicySHA256 || oldRules != d.RulesSHA256
	for k, v := range map[string]string{"policy_sha256": d.PolicySHA256, "rules_sha256": d.RulesSHA256, "mode": d.Mode, "fingerprint": d.Fingerprint} {
		if err := p.setMeta(k, v); err != nil {
			return err
		}
	}
	return nil
}
