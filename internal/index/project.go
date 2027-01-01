package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
)

type loc = event.Loc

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

// text is nullIf for a field that is not in every record.
func text(s *string) any {
	if s == nil {
		return nil
	}
	return nullIf(*s)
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

// project applies the record of one event. Events without a projection (daemon_started, run_started,
// file_skipped, action_intent, mkdir, …) only go into events.
func (p *projector) project() error {
	if f := projections[p.rec.Event]; f != nil {
		return f(p)
	}
	return nil
}

// projections holds how each event changes the index.
var projections = map[string]func(*projector) error{
	"file_detected":     (*projector).fileDetected,
	"extraction_done":   (*projector).extractionDone,
	"classification":    (*projector).classification,
	"decision":          (*projector).decision,
	"action_result":     (*projector).actionResult,
	"review_created":    (*projector).reviewCreated,
	"review_resolved":   (*projector).reviewResolved,
	"retry":             (*projector).retry,
	"undo":              (*projector).onlyNotable,
	"rule_created":      (*projector).onlyNotable,
	"rules_edited":      (*projector).onlyNotable,
	"config_rejected":   (*projector).onlyNotable,
	"journal_repaired":  (*projector).onlyNotable,
	"error":             (*projector).onlyNotable,
	"archive_moved":     (*projector).archiveMoved,
	"archive_removed":   (*projector).archiveRemoved,
	"archive_added":     (*projector).archiveAdded,
	"attention_changed": (*projector).attentionChanged,
	"halted":            (*projector).haltState,
	"resumed":           (*projector).haltState,
	"kill_switch":       (*projector).haltState,
	"seen":              (*projector).seen,
	"log_seen":          (*projector).logSeen,
	"ingest_started":    (*projector).ingestStarted,
	"ingest_stopped":    (*projector).ingestStopped,
	"ingest_result":     (*projector).ingestResult,
	"ingest_discarded":  (*projector).ingestDiscarded,
	"run_finished":      (*projector).runFinished,
	"config_loaded":     (*projector).configLoaded,
	"mode_changed":      (*projector).modeChanged,
	"health":            (*projector).health,
}

// onlyNotable marks an event the user should see that changes nothing else.
func (p *projector) onlyNotable() error {
	p.notable = true
	return nil
}

func (p *projector) retry() error {
	p.notable = true
	id, err := p.needFile()
	if err != nil {
		return err
	}
	return p.exec(`UPDATE files SET status = 'inbox', last_seq = ? WHERE file_id = ?`, p.rec.Seq, id)
}

func (p *projector) seen() error {
	var d event.Seen
	if err := p.decode(&d); err != nil {
		return err
	}
	if err := p.setMeta("last_seen_seq", strconv.FormatInt(d.ToSeq, 10)); err != nil {
		return err
	}
	return p.setMeta("last_seen_at", p.rec.TS)
}

func (p *projector) logSeen() error {
	var d event.LogSeen
	if err := p.decode(&d); err != nil {
		return err
	}
	return p.setMeta("last_seen_log_seq", strconv.FormatInt(d.ToSeq, 10))
}

func (p *projector) ingestStarted() error {
	p.notable = true
	return p.setMeta("ingest_state", "running")
}

func (p *projector) ingestStopped() error {
	p.notable = true
	var d event.IngestStopped
	if err := p.decode(&d); err != nil {
		return err
	}
	return p.setMeta("ingest_state", "stopped:"+d.Reason)
}

func (p *projector) runFinished() error {
	var d event.RunFinished
	if err := p.decode(&d); err != nil {
		return err
	}
	c := d.Counts
	for k, n := range map[string]int{"filed": c.Filed, "review": c.Review, "duplicate": c.Duplicate, "deferred": c.Deferred, "skipped": c.Skipped, "errors": c.Errors} {
		if err := p.addStat("run_"+k, int64(n)); err != nil {
			return err
		}
	}
	return nil
}

func (p *projector) modeChanged() error {
	p.notable = true
	var d event.ModeChanged
	if err := p.decode(&d); err != nil {
		return err
	}
	return p.setMeta("mode", d.To)
}

func (p *projector) health() error {
	var d event.Health
	if err := p.decode(&d); err != nil {
		return err
	}
	p.notable = !d.OK
	return nil
}

func (p *projector) attentionChanged() error {
	p.notable = true
	var d event.AttentionChanged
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
	switch p.rec.Event {
	case "halted":
		var d event.Halted
		if err := p.decode(&d); err != nil {
			return err
		}
		return p.setAttention("halted", true, "critical", d.Reason)
	case "resumed":
		return p.setAttention("halted", false, "", "")
	default:
		var d event.KillSwitch
		if err := p.decode(&d); err != nil {
			return err
		}
		return p.setAttention("kill_switch", d.Present, "critical", "")
	}
}

// configLoaded keeps the fingerprint and mode for the dry-run memo and approvals; it is notable
// when the policy or the rules changed (§19.2).
func (p *projector) configLoaded() error {
	var d event.ConfigLoaded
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
