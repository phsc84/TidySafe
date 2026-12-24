package index

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
)

// Events of the review (§14.1).

func (p *projector) reviewCreated() error {
	id, err := p.needFile()
	if err != nil {
		return err
	}
	var d event.ReviewCreated
	if err := p.decode(&d); err != nil {
		return err
	}
	if d.ReviewID == "" {
		return errors.New("review_created without review_id")
	}
	p.notable = !d.Virtual
	var fields any
	if d.Fields != nil {
		fields = rawOrNil(event.Raw(d.Fields))
	}
	var relPath sql.NullString
	if err := p.tx.QueryRowContext(p.ctx, `SELECT rel_path FROM files WHERE file_id = ? AND root = 'review'`, id).Scan(&relPath); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return p.exec(`INSERT INTO review_items(id, file_id, rel_path, created_seq, created_at, reason, fields, proposal_json, status, virtual, version)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'open', ?, 1)`,
		d.ReviewID, id, relPath, p.rec.Seq, p.rec.TS, d.Reason, fields, rawOrNil(d.Proposal), boolInt(d.Virtual))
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
	var d event.ReviewResolved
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
	if err := p.itemResolved(d, status); err != nil {
		return err
	}
	switch status {
	case "vanished": // §8.4: the file left review/ without an action → gone
		return p.exec(`UPDATE files SET status = 'gone', root = NULL, rel_path = NULL, last_seq = ? WHERE file_id = ? AND root = 'review'`, p.rec.Seq, fileID)
	case "resolved":
		var v event.Filed
		if d.Values.Filed != nil {
			v = *d.Values.Filed
		}
		if err := p.filedByUser(fileID, v, d.Kept); err != nil {
			return err
		}
		if !d.Corrected && proposalJSON.Valid {
			return p.countApproval(v, proposalJSON.String)
		}
	}
	return nil
}

// itemResolved records in the review item what the user did with it.
func (p *projector) itemResolved(d event.ReviewResolved, status string) error {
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
	return p.exec(`UPDATE review_items SET status = ?, version = COALESCE(?, version + 1), resolved_at = ?, resolved_by = ?, resolution_json = ?
		WHERE id = ?`, status, version, p.rec.TS, actorID, string(resolution), d.ReviewID)
}

// filedByUser gives the file the values of the user. If it is archived already, it is a reference
// from now on, and the reference set changed (§10.8).
func (p *projector) filedByUser(fileID string, v event.Filed, k *event.Kept) error {
	var kept event.Kept
	if k != nil {
		kept = *k
	}
	if err := p.exec(`UPDATE files SET category = ?, issuer = ?, issuer_text = ?, doc_date = COALESCE(?, doc_date), dir_pattern = ?, name_pattern = ?,
		payment = ?, method = 'user', last_seq = ? WHERE file_id = ?`, nullIf(v.Category), nullIf(v.Issuer), nullIf(kept.IssuerText),
		nullIf(v.Date), nullIf(kept.DirPattern), nullIf(kept.NamePattern), nullIf(v.Payment), p.rec.Seq, fileID); err != nil {
		return err
	}
	_, status, _, err := p.fileMethodStatus(fileID)
	if err != nil {
		return err
	}
	if status == "archived" {
		return p.bumpRefs()
	}
	return nil
}

// countApproval counts a resolution that equals an LLM proposal, or a rule or archive proposal
// while in supervised mode (§14.1).
func (p *projector) countApproval(v event.Filed, proposal string) error {
	var prop struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal([]byte(proposal), &prop); err != nil {
		return err
	}
	mode, err := p.meta("mode")
	if err != nil {
		return err
	}
	if prop.Method == "llm" || ((prop.Method == "rule" || prop.Method == "archive") && mode == "supervised") {
		return p.exec(`INSERT INTO approvals(issuer_cf, category, count) VALUES (?, ?, 1)
			ON CONFLICT(issuer_cf, category) DO UPDATE SET count = count + 1`, fold.String(v.Issuer), v.Category)
	}
	return nil
}
