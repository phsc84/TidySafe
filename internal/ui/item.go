package ui

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// The review item page (§18.5, Appendix J.2) and the document itself: page images and download.

const maxFolders = 300 // folder suggestions

// reasonTexts explain the reasons of §10.6.
var reasonTexts = map[string]string{
	"no_rule":              "No rule and no earlier document of this sender decides where it belongs.",
	"like_archived":        "TidySafe does not know this sender, or not this kind of document of it, but similar documents are in your archive. Please check the proposal.",
	"rule_conflict":        "Several rules with the same priority disagree.",
	"no_date":              "No document date was found.",
	"date_ambiguous":       "Several dates could be the document date.",
	"invalid_issuer":       "The issuer cannot be used in a file name.",
	"too_large":            "The file is too large to be read.",
	"unsupported_type":     "The file type is not supported, or the extension does not match the content.",
	"extraction_failed":    "The document could not be read.",
	"supervised":           "Supervised mode: every document is approved by you.",
	"undone":               "It was moved back from the archive.",
	"name_exhausted":       "All names up to _99 are taken in the target folder.",
	"action_failed":        "Moving it failed repeatedly.",
	"llm_proposal":         "TidySafe does not know this sender, or not this kind of document of it. The language model made a proposal; please check it.",
	"llm_ungrounded_field": "The language model read a sender that does not stand in the document. Please enter it.",
	"llm_context_overflow": "The document is too long for the language model.",
	"llm_invalid_output":   "The language model gave no usable answer.",
	"sender_open":          "Several senders you know could have sent this. Please choose the right one.",
	"payment_open":         "Everything is prepared except what the invoice cannot tell: when, or how, it was paid.",
	"name_taken":           "An invoice of this sender, day and payment method is already filed. Please add a suffix to tell them apart.",
	"new_account":          "The folder of this account or client is not known yet. Enter it once; later documents go there.",
	"unknown_category":     "The language model found no matching category.",
}

type option struct {
	ID, Label string
	Selected  bool
	Dir, Name string // templates for the live target (app.js); the server computes the real one
	Paid      bool   // named by payment date and method (C44)
	By        string // account or client, if each has its own folder (C42)
}

type fact struct{ Name, Text string }

type itemBody struct {
	Title, Status                  string // name and one line below it
	ID, FileID, Reason, ReasonText string
	Check                          []string
	Preview                        previewBody
	Facts                          []fact
	Masked                         bool // offer to reveal
	Source, RefID, RefName, RuleID string
	Prev, Next                     string // the items around it in the queue
	Pos, Total                     int    // 0 if it is not open
	More                           bool   // show the fields for an own folder and name
	CanRule, SeveralKinds          bool   // a rule can be made; it is suggested

	CanFile, CanReopen, Disabled bool
	CanTry                       bool // dry run: the form shows the result, nothing is filed
	Tried                        bool
	Result                       result
	Taken                        bool   // another document has this name
	Root, Sep, Path              string // archive_root as the user sees it; the full path
	Printed                      string
	Usual                        []option // senders with their usual payment method (Name), for app.js
	Note                         string   // the state, if there is no form
	Version                      int64
	Values                       pipeline.ResolveValues
	Errors                       pipeline.FieldErrors
	Categories                   []option
	Folders                      []string
	Senders                      []string // possible senders
	Known                        []string // all senders, as suggestions
	Payments                     []option // none if no category is named by payment
	Dir, File, Ext               string   // computed folder, base name, extension
	CSRFFile, CSRFUnfile, CSRFRe string
}

// masker hides IBANs unless the policy or this request says otherwise (§18.6).
func masker(p *config.Policy, q url.Values) func(string) string {
	if !p.UI.MaskSensitive || q.Get("reveal") == "1" {
		return func(t string) string { return t }
	}
	return maskIBANs
}

func (s *Server) reviewItemPage(w http.ResponseWriter, r *http.Request, user string) {
	s.renderItem(w, r, user, http.StatusOK, nil, nil, nil)
}

func (s *Server) noItem(w http.ResponseWriter, r *http.Request, user string, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		s.message(w, r, user, http.StatusNotFound, "Page not found", "There is no review item with this number.")
		return
	}
	s.unavailable(w, r, user, "Review", err)
}

// renderItem shows an item as it is now; after a refused action with the message, the values
// the user entered and the errors per field.
func (s *Server) renderItem(w http.ResponseWriter, r *http.Request, user string, code int, fl *flash, entered *pipeline.ResolveValues, errs pipeline.FieldErrors) {
	b, it, err := s.loadItemBody(r.PathValue("id"), r.URL.Query(), entered, errs)
	if err != nil {
		s.noItem(w, r, user, err)
		return
	}
	now, base := s.clk.Now(), "/waiting/"+it.ID
	b.CSRFFile, b.CSRFUnfile, b.CSRFRe = s.csrfToken(user, base+"/file", now), s.csrfToken(user, base+"/unfile", now), s.csrfToken(user, base+"/reopen", now)
	s.render(w, r, code, "item", "/", user, page{Title: b.Title, Crumb: it.ID, Parent: &navItem{Name: "Dashboard", Path: "/"},
		Desc: b.Status, Flash: fl, Body: b})
}

// loadItemBody builds the page of an item; sql.ErrNoRows if there is none.
func (s *Server) loadItemBody(id string, q url.Values, entered *pipeline.ResolveValues, errs pipeline.FieldErrors) (itemBody, reviewItem, error) {
	it, err := s.loadItem(id)
	if err != nil {
		return itemBody{}, it, err
	}
	v := s.b.View()
	p := v.Policy
	show := masker(p, q)
	text := s.b.Text(it.FileID)
	b := itemBody{ID: it.ID, FileID: it.FileID, Reason: shortReason(it.Reason), ReasonText: reasonTexts[it.Reason], Check: it.Fields,
		Version: it.Version, Disabled: locked(v), Values: it.values(), Errors: errs, Ext: it.ext()}
	if entered != nil {
		b.Values = *entered
	}
	usual := map[string]string{}
	if err := s.b.Read(func(db *sql.DB) error {
		var err error
		if usual, err = pipeline.UsualPayments(db, p); err != nil {
			return err
		}
		return b.load(db, p, show, it, text)
	}); err != nil {
		return b, it, err
	}
	switch {
	case it.Virtual:
		b.CanTry = true
	case it.Status == "unfiled":
		b.Note, b.CanReopen = "Left unfiled. The file stays in the review folder.", true
	case it.Status == "resolved" && it.Root == "archive_root":
		b.Note = "Filed as " + show(it.Rel) + "."
	case it.Status == "resolved":
		b.Note = "This item is resolved."
	case it.Status == "vanished":
		b.Note = "The file is no longer in the review folder."
	case p.Runtime.Mode == config.ModeDryRun:
		b.CanTry = true
	default:
		b.CanFile = true
	}
	if pr := it.Proposal; pr != nil {
		for _, i := range pr.Issuers {
			b.Senders = append(b.Senders, show(i))
		}
		if dirs := similarFolders(pr); len(dirs) > 0 {
			b.Facts = append(b.Facts, fact{"Similar ones are also in", show(strings.Join(dirs, ", "))})
			if pr.Date != "" { // else they still have open marks
				b.Folders = append(dirs, b.Folders...)
			}
		}
		if len(b.Senders) > 0 {
			b.Facts = append(b.Facts, fact{"Possible senders", strings.Join(b.Senders, ", ")})
		}
		add := func(name, value string) {
			if value != "" {
				b.Facts = append(b.Facts, fact{name, show(value)})
			}
		}
		if !b.CanFile && !b.CanTry {
			add("Category", p.Categories[pr.Category].Label)
			add("Sender", pr.Issuer)
			add("Date", pr.Date)
			add("Paid with", pr.Payment)
		}
	}
	if b.CanTry {
		b.Note = "Dry run: nothing is filed or stored. Fill in what is missing to see what TidySafe would do."
		if v, ok := tryValues(p, q); ok {
			b.Values, b.Errors = s.try(it, p, v, usual)
			b.Tried = true
		}
	}
	if b.CanFile || b.CanTry {
		b.Printed = printedDates(it)
		b.Check = nil // the form says what to add
		if it.Reason == decide.ReasonDateAmbiguous || it.Reason == decide.ReasonInvalidIssuer {
			b.Check = it.Fields
		}
		for _, known := range b.Known {
			if m := usual[pipeline.FoldIssuer(known)]; m != "" {
				b.Usual = append(b.Usual, option{Label: known, Name: m})
			}
		}
		b.Categories = categoryOptions(p, it, b.Values.Category, text)
		for _, c := range b.Categories {
			if c.Paid && b.Payments == nil {
				b.Payments = paymentOptions(p, b.Values.Payment)
			}
		}
		plain := b.Values
		plain.Suffix = "" // the placeholder of the file name field
		if dir, name, ok := it.computed(p, plain, text); ok {
			b.Dir, b.File = dir, strings.TrimSuffix(name, "."+b.Ext)
		}
		b.Result = it.result(p, b.Values, text)
		if err := s.b.Read(func(db *sql.DB) (err error) { b.Taken, err = nameTaken(db, it.FileID, b.Result); return err }); err != nil {
			return b, it, err
		}
		b.More = b.Taken || b.Values.Dir != "" || b.Values.Name != "" || b.Values.Suffix != "" || strings.Contains(b.Result.Dir, "‹folder of this ")
		for _, f := range []string{"dir", "name", "suffix"} {
			b.More = b.More || errs[f] != "" || b.Errors[f] != ""
		}
		b.Root, b.Sep = archiveRoot(p)
		b.Path = show(fullPath(p, b.Result.Dir+"/"+b.Result.File))
		b.Result.Dir, b.Result.File = show(shownDir(p, b.Result.Dir)), show(b.Result.File)
		b.Dir, b.Values.Dir = shownDir(p, b.Dir), shownDir(p, b.Values.Dir)
		for i, f := range b.Folders {
			b.Folders[i] = shownDir(p, f)
		}
	}
	if b.Prev, b.Next, b.Pos, b.Total, err = s.neighbors(it.ID); err != nil {
		return b, it, err
	}
	b.Title, b.Status = show(it.Name), "In review since "+localTime(it.Created, p.Location)+"."
	if it.Virtual {
		b.Status = "In the inbox. TidySafe would ask you about it."
	}
	return b, it, nil
}

// similarFolders are the other folders of similar documents (§10.9), for the date of this one.
func similarFolders(pr *decide.Proposal) []string {
	year, month := "‹year›", "‹month›"
	if date, err := dates.Parse(pr.Date); err == nil {
		year, month = fmt.Sprintf("%04d", date.Y), fmt.Sprintf("%02d", date.M)
	}
	var out []string
	for _, dir := range pr.Dirs {
		out = append(out, strings.NewReplacer("{year}", year, "{month}", month).Replace(dir))
	}
	return out
}

func paymentOptions(p *config.Policy, selected string) []option {
	var out []option
	for name := range p.Payments {
		out = append(out, option{ID: name, Label: name, Selected: name == selected})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

// load fills the facts, the pages, the source of the proposal and the folder suggestions.
func (b *itemBody) load(db *sql.DB, p *config.Policy, show func(string) string, it reviewItem, text string) error {
	var ex struct {
		Pages int   `json:"page_count"`
		OCR   *bool `json:"ocr_used"`
	}
	type classification struct {
		Method   string `json:"method"`
		RefID    string `json:"ref_file_id"`
		Conflict bool   `json:"archive_signal_conflict"`
		Model    string `json:"model"`
		// SenderCategories: the sender sends documents of several kinds.
		SenderCategories []string `json:"sender_categories"`
	}
	var cls classification
	if err := each(db, `SELECT event, data FROM events WHERE file_id = ? AND event IN ('extraction_done', 'classification') AND seq < ? ORDER BY seq`,
		func(rows *sql.Rows) error {
			var event, data string
			if err := rows.Scan(&event, &data); err != nil {
				return err
			}
			if event == "classification" {
				cls = classification{}
				err := json.Unmarshal([]byte(data), &cls)
				b.SeveralKinds = b.SeveralKinds || cls.Conflict || len(cls.SenderCategories) > 0
				return err
			}
			return json.Unmarshal([]byte(data), &ex) // a rekey has no page count and keeps the old one (§15.5)
		}, it.FileID, it.CreatedSeq); err != nil {
		return err
	}

	b.CanRule = text != ""
	b.Facts = []fact{{"Type", orDash(it.Type)}}
	if ex.Pages > 0 {
		b.Facts = append(b.Facts, fact{"Pages", strconv.Itoa(ex.Pages)})
	}
	if ex.OCR != nil {
		b.Facts = append(b.Facts, fact{"Text", map[bool]string{true: "read by OCR", false: "from the file"}[*ex.OCR]})
	}
	var ibans []string
	for _, iban := range extract.IBANs(text) {
		t := show(iban)
		b.Masked = b.Masked || t != iban
		if label := p.Accounts[iban]; label != "" {
			t += " (" + label + ")"
		}
		ibans = append(ibans, t)
	}
	if len(ibans) > 0 {
		b.Facts = append(b.Facts, fact{"IBAN", strings.Join(ibans, ", ")})
	}

	if (ex.Pages > 0 || it.Type != "") && it.Reason != decide.ReasonTooLarge && it.FileStatus != "gone" {
		b.Preview = previewOf(it.FileID, ex.Pages)
	}

	switch pr := it.Proposal; {
	case pr == nil && cls.Conflict:
		b.Source = "None. There is an earlier document of this sender, but this one looks like another category."
	case pr == nil:
		b.Source = "None. Please enter the values."
	case it.Reason == pipeline.ReasonUndone:
		b.Source = "The values it was filed with"
	case pr.Method == "rule":
		b.Source, b.RuleID = "Rule "+pr.RuleID, pr.RuleID
	case pr.Method == "archive":
		b.Source = "Like an earlier document of this sender"
		ref, err := refName(db, show, cls.RefID)
		if err != nil {
			return err
		}
		if ref != "" {
			b.RefID, b.RefName = cls.RefID, ref
		}
	case pr.Method == "precedent":
		b.Source = "Like a similar document in your archive"
		ref, err := refName(db, show, cls.RefID)
		if err != nil {
			return err
		}
		if ref != "" {
			b.RefID, b.RefName = cls.RefID, ref
		}
	case pr.Method == "llm":
		b.Source = strings.TrimSpace("Language model " + cls.Model) // its confidence says nothing (C54)
	default:
		b.Source = orDash(methodNames[pr.Method])
	}

	seen := map[string]bool{}
	if err := each(db, `SELECT rel_path FROM files WHERE status = 'archived' AND root = 'archive_root'`, func(rows *sql.Rows) error {
		var rel string
		if err := rows.Scan(&rel); err != nil {
			return err
		}
		dir := path.Dir(rel)
		if dir == "." || seen[dir] {
			return nil
		}
		seen[dir] = true
		if _, err := naming.CheckDirOverride(dir); err == nil && show(dir) == dir { // only what the form accepts
			b.Folders = append(b.Folders, dir)
		}
		return nil
	}); err != nil {
		return err
	}
	if err := each(db, `SELECT DISTINCT issuer FROM files WHERE status = 'archived' AND issuer IS NOT NULL ORDER BY issuer COLLATE NOCASE LIMIT 500`,
		func(rows *sql.Rows) error {
			var issuer string
			err := rows.Scan(&issuer)
			if t := show(issuer); t == issuer {
				b.Known = append(b.Known, t)
			}
			return err
		}); err != nil {
		return err
	}
	sort.Strings(b.Folders)
	b.Folders = b.Folders[:min(len(b.Folders), maxFolders)]
	return nil
}

// categoryOptions lists the categories by precedence, each with the templates of the live
// target; {label}, {category} and {account?} are already filled in.
func categoryOptions(p *config.Policy, it reviewItem, selected, text string) []option {
	var out []option
	for id, c := range p.Categories {
		// The issuer and the date only let learned patterns be checked; the templates are used.
		params, known := pipeline.ComputedParams(p, pipeline.ResolveValues{Category: id, Issuer: "X", Payment: "X"}, dates.Date{Y: 2000, M: 1, D: 1}, it.Proposal, it.Own, text, it.ext())
		if !known {
			params.DirTemplate = "" // the user has to enter the folder
		}
		out = append(out, option{ID: id, Label: c.Label, Selected: id == selected, Dir: statedYear(c, params.DirTemplate, text), Paid: p.HasPayment(id), By: c.SeparateBy,
			Name: strings.NewReplacer("{label}", c.Label, "{category}", id, "{account?}", naming.AccountPart(params.IBANs, p.Accounts)).Replace(params.NameTemplate)})
	}
	byPrecedence(p, out)
	return out
}

// categoryChoices are the categories without templates (Confirm: the file stays where it is).
func categoryChoices(p *config.Policy, selected string) []option {
	var out []option
	for id, c := range p.Categories {
		out = append(out, option{ID: id, Label: c.Label, Selected: id == selected})
	}
	byPrecedence(p, out)
	return out
}

func byPrecedence(p *config.Policy, o []option) {
	sort.Slice(o, func(i, j int) bool {
		a, b := p.Categories[o[i].ID].Precedence, p.Categories[o[j].ID].Precedence
		return a < b || a == b && o[i].ID < o[j].ID
	})
}

// --- documents ---

// preview serves one page image; only the first request of a document waits for the worker.
func (s *Server) preview(w http.ResponseWriter, r *http.Request, _ string) {
	name, ok := strings.CutSuffix(r.PathValue("page"), ".png")
	n, err := strconv.Atoi(name)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
	defer cancel()
	b, err := s.b.Preview(ctx, r.PathValue("file_id"), n)
	if err != nil {
		s.noDocument(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(b)
}

// download serves the original, never shown inside the UI's origin.
func (s *Server) download(w http.ResponseWriter, r *http.Request, _ string) {
	f, name, err := s.b.OpenDocument(r.PathValue("file_id"))
	if err != nil {
		s.noDocument(w, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, "", time.Time{}, f)
}

func (s *Server) noDocument(w http.ResponseWriter, err error) {
	var ce *control.Error
	switch {
	case errors.Is(err, pipeline.ErrNoDocument):
		http.Error(w, "this document is not available", http.StatusNotFound)
	case errors.Is(err, context.Canceled): // the browser gave up
	case errors.Is(err, context.DeadlineExceeded):
		http.Error(w, "TidySafe is busy; try again in a moment", http.StatusGatewayTimeout)
	case errors.Is(err, pipeline.ErrNoIndex), errors.As(err, &ce) && ce.Code == control.CodeBusy:
		http.Error(w, "TidySafe is busy; try again in a moment", http.StatusServiceUnavailable)
	default:
		s.log.Error("document not served", "error", err.Error())
		http.Error(w, "the document cannot be shown; see the log on the Mac", http.StatusInternalServerError)
	}
}
