package api

import (
	"database/sql"
	"fmt"

	"github.com/phsc84/tidysafe/internal/pipeline"
)

// The seen cursor and the attention items (§19). The range after the cursor is the Dashboard's
// "New since your last visit" (C103).

// sinceActivity are the notable events about documents. Moves into review and out of it have an
// event of their own. In dry run a document is decided again and again; its last decision counts.
// An upload has a file_id before the next run detects its document; until then there is nothing to show.
// Nor while the document is read (C225): it appears with its result, or at the end of the run without one.
const sinceActivity = `e.notable = 1 AND e.seq > ?1 AND e.seq <= ?2 AND e.file_id IN (SELECT file_id FROM files) AND (
	e.event IN ('review_created', 'review_resolved', 'undo', 'retry', 'archive_moved', 'archive_removed', 'error')
	OR e.event = 'ingest_result' AND NOT EXISTS (SELECT 1 FROM files i WHERE i.file_id = e.file_id AND i.status = 'inbox' AND NOT EXISTS (
		SELECT 1 FROM events r WHERE r.event = 'run_finished' AND r.seq > COALESCE((SELECT MAX(seq) FROM events WHERE file_id = i.file_id AND event = 'file_detected'), 0)))
	OR e.event = 'archive_added' AND ?3
	OR e.event = 'action_result' AND json_extract(e.data, '$.op') NOT IN ('to_review', 'resolve', 'undo', 'purge')
	OR e.event = 'decision' AND e.seq IN (SELECT MAX(seq) FROM events WHERE event = 'decision' AND seq > ?1 AND seq <= ?2 GROUP BY file_id))`

// sinceChanges are the notable events that are not about a document; the Log lists them (C106).
const sinceChanges = `e.notable = 1 AND e.seq > ? AND e.seq <= ? AND e.event IN ('rule_created', 'rules_edited', 'mode_changed', 'config_loaded', 'config_rejected', 'halted', 'resumed', 'kill_switch', 'journal_repaired')`

// logChanges are those after the last look at the Log (C243). Only what the Log lists counts, or the
// Dashboard would announce something that is not there.
var logChanges = sinceChanges + ` AND ` + logEvents

// maxAddedListed: more files than this put into the archive are only counted, e.g. after the first
// reading of an existing archive.
const maxAddedListed = 20

// loadAttention lists the active items (§19.3), the most important first, with their counts.
func loadAttention(db *sql.DB, v pipeline.View) ([]attentionRow, error) {
	var out []attentionRow
	err := each(db, `SELECT kind, severity, since, COALESCE(detail, '') FROM attention
		ORDER BY CASE severity WHEN 'critical' THEN 0 WHEN 'warning' THEN 1 ELSE 2 END, since`, func(rows *sql.Rows) error {
		var kind, severity, since, detail string
		if err := rows.Scan(&kind, &severity, &since, &detail); err != nil {
			return err
		}
		a := attentionItem(kind, severity, localTime(since, v.Policy.Location), detail)
		if n := v.Counts[kind]; n > 0 {
			a.Text += fmt.Sprintf(": %d", n)
		}
		out = append(out, a)
		return nil
	})
	return out, err
}
