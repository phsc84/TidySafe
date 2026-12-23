package ui

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// File detail: what a document is, how it was classified, its events, Correct and Confirm
// (§18.2, §18.5, Appendix J.2).

type previewBody struct {
	FileID    string
	Pages     []int
	MorePages string
}

// previewOf lists the pages to show; count 0 = unknown: the first page may still show something.
func previewOf(fileID string, count int) previewBody {
	b := previewBody{FileID: fileID}
	for n := 1; n <= min(max(count, 1), extract.MaxPreviewPages); n++ {
		b.Pages = append(b.Pages, n)
	}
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

type confirmForm struct {
	Categories   []option
	Issuer, Date string
	Learn        bool
	Errors       pipeline.FieldErrors
	CSRF         string
}

type fileBody struct {
	ID, Status  string
	Title       string
	Available   bool // there is a file to show and download
	Preview     previewBody
	Outcome     *outcome
	Decided     []decidedRow
	Steps       []trailStep
	Facts       []fact
	How         string
	RuleID      string
	RefID, Ref  string
	ReviewID    string // its item in the queue
	Masked      bool
	Version     int64
	Disabled    bool
	DryRun      bool
	CanCorrect  bool
	CSRFCorrect string
	Confirm     *confirmForm
	Events      []eventRow
}

var fileStatuses = map[string]string{"inbox": "In the inbox", "review": "In review", "archived": "In the archive", "duplicate": "Duplicate",
	"blocked": "Blocked", "gone": "No longer there"}

func (s *Server) filePage(w http.ResponseWriter, r *http.Request, user string) {
	s.renderFile(w, r, user, http.StatusOK, nil, nil, nil)
}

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

func (s *Server) noFile(w http.ResponseWriter, r *http.Request, user string, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		s.message(w, r, user, http.StatusNotFound, "Page not found", "There is no document with this ID.")
		return
	}
	s.unavailable(w, r, user, "File", err)
}

// renderFile shows a document as it is now; after a refused action with the message, the values
// the user entered and the errors per field.
func (s *Server) renderFile(w http.ResponseWriter, r *http.Request, user string, code int, fl *flash, entered *pipeline.ConfirmValues, errs pipeline.FieldErrors) {
	b, err := s.loadFileBody(r.PathValue("file_id"), r.URL.Query(), entered, errs)
	if err != nil {
		s.noFile(w, r, user, err)
		return
	}
	now, base := s.clk.Now(), "/documents/"+b.ID
	b.CSRFCorrect = s.csrfToken(user, base+"/correct", now)
	if b.Confirm != nil {
		b.Confirm.CSRF = s.csrfToken(user, base+"/confirm", now)
	}
	s.render(w, r, code, "file", "/documents", user, page{Title: b.Title, Crumb: "Document", Parent: &navItem{Name: "Documents", Path: "/documents"},
		Desc: "One document and everything that happened to it.", Flash: fl, Body: b})
}

// loadFileBody builds the page of a document; sql.ErrNoRows if there is none.
func (s *Server) loadFileBody(id string, q url.Values, entered *pipeline.ConfirmValues, errs pipeline.FieldErrors) (fileBody, error) {
	f, err := s.loadFile(id)
	if err != nil {
		return fileBody{}, err
	}
	v := s.b.View()
	p := v.Policy
	mask := masker(p, q)
	archived := f.status == "archived" && f.root == "archive_root"
	b := fileBody{ID: f.id, Status: fileStatuses[f.status], Version: f.version, Disabled: locked(v), DryRun: p.Runtime.Mode == config.ModeDryRun,
		Available: f.root != "" && f.rel != ""}
	show := func(t string) string {
		out := mask(t)
		b.Masked = b.Masked || out != t
		return out
	}
	where, title := f.rel, path.Base(f.rel)
	if f.root != "archive_root" {
		title = f.name
		if f.root != "" {
			where = f.root + "/" + f.rel
		}
	}
	category := f.category
	if c, ok := p.Categories[f.category]; ok {
		category = c.Label
	}
	b.Facts = []fact{{"Original name", show(f.name)}}
	if !archived { // else the path stands above
		b.Facts = append(b.Facts, fact{"Location", orDash(show(where))})
	}
	b.Facts = append(b.Facts, fact{"Category", orDash(category)}, fact{"Sender", orDash(show(f.issuer))}, fact{"Date", orDash(f.date)}, fact{"Type", orDash(f.ftype)})
	var ibans []string
	for _, iban := range extract.IBANs(s.b.Text(f.id)) {
		t := show(iban)
		if label := p.Accounts[iban]; label != "" {
			t += " (" + label + ")"
		}
		ibans = append(ibans, t)
	}
	if len(ibans) > 0 {
		b.Facts = append(b.Facts, fact{"IBAN", strings.Join(ibans, ", ")})
	}
	if err := s.b.Read(func(db *sql.DB) error { return b.load(db, p, show, f) }); err != nil {
		return b, err
	}

	if b.Outcome, err = s.loadOutcome(p, f); err != nil {
		return b, err
	}
	if err := s.b.Read(func(db *sql.DB) (err error) {
		b.Decided, b.Steps, err = loadTrail(db, p, show, f, b.Outcome, s.b.Text(f.id))
		return err
	}); err != nil {
		return b, err
	}
	if b.Outcome != nil {
		b.Outcome.place = placeOf(p, show, b.Outcome.rel, archived)
		b.Outcome.Path, b.Outcome.Folder = show(b.Outcome.Path), show(b.Outcome.Folder)
	}

	b.CanCorrect = archived
	if archived && f.method == "" {
		values := proposedConfirm(p, f.rel)
		if entered != nil {
			values = *entered
		}
		b.Confirm = &confirmForm{Categories: categoryChoices(p, values.Category), Issuer: values.Issuer, Date: values.Date,
			Learn: values.LearnScheme, Errors: errs}
	}
	b.Title = show(title)
	return b, nil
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

	type classification struct {
		Method   string `json:"method"`
		Conflict bool   `json:"archive_signal_conflict"`
		RuleID   string `json:"rule_id"`
		RefID    string `json:"ref_file_id"`
		Model    string `json:"model"`
		actor    string
	}
	var cls classification // the one the document has now
	pages := 0
	if err := each(db, `SELECT event, actor, data FROM events WHERE file_id = ? AND event IN ('extraction_done', 'classification') ORDER BY seq`,
		func(rows *sql.Rows) error {
			var event, data string
			var c classification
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
		}, f.id); err != nil {
		return err
	}
	if b.Available {
		b.Preview = previewOf(f.id, pages)
	}

	switch f.method {
	case "rule":
		b.How, b.RuleID = "By a rule", cls.RuleID
	case "archive":
		b.How = "Like an earlier document of this sender"
		ref, err := refName(db, show, cls.RefID)
		if err != nil {
			return err
		}
		if ref != "" {
			b.RefID, b.Ref = cls.RefID, ref
		}
	case "precedent":
		b.How = "Like a similar document in your archive"
		ref, err := refName(db, show, cls.RefID)
		if err != nil {
			return err
		}
		if ref != "" {
			b.RefID, b.Ref = cls.RefID, ref
		}
	case "user":
		b.How = "By you"
	case "imported":
		b.How = "Recognized by its folder and name in the archive"
		if cls.actor == "user" {
			b.How = "Confirmed by you"
		}
	case "llm", "llm_auto":
		b.How = "By the language model"
		if cls.Model != "" {
			b.How += " " + cls.Model
		}
	default:
		b.How = "Not yet"
		if f.status == "archived" {
			b.How = "Not at all. TidySafe only knows that the file is there."
		}
	}
	if f.status != "review" {
		return nil
	}
	err := db.QueryRow(`SELECT id FROM review_items WHERE file_id = ? AND status IN ('open', 'unfiled') AND virtual = 0
		ORDER BY created_seq DESC LIMIT 1`, f.id).Scan(&b.ReviewID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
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

// correct moves an archived document back to review (§14.1 Correct).
func (s *Server) correct(w http.ResponseWriter, r *http.Request, user string) {
	f, err := s.loadFile(r.PathValue("file_id"))
	if err != nil {
		s.noFile(w, r, user, err)
		return
	}
	version, _ := strconv.ParseInt(r.PostFormValue("version"), 10, 64) // 0 never matches: 409
	ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
	defer cancel()
	res, err := s.b.CorrectFile(ctx, f.id, version, "ui:"+user)
	if err != nil {
		code, text, _ := s.explain(err)
		s.renderFile(w, r, user, code, &flash{Error: true, Text: text}, nil, nil)
		return
	}
	s.redirect(w, r, "/waiting/"+res.ReviewID, "The document is back in review. Correct the values and file it again.")
}

// confirm makes a file the user added to the archive a reference (§12.7 Confirm).
func (s *Server) confirm(w http.ResponseWriter, r *http.Request, user string) {
	f, err := s.loadFile(r.PathValue("file_id"))
	if err != nil {
		s.noFile(w, r, user, err)
		return
	}
	field := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	version, _ := strconv.ParseInt(field("version"), 10, 64)
	v := pipeline.ConfirmValues{Category: field("category"), Issuer: field("issuer"), Date: formDate(s.b.View().Policy, field("category"), field("date"), field("month_only")), LearnScheme: field("learn_scheme") != ""}
	ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
	defer cancel()
	res, err := s.b.ConfirmFile(ctx, f.id, version, v, "ui:"+user)
	if err != nil {
		code, text, fields := s.explain(err)
		s.renderFile(w, r, user, code, &flash{Error: true, Text: text}, &v, fields)
		return
	}
	s.redirect(w, r, "/documents/"+f.id, confirmedText(res))
}
