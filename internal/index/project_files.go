package index

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"golang.org/x/text/cases"

	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
)

// Events about one document: detected, read, classified, decided, moved, in the bin (§16.3).

// Reference methods (§10.8): archived files with these methods are references for the archive
// match. "llm_auto" (auto-filed by the LLM) is not, until the user confirms it.
var referenceMethods = map[string]bool{"rule": true, "user": true, "archive": true, "imported": true}

// Status after a successful move, by op (§12.1, §8.4).
var statusByOp = map[string]string{
	"file": "archived", "resolve": "archived", "undo": "review",
	"to_review": "review", "to_duplicates": "duplicate",
	"delete": "gone", "return": "gone", "restore": "review",
}

var fold = cases.Fold()

// claimLoc frees a location held by another file row, so idx_files_loc stays unique even if a
// file disappeared without an event (e.g. removed from the inbox by hand). A blocked file that is gone needs
// nobody's attention any more (C180).
func (p *projector) claimLoc(id string, l loc) error {
	return p.exec(`UPDATE files SET root = NULL, rel_path = NULL, status = CASE status WHEN 'blocked' THEN 'gone' ELSE status END
		WHERE root = ? AND rel_path = ? AND file_id <> ?`, l.Root, l.Path, id)
}

func (p *projector) fileMethodStatus(id string) (method, status string, ok bool, err error) {
	var m sql.NullString
	err = p.tx.QueryRowContext(p.ctx, `SELECT method, status FROM files WHERE file_id = ?`, id).Scan(&m, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	return m.String, status, err == nil, err
}

func (p *projector) fileDetected() error {
	id, err := p.needFile()
	if err != nil {
		return err
	}
	var d event.FileDetected
	if err := p.decode(&d); err != nil {
		return err
	}
	_, status, exists, err := p.fileMethodStatus(id)
	if err != nil {
		return err
	}
	// Same content already archived or in review: keep that row; the new inbox copy is handled
	// by the duplicate flow (§11) and does not move the known file's record.
	if exists && (status == "archived" || status == "review") {
		return p.exec(`UPDATE files SET last_seq = ? WHERE file_id = ?`, p.rec.Seq, id)
	}
	l := loc{Root: "inbox", Path: d.OriginalName}
	if err := p.claimLoc(id, l); err != nil {
		return err
	}
	return p.exec(`INSERT INTO files(file_id, first_seen, original_name, type, status, root, rel_path, last_seq)
		VALUES (?, ?, ?, ?, 'inbox', ?, ?, ?)
		ON CONFLICT(file_id) DO UPDATE SET original_name = excluded.original_name, type = excluded.type,
			status = 'inbox', root = excluded.root, rel_path = excluded.rel_path, last_seq = excluded.last_seq`,
		id, p.rec.TS, d.OriginalName, nullIf(d.Type), l.Root, l.Path, p.rec.Seq)
}

func (p *projector) extractionDone() error {
	id, err := p.needFile()
	if err != nil {
		return err
	}
	var d event.KeysRenewed
	if err := p.decode(&d); err != nil {
		return err
	}
	if err := p.exec(`DELETE FROM sender_keys WHERE file_id = ?`, id); err != nil {
		return err
	}
	for _, k := range d.SenderKeys {
		if err := p.exec(`INSERT INTO sender_keys(file_id, kind, hash) VALUES (?, ?, ?)
			ON CONFLICT(file_id, kind) DO UPDATE SET hash = excluded.hash`, id, k.Kind, k.Hash); err != nil {
			return err
		}
	}
	// New keys of an archived reference (index-archive --rekey) change what it matches.
	if method, status, _, err := p.fileMethodStatus(id); err != nil {
		return err
	} else if status == "archived" && (method == "" || referenceMethods[method]) { // "": a precedent (C125)
		return p.bumpRefs()
	}
	return nil
}

func (p *projector) classification() error {
	id, err := p.needFile()
	if err != nil {
		return err
	}
	var d event.Classification
	if err := p.decode(&d); err != nil {
		return err
	}
	if d.ByArchive != nil && d.SignalConflict { // a rejected archive match classifies nothing (§10.6 row 14)
		return nil
	}
	if err := p.exec(`UPDATE files SET category = ?, issuer = ?, method = ?, dir_pattern = ?, name_pattern = ?, last_seq = ? WHERE file_id = ?`,
		nullIf(d.Category), nullIf(d.Issuer), nullIf(d.Method), text(d.DirPattern), text(d.NamePattern), p.rec.Seq, id); err != nil {
		return err
	}
	if d.Method == "imported" { // an archived file became a reference (§10.8 Existing archive) There is no decision event.
		var in event.Imported
		if d.Imported != nil {
			in = *d.Imported
		}
		if err := p.exec(`UPDATE files SET doc_date = ?, issuer_text = ?, payment = ? WHERE file_id = ?`,
			nullIf(in.Date), nullIf(in.IssuerText), text(d.Payment), id); err != nil {
			return err
		}
		return p.bumpRefs()
	}
	if d.RuleID == "" {
		return nil
	}
	return p.exec(`INSERT INTO rule_hits(rule_id, hits, last_hit) VALUES (?, 1, ?)
		ON CONFLICT(rule_id) DO UPDATE SET hits = hits + 1, last_hit = excluded.last_hit`, d.RuleID, p.rec.TS)
}

func (p *projector) decision() error {
	id, err := p.needFile()
	if err != nil {
		return err
	}
	var d event.Decision
	if err := p.decode(&d); err != nil {
		return err
	}
	if d.Decision == "duplicate" { // it says nothing about the document, whose row is that of the other copy (C169)
		err = p.exec(`UPDATE files SET last_seq = ? WHERE file_id = ?`, p.rec.Seq, id)
	} else {
		err = p.exec(`UPDATE files SET doc_date = ?, issuer_text = ?, payment = ?, last_seq = ? WHERE file_id = ?`,
			nullIf(d.Date), nullIf(d.IssuerText), nullIf(d.Payment), p.rec.Seq, id)
	}
	if err != nil {
		return err
	}
	if d.Mode != "dry_run" {
		return nil
	}
	p.notable = true // "would …" (§19.2)
	// The memo key uses the fingerprint and refs_version in force when the decision was made
	// (meta, set by config_loaded and reference changes), so it is replay-stable (§8.3, §10.8).
	fp, err := p.meta("fingerprint")
	if err != nil {
		return err
	}
	refs, err := p.meta("refs_version")
	if err != nil {
		return err
	}
	refsN, _ := strconv.ParseInt(refs, 10, 64)
	data, err := journal.Canonicalize(p.rec.Data)
	if err != nil {
		return err
	}
	return p.exec(`INSERT INTO dryrun_memo(file_id, fingerprint, refs_version, decision_json, seq) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(file_id, fingerprint, refs_version) DO UPDATE SET decision_json = excluded.decision_json, seq = excluded.seq`,
		id, fp, refsN, string(data), p.rec.Seq)
}

func (p *projector) actionResult() error {
	var d event.ActionResult
	if err := p.decode(&d); err != nil {
		return err
	}
	id, err := p.needFile()
	if err != nil {
		return err
	}
	switch d.Status {
	case "ok", "recovered_ok":
		p.notable = true
		return p.moved(id, d)
	case "failed":
		if d.Error != nil && d.Error.Code == "blocked" {
			return p.exec(`UPDATE files SET status = 'blocked', last_seq = ? WHERE file_id = ?`, p.rec.Seq, id)
		}
	default:
		if len(d.Status) > 10 && d.Status[:10] == "recovered_" {
			p.notable = true
		}
	}
	return nil
}

// moved projects a move that took place.
func (p *projector) moved(id string, d event.ActionResult) error {
	if d.Op == "purge" {
		if d.Src == nil || d.Src.Path == "" {
			return errors.New("purge without src")
		}
		return p.purged(id, d.Src.Path)
	}
	newStatus, ok := statusByOp[d.Op]
	if !ok {
		return fmt.Errorf("unknown op %q", d.Op)
	}
	if d.Dst == nil || d.Dst.Root == "" || d.Dst.Path == "" {
		return errors.New("action_result ok without dst")
	}
	method, oldStatus, exists, err := p.fileMethodStatus(id)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("action_result for unknown file %s", id)
	}
	switch d.Op {
	case "resolve":
		if method, err = p.filed(id, method); err != nil {
			return err
		}
	case "delete", "return":
		return p.trashed(id, d.Op, *d.Dst)
	case "restore":
		return p.restored(id, *d.Dst)
	case "to_duplicates":
		// The duplicate is another file with the same content: the archived or reviewed file keeps
		// its row, and with it its place in the reference set (§16.3).
		if oldStatus == "archived" || oldStatus == "review" {
			return p.exec(`UPDATE files SET last_seq = ? WHERE file_id = ?`, p.rec.Seq, id)
		}
	case "file":
		if method == "llm" {
			method = "llm_auto" // auto-filed by the LLM: not a reference until confirmed (§10.8)
		}
	}
	return p.placed(id, *d.Dst, method, oldStatus, newStatus)
}

// filed is for a file the user moves from review into the archive. While its review item is open, only the
// review_resolved after the move names the user's values. If a crash loses that, the file must not teach the
// proposal, which the user may have corrected (C161): it is cleared, and the file is then read like one the
// user has put there. It returns the method.
func (p *projector) filed(id, method string) (string, error) {
	var open int
	err := p.tx.QueryRowContext(p.ctx, `SELECT COUNT(*) FROM review_items WHERE file_id = ? AND status = 'open' AND virtual = 0`, id).Scan(&open)
	if err != nil || open == 0 {
		return method, err
	}
	return "", p.exec(`UPDATE files SET category = NULL, issuer = NULL, issuer_text = NULL, doc_date = NULL, dir_pattern = NULL, name_pattern = NULL,
		payment = NULL WHERE file_id = ?`, id)
}

// placed records the new place and status of a file.
func (p *projector) placed(id string, dst event.Loc, method, oldStatus, newStatus string) error {
	if err := p.claimLoc(id, dst); err != nil {
		return err
	}
	archivedSeq := any(nil)
	if newStatus == "archived" {
		archivedSeq = p.rec.Seq
	}
	if err := p.exec(`UPDATE files SET status = ?, root = ?, rel_path = ?, method = ?, archived_seq = COALESCE(?, archived_seq), last_seq = ?
		WHERE file_id = ?`, newStatus, dst.Root, dst.Path, nullIf(method), archivedSeq, p.rec.Seq, id); err != nil {
		return err
	}
	// The reference set changes when a reference is archived or an archived reference leaves.
	if referenceMethods[method] && (newStatus == "archived" || oldStatus == "archived") {
		return p.bumpRefs()
	}
	return nil
}

// trashed: a waiting document is in the trash (C143). Everything follows from the move itself, so that
// a move that recovery finds after a crash is complete, too. The uploaded originals go as well.
func (p *projector) trashed(id, why string, to loc) error {
	if err := p.claimLoc(id, to); err != nil {
		return err
	}
	if err := p.exec(`INSERT INTO trash(rel_path, file_id, review_id, at, why, seq) VALUES (?1, ?2,
		(SELECT id FROM review_items WHERE file_id = ?2 AND status IN ('open', 'unfiled') AND virtual = 0 ORDER BY created_seq DESC LIMIT 1), ?3, ?4, ?5)
		ON CONFLICT(rel_path) DO UPDATE SET file_id = excluded.file_id, review_id = excluded.review_id, at = excluded.at, why = excluded.why, seq = excluded.seq`,
		to.Path, id, p.rec.TS, why, p.rec.Seq); err != nil {
		return err
	}
	actorID := any(nil)
	if p.rec.ActorID != nil {
		actorID = *p.rec.ActorID
	}
	if err := p.exec(`UPDATE review_items SET status = 'trashed', version = version + 1, resolved_at = ?, resolved_by = ?
		WHERE id = (SELECT review_id FROM trash WHERE rel_path = ?)`, p.rec.TS, actorID, to.Path); err != nil {
		return err
	}
	if err := p.exec(`INSERT OR IGNORE INTO upload_discard(done_path, file_id) SELECT DISTINCT data->>'$.done_path', file_id FROM events
		WHERE file_id = ? AND event = 'ingest_result' AND COALESCE(data->>'$.done_path', '') <> ''`, id); err != nil {
		return err
	}
	return p.exec(`UPDATE files SET status = 'gone', root = ?, rel_path = ?, last_seq = ? WHERE file_id = ?`, to.Root, to.Path, p.rec.Seq, id)
}

// restored: the document waits for the user again, with the item it had.
func (p *projector) restored(id string, to loc) error {
	const from = `(SELECT rel_path FROM files WHERE file_id = ? AND root = 'trash')`
	if err := p.exec(`UPDATE review_items SET status = 'open', rel_path = ?, version = version + 1, resolved_at = NULL, resolved_by = NULL, resolution_json = NULL
		WHERE id = (SELECT review_id FROM trash WHERE rel_path = `+from+`)`, to.Path, id); err != nil {
		return err
	}
	if err := p.exec(`DELETE FROM trash WHERE rel_path = `+from, id); err != nil {
		return err
	}
	if err := p.exec(`DELETE FROM upload_discard WHERE file_id = ?`, id); err != nil {
		return err
	}
	if err := p.claimLoc(id, to); err != nil {
		return err
	}
	return p.exec(`UPDATE files SET status = 'review', root = ?, rel_path = ?, last_seq = ? WHERE file_id = ?`, to.Root, to.Path, p.rec.Seq, id)
}

// purged: a file has left the trash for good. The same document may have arrived again meanwhile; then
// its files row stands elsewhere and stays as it is.
func (p *projector) purged(id, rel string) error {
	if err := p.exec(`DELETE FROM trash WHERE rel_path = ?`, rel); err != nil {
		return err
	}
	return p.exec(`UPDATE files SET root = NULL, rel_path = NULL, last_seq = ? WHERE file_id = ? AND root = 'trash' AND rel_path = ?`, p.rec.Seq, id, rel)
}

// ingestDiscarded: the agent has dealt with an uploaded original; after a failure it tries again.
func (p *projector) ingestDiscarded() error {
	var d event.IngestDiscarded
	if err := p.decode(&d); err != nil {
		return err
	}
	if d.Status == "failed" {
		return nil
	}
	return p.exec(`DELETE FROM upload_discard WHERE done_path = ?`, d.DonePath)
}

func (p *projector) ingestResult() error {
	p.notable = true
	var d event.IngestResult
	if err := p.decode(&d); err != nil {
		return err
	}
	key := map[string]string{"ok": "ingested", "recovered_ok": "ingested", "duplicate_skipped": "duplicate_skipped", "failed": "ingest_failed"}[d.Status]
	if key == "" {
		return nil
	}
	return p.addStat(key, 1)
}
