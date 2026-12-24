package api

import (
	"database/sql"
	"path"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/wire"
)

// One row per document, as the Dashboard and Documents list them (C103–C105):
// its result in words, its sender and its place.

type docRow struct {
	FileID, Time, Name, Result, Sender string
	Category, Date, Decided            string // Documents only (C105)
	Folder                             string // the folder of a filed document, its full path
	Waiting                            bool
	place                              *wire.Place
	reviewID                           string
}

// docState is what the index says about a document beyond its files row.
type docState struct {
	f         fileRow
	reviewID  string // open item the Dashboard lists (in dry run also the virtual one)
	unfiled   bool
	lastEvent string // the last notable event of the document
	wouldFile bool   // dry run: the last decision files it
	deferred  bool   // waiting since the last decision
	trash     string // why it is in the trash: delete or return
}

// trashResults name a document in the trash by the reason it is there (C143).
var trashResults = map[string]string{"delete": "In the bin", "return": "Moved to Downloads"}

const fileFields = `f.file_id, f.original_name, COALESCE(f.type, ''), f.status, COALESCE(f.root, ''), COALESCE(f.rel_path, ''),
	COALESCE(f.category, ''), COALESCE(f.issuer, ''), COALESCE(f.doc_date, ''), COALESCE(f.method, ''), f.last_seq`

const fileColumns = "SELECT " + fileFields + " FROM files f "

func scanFile(scan func(...any) error) (fileRow, error) {
	var f fileRow
	err := scan(&f.id, &f.name, &f.ftype, &f.status, &f.root, &f.rel, &f.category, &f.issuer, &f.date, &f.method, &f.version)
	return f, err
}

// docStateQuery: "+notable" keeps SQLite from looking for the last notable event of the document among
// those of all documents (idx_events_notable); by document there are a few (idx_events_file).
const docStateQuery = `SELECT
		COALESCE((SELECT r.id FROM review_items r JOIN files f ON f.file_id = r.file_id WHERE r.file_id = ?1 AND r.status = 'open' AND ` + listedItemN + `
			ORDER BY r.created_seq DESC LIMIT 1), ''),
		EXISTS (SELECT 1 FROM review_items WHERE file_id = ?1 AND status = 'unfiled'),
		COALESCE((SELECT event FROM events WHERE file_id = ?1 AND +notable = 1 ORDER BY seq DESC LIMIT 1), ''),
		COALESCE((SELECT data->>'decision' FROM events WHERE file_id = ?1 AND event = 'decision' ORDER BY seq DESC LIMIT 1), '') = 'file',
		EXISTS (SELECT 1 FROM events WHERE file_id = ?1 AND event = 'file_deferred'
			AND seq > COALESCE((SELECT MAX(seq) FROM events WHERE file_id = ?1 AND event = 'decision'), 0)),
		COALESCE((SELECT t.why FROM trash t JOIN files f ON f.rel_path = t.rel_path AND f.root = 'trash' WHERE f.file_id = ?1), '')`

// loadDocState reads the state of one document; db is already open for reading.
func loadDocState(db *sql.DB, dry bool, f fileRow) (docState, error) {
	d := docState{f: f}
	err := db.QueryRow(docStateQuery, f.id, dry).
		Scan(&d.reviewID, &d.unfiled, &d.lastEvent, &d.wouldFile, &d.deferred, &d.trash)
	d.wouldFile = d.wouldFile && dry
	return d, err
}

// listedItemN is listedItem with the dry-run argument as ?2.
const listedItemN = `(r.virtual = 0 OR (?2 AND f.status = 'inbox' AND NOT EXISTS (
	SELECT 1 FROM events e WHERE e.file_id = r.file_id AND e.event = 'decision' AND e.seq > r.created_seq)))`

// result names where a document stands, in the words of §18.6.
func (d docState) result() string {
	switch d.f.status {
	case "archived":
		if d.lastEvent == "archive_moved" {
			return "Moved by you"
		}
		return "Filed"
	case "duplicate":
		return "Duplicate"
	case "blocked":
		return "Blocked"
	case "gone":
		if t := trashResults[d.trash]; t != "" {
			return t
		}
		return "Removed"
	}
	switch {
	case d.reviewID != "":
		return "Waiting for you"
	case d.unfiled:
		return "Left unfiled"
	case d.wouldFile:
		return "Would be filed"
	case d.deferred:
		return "Postponed"
	case d.f.status == "review":
		return "In review"
	}
	return "In the inbox"
}

// docRow turns a state into a row; it reads the target of an unfiled document, so it runs
// outside of a read of the index.
func (s *Server) docRow(p *config.Policy, show func(string) string, d docState, when string) docRow {
	f := d.f
	row := docRow{FileID: f.id, Time: when, Name: show(f.name), Result: d.result(), Sender: show(f.issuer), Category: f.category, Date: f.date}
	if d.reviewID != "" {
		row.Waiting, row.reviewID = true, d.reviewID
	}
	at := func(pl wire.Place) { row.place = &pl }
	switch {
	case f.root == "archive_root" && f.rel != "":
		at(placeOf(p, show, f.rel, f.status == "archived"))
		if f.status == "archived" {
			row.Folder = show(fullPath(p, path.Dir(f.rel)))
		}
	case f.status == "duplicate":
		at(wire.Place{Folder: "Duplicates", File: show(path.Base(f.rel))})
	case f.status == "inbox" || f.status == "review":
		if o, err := s.loadOutcome(p, f); err == nil && o != nil {
			at(placeOf(p, show, o.rel, false))
		}
	}
	return row
}
