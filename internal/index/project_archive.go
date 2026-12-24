package index

import (
	"path"
)

// Changes the user made in the archive (§12.7).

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
