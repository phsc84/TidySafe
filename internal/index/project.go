package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"

	"golang.org/x/text/cases"

	"github.com/phsc84/tidysafe/internal/journal"
)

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

// claimLoc frees a location held by another file row, so idx_files_loc stays unique even if a
// file disappeared without an event (e.g. removed from the inbox by hand).
func (p *projector) claimLoc(id string, l loc) error {
	return p.exec(`UPDATE files SET root = NULL, rel_path = NULL WHERE root = ? AND rel_path = ? AND file_id <> ?`, l.Root, l.Path, id)
}

func (p *projector) bumpRefs() error { return p.setMeta("refs_version", p.seq()) }

func (p *projector) fileMethodStatus(id string) (method, status string, ok bool, err error) {
	var m sql.NullString
	err = p.tx.QueryRowContext(p.ctx, `SELECT method, status FROM files WHERE file_id = ?`, id).Scan(&m, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	return m.String, status, err == nil, err
}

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

func (p *projector) fileDetected() error {
	id, err := p.needFile()
	if err != nil {
		return err
	}
	var d struct {
		OriginalName string `json:"original_name"`
		Type         string `json:"type"`
	}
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
	var d struct {
		SenderKeys []struct {
			Kind string `json:"kind"`
			Hash string `json:"hash"`
		} `json:"sender_keys"`
	}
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
	var d struct {
		Method   string `json:"method"`
		RuleID   string `json:"rule_id"`
		Category string `json:"category"`
		Issuer   string `json:"issuer"`
		Conflict bool   `json:"archive_signal_conflict"`
		// method imported only: there is no decision event.
		Date       string `json:"date"`
		IssuerText string `json:"issuer_text"`
		// methods archive and imported: the scheme of the sender (§11.1).
		DirPattern  string `json:"dir_pattern"`
		NamePattern string `json:"name_pattern"`
		Payment     string `json:"payment"` // imported invoices (C44)
	}
	if err := p.decode(&d); err != nil {
		return err
	}
	if d.Conflict { // a rejected archive match classifies nothing (§10.6 row 14)
		return nil
	}
	if err := p.exec(`UPDATE files SET category = ?, issuer = ?, method = ?, dir_pattern = ?, name_pattern = ?, last_seq = ? WHERE file_id = ?`,
		nullIf(d.Category), nullIf(d.Issuer), nullIf(d.Method), nullIf(d.DirPattern), nullIf(d.NamePattern), p.rec.Seq, id); err != nil {
		return err
	}
	if d.Method == "imported" { // an archived file became a reference (§10.8 Existing archive)
		if err := p.exec(`UPDATE files SET doc_date = ?, issuer_text = ?, payment = ? WHERE file_id = ?`,
			nullIf(d.Date), nullIf(d.IssuerText), nullIf(d.Payment), id); err != nil {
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
	var d struct {
		Date       string `json:"date"`
		IssuerText string `json:"issuer_text"`
		Mode       string `json:"mode"`
		Payment    string `json:"payment"`
	}
	if err := p.decode(&d); err != nil {
		return err
	}
	if err := p.exec(`UPDATE files SET doc_date = ?, issuer_text = ?, payment = ?, last_seq = ? WHERE file_id = ?`,
		nullIf(d.Date), nullIf(d.IssuerText), nullIf(d.Payment), p.rec.Seq, id); err != nil {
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
	var d struct {
		Op     string          `json:"op"`
		Status string          `json:"status"`
		Src    *loc            `json:"src"` // purge only
		Dst    *loc            `json:"dst"`
		Error  json.RawMessage `json:"error"`
	}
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
	case "failed":
		var e struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(d.Error, &e) == nil && e.Code == "blocked" {
			return p.exec(`UPDATE files SET status = 'blocked', last_seq = ? WHERE file_id = ?`, p.rec.Seq, id)
		}
		return nil
	default:
		if len(d.Status) > 10 && d.Status[:10] == "recovered_" {
			p.notable = true
		}
		return nil
	}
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
	case "delete", "return":
		return p.trashed(id, d.Op, *d.Dst)
	case "restore":
		return p.restored(id, *d.Dst)
	}
	// The duplicate is another file with the same content: the archived or reviewed file keeps
	// its row, and with it its place in the reference set (§16.3).
	if d.Op == "to_duplicates" && (oldStatus == "archived" || oldStatus == "review") {
		return p.exec(`UPDATE files SET last_seq = ? WHERE file_id = ?`, p.rec.Seq, id)
	}
	if err := p.claimLoc(id, *d.Dst); err != nil {
		return err
	}
	if d.Op == "file" && method == "llm" {
		method = "llm_auto" // auto-filed by the LLM: not a reference until confirmed (§10.8)
	}
	archivedSeq := any(nil)
	if newStatus == "archived" {
		archivedSeq = p.rec.Seq
	}
	if err := p.exec(`UPDATE files SET status = ?, root = ?, rel_path = ?, method = ?, archived_seq = COALESCE(?, archived_seq), last_seq = ?
		WHERE file_id = ?`, newStatus, d.Dst.Root, d.Dst.Path, nullIf(method), archivedSeq, p.rec.Seq, id); err != nil {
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
	var d struct {
		DonePath string `json:"done_path"`
		Status   string `json:"status"`
	}
	if err := p.decode(&d); err != nil {
		return err
	}
	if d.Status == "failed" {
		return nil
	}
	return p.exec(`DELETE FROM upload_discard WHERE done_path = ?`, d.DonePath)
}

func (p *projector) reviewCreated() error {
	id, err := p.needFile()
	if err != nil {
		return err
	}
	var d struct {
		ReviewID string          `json:"review_id"`
		Reason   string          `json:"reason"`
		Fields   json.RawMessage `json:"fields"`
		Proposal json.RawMessage `json:"proposal"`
		Virtual  bool            `json:"virtual"`
	}
	if err := p.decode(&d); err != nil {
		return err
	}
	if d.ReviewID == "" {
		return errors.New("review_created without review_id")
	}
	p.notable = !d.Virtual
	var relPath sql.NullString
	if err := p.tx.QueryRowContext(p.ctx, `SELECT rel_path FROM files WHERE file_id = ? AND root = 'review'`, id).Scan(&relPath); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return p.exec(`INSERT INTO review_items(id, file_id, rel_path, created_seq, created_at, reason, fields, proposal_json, status, virtual, version)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'open', ?, 1)`,
		d.ReviewID, id, relPath, p.rec.Seq, p.rec.TS, d.Reason, rawOrNil(d.Fields), rawOrNil(d.Proposal), boolInt(d.Virtual))
}

func rawOrNil(r json.RawMessage) any {
	if len(r) == 0 || string(r) == "null" {
		return nil
	}
	b, err := journal.Canonicalize(json.RawMessage(r))
	if err != nil {
		return string(r)
	}
	return string(b)
}

// reviewResolved: approve/file resolve the item and make the file the sender's reference values
// (§14.1); unfile, reopen and vanished only change the item's status.
func (p *projector) reviewResolved() error {
	p.notable = true
	var d struct {
		ReviewID string `json:"review_id"`
		Action   string `json:"action"`
		Values   struct {
			Category string `json:"category"`
			Issuer   string `json:"issuer"`
			Date     string `json:"date"`
			Payment  string `json:"payment"`
		} `json:"values"`
		DirPattern  string `json:"dir_pattern"`
		NamePattern string `json:"name_pattern"`
		IssuerText  string `json:"issuer_text"`
		Corrected   bool   `json:"corrected"`
		Version     int64  `json:"version"`
	}
	if err := p.decode(&d); err != nil {
		return err
	}
	var fileID string
	var proposalJSON sql.NullString
	err := p.tx.QueryRowContext(p.ctx, `SELECT file_id, proposal_json FROM review_items WHERE id = ?`, d.ReviewID).Scan(&fileID, &proposalJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("review_resolved for unknown review item %s", d.ReviewID)
	}
	if err != nil {
		return err
	}
	status := map[string]string{"approve": "resolved", "file": "resolved", "unfile": "unfiled", "reopen": "open", "vanished": "vanished"}[d.Action]
	if status == "" {
		return fmt.Errorf("unknown review action %q", d.Action)
	}
	version := any(d.Version)
	if d.Version == 0 {
		version = nil
	}
	actorID := any(nil)
	if p.rec.ActorID != nil {
		actorID = *p.rec.ActorID
	}
	resolution, err := journal.Canonicalize(p.rec.Data)
	if err != nil {
		return err
	}
	if err := p.exec(`UPDATE review_items SET status = ?, version = COALESCE(?, version + 1), resolved_at = ?, resolved_by = ?, resolution_json = ?
		WHERE id = ?`, status, version, p.rec.TS, actorID, string(resolution), d.ReviewID); err != nil {
		return err
	}
	if status == "vanished" { // §8.4: the file left review/ without an action → gone
		return p.exec(`UPDATE files SET status = 'gone', root = NULL, rel_path = NULL, last_seq = ? WHERE file_id = ? AND root = 'review'`, p.rec.Seq, fileID)
	}
	if status != "resolved" {
		return nil
	}
	if err := p.exec(`UPDATE files SET category = ?, issuer = ?, issuer_text = ?, doc_date = COALESCE(?, doc_date), dir_pattern = ?, name_pattern = ?,
		payment = ?, method = 'user', last_seq = ? WHERE file_id = ?`, nullIf(d.Values.Category), nullIf(d.Values.Issuer), nullIf(d.IssuerText),
		nullIf(d.Values.Date), nullIf(d.DirPattern), nullIf(d.NamePattern), nullIf(d.Values.Payment), p.rec.Seq, fileID); err != nil {
		return err
	}
	// A resolved archived file is now a user reference: the reference set changed (§10.8).
	if _, st, _, err := p.fileMethodStatus(fileID); err != nil {
		return err
	} else if st == "archived" {
		if err := p.bumpRefs(); err != nil {
			return err
		}
	}
	// Approvals (§14.1): +1 when the resolution equals an LLM proposal, or a rule or archive
	// proposal while in supervised mode.
	if d.Corrected || !proposalJSON.Valid {
		return nil
	}
	var prop struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal([]byte(proposalJSON.String), &prop); err != nil {
		return err
	}
	mode, err := p.meta("mode")
	if err != nil {
		return err
	}
	if prop.Method == "llm" || ((prop.Method == "rule" || prop.Method == "archive") && mode == "supervised") {
		return p.exec(`INSERT INTO approvals(issuer_cf, category, count) VALUES (?, ?, 1)
			ON CONFLICT(issuer_cf, category) DO UPDATE SET count = count + 1`, fold.String(d.Values.Issuer), d.Values.Category)
	}
	return nil
}

func (p *projector) archiveMoved() error {
	p.notable = true
	id, err := p.needFile()
	if err != nil {
		return err
	}
	var d struct {
		To      loc `json:"to"`
		Learned *struct {
			CategoryAfter string `json:"category_after"`
			DirPattern    string `json:"dir_pattern"`
			NamePattern   string `json:"name_pattern"`
			// What the new name of an invoice says (C44); absent for other documents.
			Issuer  string  `json:"issuer"`
			Date    string  `json:"date"`
			Payment *string `json:"payment"`
		} `json:"learned"`
	}
	if err := p.decode(&d); err != nil {
		return err
	}
	if err := p.claimLoc(id, d.To); err != nil {
		return err
	}
	if err := p.exec(`UPDATE files SET root = ?, rel_path = ?, last_seq = ? WHERE file_id = ?`, d.To.Root, d.To.Path, p.rec.Seq, id); err != nil {
		return err
	}
	if d.Learned != nil {
		// A move is a correction by the user (§12.7): the file becomes a reference with method user.
		if err := p.exec(`UPDATE files SET category = COALESCE(?, category), dir_pattern = ?, name_pattern = ?, method = 'user'
			WHERE file_id = ?`, nullIf(d.Learned.CategoryAfter), nullIf(d.Learned.DirPattern), nullIf(d.Learned.NamePattern), id); err != nil {
			return err
		}
		if d.Learned.Payment != nil {
			if err := p.exec(`UPDATE files SET issuer = COALESCE(?, issuer), doc_date = COALESCE(?, doc_date), payment = ? WHERE file_id = ?`,
				nullIf(d.Learned.Issuer), nullIf(d.Learned.Date), nullIf(*d.Learned.Payment), id); err != nil {
				return err
			}
		}
	}
	return p.bumpRefs()
}

func (p *projector) archiveRemoved() error {
	p.notable = true
	id, err := p.needFile()
	if err != nil {
		return err
	}
	var d struct {
		WasReference bool `json:"was_reference"`
	}
	if err := p.decode(&d); err != nil {
		return err
	}
	if err := p.exec(`UPDATE files SET status = 'gone', root = NULL, rel_path = NULL, last_seq = ? WHERE file_id = ?`, p.rec.Seq, id); err != nil {
		return err
	}
	if d.WasReference {
		return p.bumpRefs()
	}
	return nil
}

func (p *projector) archiveAdded() error {
	id, err := p.needFile()
	if err != nil {
		return err
	}
	var d struct {
		To      loc    `json:"to"`
		Type    string `json:"type"`
		CopyOf  *loc   `json:"copy_of"`
		Trigger string `json:"trigger"`
	}
	if err := p.decode(&d); err != nil {
		return err
	}
	p.notable = d.Trigger != "index_archive" // the user asked for the import (§19.2)
	if d.CopyOf != nil {                     // the row stays with the file it already describes
		return p.exec(`UPDATE files SET last_seq = ? WHERE file_id = ?`, p.rec.Seq, id)
	}
	if err := p.claimLoc(id, d.To); err != nil {
		return err
	}
	method, status, _, err := p.fileMethodStatus(id)
	if err != nil {
		return err
	}
	// What an earlier run decided about the same content does not count for a file the user
	// filed: method and values stay NULL until the import (§16.3).
	if err := p.exec(`INSERT INTO files(file_id, first_seen, original_name, type, status, root, rel_path, archived_seq, last_seq)
		VALUES (?, ?, ?, ?, 'archived', ?, ?, ?, ?)
		ON CONFLICT(file_id) DO UPDATE SET type = COALESCE(excluded.type, type), status = 'archived', root = excluded.root,
			rel_path = excluded.rel_path, archived_seq = excluded.archived_seq, last_seq = excluded.last_seq,
			category = NULL, issuer = NULL, issuer_text = NULL, doc_date = NULL, method = NULL, dir_pattern = NULL, name_pattern = NULL, payment = NULL`,
		id, p.rec.TS, path.Base(d.To.Path), nullIf(d.Type), d.To.Root, d.To.Path, p.rec.Seq, p.rec.Seq); err != nil {
		return err
	}
	if status == "archived" && referenceMethods[method] {
		return p.bumpRefs()
	}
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

func (p *projector) ingestResult() error {
	p.notable = true
	var d struct {
		Status string `json:"status"`
	}
	if err := p.decode(&d); err != nil {
		return err
	}
	key := map[string]string{"ok": "ingested", "recovered_ok": "ingested", "duplicate_skipped": "duplicate_skipped", "failed": "ingest_failed"}[d.Status]
	if key == "" {
		return nil
	}
	return p.addStat(key, 1)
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
