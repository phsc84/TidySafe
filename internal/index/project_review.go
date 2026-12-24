package index

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/phsc84/tidysafe/internal/journal"
)

// Events of the review (§14.1).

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
