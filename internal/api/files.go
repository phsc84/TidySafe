package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

// File detail: what a document is, how it was classified, its events, Correct and Confirm
// (§18.6, Appendix J.2).

type previewBody struct {
	Pages     int
	MorePages string
}

// previewOf says how many pages to show; count 0 = unknown: the first page may still show something.
func previewOf(count int) previewBody {
	b := previewBody{Pages: min(max(count, 1), extract.MaxPreviewPages)}
	if count > extract.MaxPreviewPages {
		b.MorePages = fmt.Sprintf("First %d of %d pages", extract.MaxPreviewPages, count)
	}
	return b
}

// fileRow is a files row.
type fileRow struct {
	id, name, ftype, status, root, rel, category, issuer, date, method string
	version                                                            int64
}

type fileBody struct {
	ID, Status string
	Title      string
	Available  bool // there is a file to show and download
	Preview    previewBody
	Outcome    *outcome
	Decided    []decidedRow
	Steps      []trailStep
	Facts      []fact
	How        string
	RuleID     string
	RefID, Ref string
	ReviewID   string // its item in the queue
	Masked     bool
	Version    int64
	DryRun     bool
	CanCorrect bool
	Trash      *wire.Trash
	Confirm    *pipeline.ConfirmValues // what folder and name say about a file TidySafe only knows
	Events     []eventRow
}

var fileStatuses = map[string]string{"inbox": "In the inbox", "review": "In review", "archived": "In the archive", "duplicate": "Duplicate",
	"blocked": "Blocked", "gone": "No longer there"}

func (s *Server) loadFile(id string) (fileRow, error) {
	f := fileRow{id: id}
	if !fileIDRE.MatchString(id) {
		return f, sql.ErrNoRows
	}
	err := s.b.Read(func(db *sql.DB) error {
		return db.QueryRow(`SELECT original_name, COALESCE(type, ''), status, COALESCE(root, ''), COALESCE(rel_path, ''), COALESCE(category, ''),
			COALESCE(issuer, ''), COALESCE(doc_date, ''), COALESCE(method, ''), last_seq FROM files WHERE file_id = ?`, id).
			Scan(&f.name, &f.ftype, &f.status, &f.root, &f.rel, &f.category, &f.issuer, &f.date, &f.method, &f.version)
	})
	return f, err
}

func (s *Server) loadFileBody(id string, q url.Values) (fileBody, error) {
	f, err := s.loadFile(id)
	if err != nil {
		return fileBody{}, err
	}
	p := s.b.View().Policy
	mask := masker(p, q)
	archived := f.status == "archived" && f.root == "archive_root"
	b := fileBody{ID: f.id, Status: fileStatuses[f.status], Version: f.version, DryRun: p.Runtime.Mode == config.ModeDryRun,
		Available: f.root != "" && f.rel != ""}
	show := func(t string) string {
		out := mask(t)
		b.Masked = b.Masked || out != t
		return out
	}
	text := s.b.Text(f.id)
	b.facts(p, show, f, archived, text)
	if err := s.b.Read(func(db *sql.DB) error {
		if f.root == "trash" {
			if err := b.loadTrash(db, p, f); err != nil {
				return err
			}
		}
		return b.load(db, p, show, f)
	}); err != nil {
		return b, err
	}

	if b.Outcome, err = s.loadOutcome(p, f); err != nil {
		return b, err
	}
	if err := s.b.Read(func(db *sql.DB) (err error) {
		b.Decided, b.Steps, err = loadTrail(db, p, show, f, b.Outcome, text)
		return err
	}); err != nil {
		return b, err
	}
	if b.Outcome != nil {
		b.Outcome.place = placeOf(p, show, b.Outcome.rel, archived)
	}

	b.CanCorrect = archived
	if archived && f.method == "" {
		values := proposedConfirm(p, f.rel)
		b.Confirm = &values
	}
	b.Title = show(f.name)
	if f.root == "archive_root" {
		b.Title = show(path.Base(f.rel))
	}
	return b, nil
}

// facts fills what is known about the document.
func (b *fileBody) facts(p *config.Policy, show func(string) string, f fileRow, archived bool, text string) {
	b.Facts = []fact{{"Original name", show(f.name)}}
	if !archived { // else the path stands above
		where := f.rel
		switch f.root {
		case "archive_root", "":
		case "trash":
			where = "Bin"
		default:
			where = f.root + "/" + f.rel
		}
		b.Facts = append(b.Facts, fact{"Location", orDash(show(where))})
	}
	category := f.category
	if c, ok := p.Categories[f.category]; ok {
		category = c.Label
	}
	b.Facts = append(b.Facts, fact{"Category", orDash(category)}, fact{"Sender", orDash(show(f.issuer))}, fact{"Date", orDash(f.date)}, fact{"Type", orDash(f.ftype)})
	if ibans := ibanTexts(p, text, show); ibans != "" {
		b.Facts = append(b.Facts, fact{"IBAN", ibans})
	}
}

// loadTrash says why the document is in the trash, and until when.
func (b *fileBody) loadTrash(db *sql.DB, p *config.Policy, f fileRow) error {
	var at, why string
	err := db.QueryRow(`SELECT at, why FROM trash WHERE rel_path = ?`, f.rel).Scan(&at, &why)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	b.Status = trashResults[why]
	text := "You deleted it"
	if why == "return" {
		text = "You moved it back to Downloads"
	}
	text += " on " + localTime(at, p.Location) + "."
	if t, err := time.Parse(journal.TimeLayout, at); err == nil {
		text += " TidySafe keeps it in the bin until " + trashEnd(t, p.Location) + ", then it is removed for good."
	}
	b.Trash = &wire.Trash{Text: text, CanRestore: !b.DryRun}
	return nil
}

// load fills the timeline, the preview and how the document was classified.
func (b *fileBody) load(db *sql.DB, p *config.Policy, show func(string) string, f fileRow) error {
	if err := each(db, eventColumns+`FROM events e LEFT JOIN files f ON f.file_id = e.file_id WHERE e.file_id = ? ORDER BY e.seq`,
		func(rows *sql.Rows) error {
			row, err := scanEvent(rows, show, p.Location)
			b.Events = append(b.Events, row)
			return err
		}, f.id); err != nil {
		return err
	}
	pages, cls, err := loadFileReading(db, f)
	if err != nil {
		return err
	}
	if b.Available {
		b.Preview = previewOf(pages)
	}
	if err := b.classified(db, show, f, cls); err != nil {
		return err
	}
	if f.status != "review" {
		return nil
	}
	err = db.QueryRow(`SELECT id FROM review_items WHERE file_id = ? AND status IN ('open', 'unfiled') AND virtual = 0
		ORDER BY created_seq DESC LIMIT 1`, f.id).Scan(&b.ReviewID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

type fileClassification struct {
	Method   string `json:"method"`
	Conflict bool   `json:"archive_signal_conflict"`
	RuleID   string `json:"rule_id"`
	RefID    string `json:"ref_file_id"`
	Model    string `json:"model"`
	actor    string
}

// loadFileReading reads the number of pages and the classification the document has now.
func loadFileReading(db *sql.DB, f fileRow) (pages int, cls fileClassification, err error) {
	err = each(db, `SELECT event, actor, data FROM events WHERE file_id = ? AND event IN ('extraction_done', 'classification') ORDER BY seq`,
		func(rows *sql.Rows) error {
			var event, data string
			var c fileClassification
			if err := rows.Scan(&event, &c.actor, &data); err != nil {
				return err
			}
			if event == "extraction_done" {
				var ex struct {
					Pages int `json:"page_count"`
				}
				if err := json.Unmarshal([]byte(data), &ex); err != nil {
					return err
				}
				if ex.Pages > 0 { // a rekey has none (§15.5)
					pages = ex.Pages
				}
				return nil
			}
			if err := json.Unmarshal([]byte(data), &c); err != nil {
				return err
			}
			if !c.Conflict && c.Method == strings.TrimSuffix(f.method, "_auto") {
				cls = c
			}
			return nil
		}, f.id)
	return pages, cls, err
}

// learnedFrom words a classification by another document.
var learnedFrom = map[string]string{
	"archive":   "Like an earlier document of this sender",
	"precedent": "Like a similar document in your archive",
}

// classified says how the document was classified.
func (b *fileBody) classified(db *sql.DB, show func(string) string, f fileRow, cls fileClassification) (err error) {
	switch f.method {
	case "rule":
		b.How, b.RuleID = "By a rule", cls.RuleID
	case "archive", "precedent":
		b.How = learnedFrom[f.method]
		b.RefID, b.Ref, err = reference(db, show, cls.RefID)
	case "user":
		b.How = "By you"
	case "imported":
		b.How = either(cls.actor == "user", "Confirmed by you", "Recognized by its folder and name in the archive")
	case "llm", "llm_auto":
		b.How = "By the language model" + prefixed(" ", cls.Model)
	default:
		b.How = either(f.status == "archived", "Not at all. TidySafe only knows that the file is there.", "Not yet")
	}
	return err
}

// reference returns the id of a reference and its name; both "" if it is unknown.
func reference(db *sql.DB, show func(string) string, fileID string) (id, name string, err error) {
	name, err = refName(db, show, fileID)
	if err != nil || name == "" {
		return "", "", err
	}
	return fileID, name, nil
}

// refName names the reference of an archive match: its file name and date; "" if it is unknown.
func refName(db *sql.DB, show func(string) string, fileID string) (string, error) {
	if !fileIDRE.MatchString(fileID) {
		return "", nil
	}
	var name, date string
	err := db.QueryRow(`SELECT COALESCE(rel_path, original_name), COALESCE(doc_date, '') FROM files WHERE file_id = ?`, fileID).Scan(&name, &date)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	name = show(path.Base(name))
	if date != "" && !strings.Contains(name, date) {
		name += " of " + date
	}
	return name, nil
}

var dateInNameRE = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)[0-9]{2}-[0-9]{2}(?:-[0-9]{2})?)(?:[^0-9]|$)`)

// proposedConfirm pre-fills the form from the place of the file: the category if the folder
// belongs to exactly one, the date if the name contains one.
func proposedConfirm(p *config.Policy, rel string) pipeline.ConfirmValues {
	var v pipeline.ConfirmValues
	n := 0
	for id, c := range p.Categories {
		if naming.DirMatches(c.Dir, path.Dir(rel)) {
			v.Category = id
			n++
		}
	}
	if n != 1 {
		v.Category = ""
	}
	if m := dateInNameRE.FindStringSubmatch(path.Base(rel)); m != nil {
		if _, err := dates.Parse(m[1]); err == nil {
			v.Date = m[1]
		}
	}
	return v
}

// --- actions ---
