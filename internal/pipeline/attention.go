package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
)

// Attention items that depend on documents (M4.1, §19.3), the seen cursor (§19.1), and the numbers
// of a range of events for /since and the PC notifier (§19.4, §20.7.3).

const (
	deferredAfter    = time.Hour
	ingestFailedDays = 7 // a failed upload that was removed since is forgotten
)

const attnUploadsLeft = "uploads_left" // C223

// attentionTick evaluates the items. Only transitions are journaled: an item becomes active, ends,
// or changes its severity. The current counts go into the view.
func (d *Daemon) attentionTick() {
	if d.journalBroken || d.indexBroken {
		return
	}
	now, a := d.clk.Now(), d.cfg.Policy.Attention
	count := func(q string, args ...any) int { return one[int](d, q, args...) }
	stamp := func(t time.Time) string { return t.UTC().Format(journal.TimeLayout) }

	waiting := 0
	for _, since := range d.run.waitSince {
		if now.Sub(since) > deferredAfter {
			waiting++
		}
	}
	notDownloaded := 0
	if in := d.cfg.Policy.Ingest; in.Enabled && d.ingest.notDownloaded > 0 && now.Sub(d.ingest.notDownloadedSince) > in.NotDownloadedAfter.D() {
		notDownloaded = d.ingest.notDownloaded
	}
	left := 0
	if d.cfg.Policy.Ingest.Enabled {
		left = d.ingest.left
	}
	const open = `SELECT COUNT(*) FROM review_items WHERE status = 'open' AND virtual = 0`
	reviewSeverity := "info"
	if count(open+` AND created_at < ?`, stamp(now.Add(-a.ReviewOlderThan.D()))) > 0 {
		reviewSeverity = "warning"
	}
	for _, it := range []struct {
		kind, severity string
		n              int
	}{
		{"file_blocked", "warning", count(`SELECT COUNT(*) FROM files WHERE status = 'blocked'`)},
		{"review_open", reviewSeverity, count(open)},
		{"deferred", "info", waiting},
		{"icloud_not_downloaded", "warning", notDownloaded},
		{attnUploadsLeft, "warning", left},
		{"ingest_failed", "warning", count(`SELECT COUNT(*) FROM (SELECT MAX(seq) AS last FROM events WHERE event = 'ingest_result' AND ts >= ? GROUP BY file_id)
			JOIN events e ON e.seq = last WHERE json_extract(e.data, '$.status') = 'failed'`, stamp(now.AddDate(0, 0, -ingestFailedDays)))},
	} {
		if it.kind == attnUploadsLeft && d.cfg.Policy.Ingest.Enabled && !d.ingest.beat {
			continue // the agent has not said it yet since the start
		}
		var severity string
		active := d.row(`SELECT severity FROM attention WHERE kind = ?`, []any{it.kind}, &severity)
		if d.indexBroken {
			return // a count that could not be read ends no item
		}
		d.attentionCounts[it.kind] = it.n
		switch {
		case it.n > 0 && (!active || severity != it.severity):
			d.setAttention(it.kind, true, it.severity, "")
		case it.n == 0 && active:
			d.setAttention(it.kind, false, it.severity, "")
		}
	}
}

// keepWaiting remembers since when the files deferred in this scan have been waiting.
func (d *Daemon) keepWaiting() {
	now := d.clk.Now()
	for name := range d.run.waitSince {
		if !d.run.waiting[name] {
			delete(d.run.waitSince, name)
		}
	}
	for name := range d.run.waiting {
		if _, ok := d.run.waitSince[name]; !ok {
			d.run.waitSince[name] = now
		}
	}
}

// MarkSeen moves the seen cursor to what the user has on the page (§19.1). It moves no files, so it
// also works while halted.
func (d *Daemon) MarkSeen(ctx context.Context, to int64, actorID string) error {
	return d.markSeen(ctx, to, actorID, SeenSeq, event.Seen{ToSeq: to})
}

// MarkLogSeen does the same for the changes the user has seen in the Log (C243).
func (d *Daemon) MarkLogSeen(ctx context.Context, to int64, actorID string) error {
	return d.markSeen(ctx, to, actorID, LogSeenSeq, event.LogSeen{ToSeq: to})
}

func (d *Daemon) markSeen(ctx context.Context, to int64, actorID string, cursor func(*sql.DB) (int64, error), ev event.Data) error {
	_, err := d.submit(ctx, func() (any, error) {
		tail, _ := d.j.Tail()
		if to < 0 || to > tail {
			return nil, control.Errorf(control.CodeBadRequest, "no such event")
		}
		if d.indexBroken {
			return nil, control.Errorf(control.CodeHalted, "the index is not available")
		}
		if seen, err := cursor(d.ix.DB()); err != nil || to <= seen {
			return nil, err // seen already, e.g. in another window
		}
		_, err := d.appendAs(journal.Event{Actor: journal.ActorUser, ActorID: actorID, Data: ev})
		return nil, err
	})
	return err
}

// SeenSeq is the last event the user has seen; 0 at first.
func SeenSeq(db *sql.DB) (n int64, err error) {
	err = db.QueryRow(`SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'last_seen_seq'`).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// LogSeenSeq is the last change the user has seen in the Log, or with everything else (C243).
func LogSeenSeq(db *sql.DB) (n int64, err error) {
	err = db.QueryRow(`SELECT COALESCE(MAX(CAST(value AS INTEGER)), 0) FROM meta WHERE key IN ('last_seen_seq', 'last_seen_log_seq')`).Scan(&n)
	return n, err
}

// RangeCounts are the numbers of a range of events. In dry run Filed and Review count documents that
// would be filed or would need the user, each once.
type RangeCounts struct {
	FiledRule    int `json:"filed_rule"`
	FiledArchive int `json:"filed_archive"`
	FiledLLM     int `json:"filed_llm"`
	FiledUser    int `json:"filed_user"`
	Review       int `json:"review"`
	Duplicate    int `json:"duplicate"`
	Ingested     int `json:"ingested"`
	RulesCreated int `json:"rules_created"`
	Errors       int `json:"errors"`
}

// CountRange counts the events with after < seq ≤ to.
func CountRange(db *sql.DB, mode string, after, to int64) (RangeCounts, error) {
	var c RangeCounts
	const status = `json_extract(e.data, '$.status')`
	const ok = status + ` IN ('ok', 'recovered_ok')`
	const op = `json_extract(e.data, '$.op')`
	err := db.QueryRow(`SELECT
		COALESCE(SUM(event = 'action_result' AND `+ok+` AND `+op+` = 'to_duplicates'), 0),
		COALESCE(SUM(event = 'ingest_result' AND `+ok+`), 0),
		COALESCE(SUM(event = 'rule_created'), 0),
		COALESCE(SUM(event = 'error' OR event IN ('action_result', 'ingest_result') AND `+status+` = 'failed'), 0),
		COALESCE(SUM(event = 'review_created' AND COALESCE(json_extract(e.data, '$.virtual'), 0) = 0), 0)
		FROM events e WHERE seq > ? AND seq <= ?`, after, to).Scan(&c.Duplicate, &c.Ingested, &c.RulesCreated, &c.Errors, &c.Review)
	if err != nil {
		return c, err
	}
	filed := `SELECT CASE WHEN ` + op + ` = 'resolve' THEN 'user' ELSE COALESCE(f.method, '') END, COUNT(*) FROM events e LEFT JOIN files f ON f.file_id = e.file_id
		WHERE e.seq > ? AND e.seq <= ? AND e.event = 'action_result' AND ` + ok + ` AND ` + op + ` IN ('file', 'resolve') GROUP BY 1`
	if mode == config.ModeDryRun { // what would happen, by the last decision in the range
		last := `SELECT MAX(seq) FROM events WHERE event = 'decision' AND seq > ?1 AND seq <= ?2 GROUP BY file_id`
		filed = `SELECT COALESCE(f.method, ''), COUNT(*) FROM events e LEFT JOIN files f ON f.file_id = e.file_id
			WHERE e.seq IN (` + last + `) AND json_extract(e.data, '$.decision') = 'file' GROUP BY 1`
		if err := db.QueryRow(`SELECT COUNT(*) FROM events e WHERE e.seq IN (`+last+`) AND json_extract(e.data, '$.decision') = 'review'`, after, to).Scan(&c.Review); err != nil {
			return c, err
		}
	}
	rows, err := db.Query(filed, after, to)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var method string
		var n int
		if err := rows.Scan(&method, &n); err != nil {
			return c, err
		}
		switch method {
		case "rule":
			c.FiledRule += n
		case "llm", "llm_auto":
			c.FiledLLM += n
		case "user":
			c.FiledUser += n
		default:
			c.FiledArchive += n
		}
	}
	return c, rows.Err()
}

// ErrNoRecord says that the journal has no record with this number.
var ErrNoRecord = errors.New("pipeline: no such record")

// AnchorAt returns number, hash and time of a journal record, or of the last one if seq is 0
// (§20.5). An older record is read from the journal itself; its month is checked up to the record. Any
// goroutine may call it.
func (d *Daemon) AnchorAt(seq int64) (number int64, hash, ts string, err error) {
	if seq == 0 {
		err = d.Read(func(db *sql.DB) error {
			return db.QueryRow(`SELECT e.seq, e.ts, (SELECT value FROM meta WHERE key = 'last_hash') FROM events e ORDER BY e.seq DESC LIMIT 1`).Scan(&number, &ts, &hash)
		})
		return number, hash, ts, err
	}
	for range 2 { // a second time if the last line was just being written
		var r journal.Record
		r, err = journal.Find(d.auditDir, seq)
		if err == nil {
			return r.Seq, r.Hash, r.TS, nil
		}
		if errors.Is(err, journal.ErrNotFound) {
			return 0, "", "", ErrNoRecord
		}
		time.Sleep(100 * time.Millisecond)
	}
	return 0, "", "", err
}
