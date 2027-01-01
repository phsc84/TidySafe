package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

// The actions of the window (SPEC-gui §18.3.3). Every one names the version the user saw, and filing
// also the place (§18.6.3).

func (s *Server) v1Actions(handle func(string, v1Handler)) {
	action := func(pattern string, h v1Handler) { // moves files or changes the rules: not while stopped (§18.4)
		handle(pattern, func(w http.ResponseWriter, r *http.Request) error {
			if locked(s.b.View()) {
				return refuse(http.StatusLocked, wire.CodeStopped, stoppedText)
			}
			return h(w, r)
		})
	}
	handle("POST /v1/seen", s.v1Seen)
	handle("POST /v1/waiting/{id}/preview", s.v1Preview)
	handle("POST /v1/waiting/{id}/rule/check", s.v1RuleCheck)
	action("POST /v1/waiting/{id}/file", s.v1File)
	action("POST /v1/waiting/{id}/unfile", s.v1Unfile)
	action("POST /v1/waiting/{id}/reopen", s.v1Reopen)
	action("POST /v1/waiting/{id}/delete", func(w http.ResponseWriter, r *http.Request) error { return s.v1Trash(w, r, false) })
	action("POST /v1/waiting/{id}/return", func(w http.ResponseWriter, r *http.Request) error { return s.v1Trash(w, r, true) })
	action("POST /v1/waiting/approve", s.v1Approve)
	action("POST /v1/waiting/{id}/rule", s.v1CreateRule)
	action("POST /v1/documents/{file_id}/correct", s.v1Correct)
	action("POST /v1/documents/{file_id}/confirm", s.v1Confirm)
	action("POST /v1/documents/{file_id}/restore", s.v1Restore)
	action("POST /v1/bin/empty", s.v1EmptyBin)
	action("POST /v1/uploads/look", s.v1Look)
}

// wireValues are the values as the form of the window shows them.
func wireValues(p *config.Policy, v pipeline.ResolveValues) wire.Values {
	return wire.Values{Category: v.Category, Sender: v.Issuer, Date: dayField(v.Date), MonthOnly: monthOnly(v.Date), Payment: v.Payment,
		Folder: shownDir(p, v.Dir), File: v.Name, Suffix: v.Suffix, Learn: v.LearnScheme}
}

// entered are the values the user entered, for the pipeline.
func entered(p *config.Policy, v wire.Values) pipeline.ResolveValues {
	t := strings.TrimSpace
	only := ""
	if v.MonthOnly {
		only = "1"
	}
	out := pipeline.ResolveValues{Category: t(v.Category), Issuer: t(v.Sender), Date: formDate(p, t(v.Category), typedDate(v.Date), only),
		Dir: formDir(p, t(v.Folder)), Name: t(v.File), Payment: t(v.Payment), Suffix: t(v.Suffix), LearnScheme: v.Learn}
	if !p.HasPayment(out.Category) {
		out.Payment = "" // the field belongs to invoices
	}
	return out
}

var (
	dayRE   = regexp.MustCompile(`^([0-9]{1,2})\. ?([0-9]{1,2})\. ?([0-9]{4})$`)
	monthRE = regexp.MustCompile(`^([0-9]{1,2})[./]([0-9]{4})$`)
)

// typedDate reads 3.12.2026 and 12.2026 (or 12/2026), too; another text stays as it is.
func typedDate(s string) string {
	s = strings.TrimSpace(s)
	pad := func(d string) string {
		if len(d) == 1 {
			return "0" + d
		}
		return d
	}
	if m := dayRE.FindStringSubmatch(s); m != nil {
		return m[3] + "-" + pad(m[2]) + "-" + pad(m[1])
	}
	if m := monthRE.FindStringSubmatch(s); m != nil {
		return m[2] + "-" + pad(m[1])
	}
	return s
}

// previewValues says what filing with v would do now (§18.6.3). It uses the code that files
// (pipeline.CheckValues, TargetNames) and changes nothing.
func (s *Server) previewValues(it reviewItem, v pipeline.ResolveValues, show func(string) string) (wire.Preview, error) {
	p, text := s.b.View().Policy, s.b.Text(it.FileID)
	_, known := p.Categories[v.Category]
	_, ownFolder := pipeline.ComputedParams(p, v, dates.Date{Y: 2000, M: 1, D: 1}, it.Proposal, it.Own, "", it.ext())
	raw := v
	v, date, errs := pipeline.CheckValues(p, v, ownFolder, text, s.clk.Now())
	out := wire.Preview{Paid: p.HasPayment(v.Category), OnlyUserKnows: known && !ownFolder, Date: raw.Date}

	plain := v
	plain.Suffix = "" // the cue text of the file name field
	if dir, name, ok := it.computed(p, plain, text); ok {
		out.Folder, out.File = show(shownDir(p, dir)), show(strings.TrimSuffix(name, "."+it.ext()))
	}
	out.NoDay = it.noDay(p, plain, text)
	res := it.result(p, v, text)
	out.Open = res.Open
	toDir, toFile := res.Dir, res.File
	if err := s.b.Read(func(db *sql.DB) error {
		if out.Paid {
			usual, err := pipeline.UsualPayments(db, p)
			if err != nil {
				return err
			}
			out.Payment = usual[pipeline.FoldIssuer(v.Issuer)]
		}
		if len(errs) > 0 || !res.complete() {
			return nil
		}
		dir, names, terrs := pipeline.TargetNames(p, v, date, it.Proposal, it.Own, text, it.ext())
		if len(terrs) > 0 {
			errs = terrs
			return nil
		}
		toDir = dir
		var err error
		toFile, out.Taken, err = firstFree(db, it.FileID, dir, names)
		return err
	}); err != nil {
		return out, err
	}
	out.Place = place(p, show, toDir, toFile, false)
	for field, value := range map[string]string{"category": raw.Category, "issuer": raw.Issuer, "date": raw.Date, "payment": raw.Payment, "dir": raw.Dir} {
		if value == "" {
			delete(errs, field) // Open names it already
		}
	}
	out.Fields = wireFields(errs)
	return out, nil
}

func (s *Server) v1Preview(w http.ResponseWriter, r *http.Request) error {
	var req wire.PreviewRequest
	if err := readBody(w, r, &req); err != nil {
		return err
	}
	it, err := s.loadItem(r.PathValue("id"))
	if err != nil {
		return readError(err, noItemText)
	}
	p := s.b.View().Policy
	v := entered(p, req.Values)
	out, err := s.previewValues(it, v, masker(p, url.Values{}))
	if err != nil {
		return readError(err, noItemText)
	}
	out.Date = typedDate(req.Values.Date)
	return answer(s, w, out)
}

func (s *Server) v1Seen(w http.ResponseWriter, r *http.Request) error {
	var req wire.Seen
	if err := readBody(w, r, &req); err != nil {
		return err
	}
	mark, out := s.b.MarkSeen, wire.Done{Message: "Marked as seen.", Next: &wire.Target{Page: wire.PageDashboard}}
	if req.Log {
		mark, out = s.b.MarkLogSeen, wire.Done{}
	}
	if err := mark(r.Context(), req.ToSeq, actorOf(r)); err != nil {
		return refuse(http.StatusConflict, wire.CodeConflict, "That did not work. Please try again.")
	}
	return answer(s, w, out)
}

// v1Look asks the ingest agent to look into the upload folder now (C236).
func (s *Server) v1Look(w http.ResponseWriter, r *http.Request) error {
	if err := readBody(w, r, &struct{}{}); err != nil {
		return err
	}
	if !s.b.LookForUploads() {
		return refuse(http.StatusConflict, wire.CodeConflict, "Uploads from iCloud are switched off on the Mac.")
	}
	return answer(s, w, wire.Done{Message: "The Mac is looking into the upload folder."})
}

// afterItem is where the window goes when an item is done: the next one, after the last one the Dashboard.
func (s *Server) afterItem(id string) *wire.Target {
	if _, next, _, _, err := s.neighbors(id); err == nil && next != "" {
		return &wire.Target{Page: wire.PageWaiting, ID: next}
	}
	return &wire.Target{Page: wire.PageDashboard}
}

const (
	noPlaceText  = "The request does not say where the document goes."
	noDateInName = " The learned name has no date, so the next documents of this sender differ only by _2, _3 and so on."
	nameNotKept  = " The name shows a period that belongs to this document only, so the next documents of this sender get the usual name."
	numberInName = " It has a number of this document, so the next documents of this sender get this name only if they show the number, too."
)

// learnedNameNote tells what is special about the name scheme the user's values teach (§11.1).
// text is that of the document.
func learnedNameNote(p *config.Policy, v pipeline.ResolveValues, text string) string {
	date, err := dates.Parse(v.Date)
	if err != nil || !v.LearnScheme || v.Name == "" {
		return ""
	}
	scheme := naming.FreeDate(naming.NamePattern(v.Name, naming.SchemeParams{Date: date, Issuer: v.Issuer,
		Label: p.Categories[v.Category].Label, Payment: v.Payment}))
	switch {
	case scheme == "":
		return nameNotKept // C205
	case !strings.Contains(scheme, "{date}") && !strings.Contains(scheme, "{year}"):
		return noDateInName
	case naming.ForeignNumber(scheme, text, ""):
		return numberInName // C219
	}
	return ""
}

// shownAs reports whether a path in the archive is the one the window showed (§18.8).
func shownAs(p *config.Policy, expect string) func(rel string) bool {
	return func(rel string) bool {
		full := fullPath(p, rel)
		return expect == full || expect == maskIBANs(full)
	}
}

func (s *Server) v1File(w http.ResponseWriter, r *http.Request) error {
	var req wire.FileRequest
	if err := readBody(w, r, &req); err != nil {
		return err
	}
	if req.Expect == "" {
		return badRequest(noPlaceText)
	}
	it, err := s.loadItem(r.PathValue("id"))
	if err != nil {
		return readError(err, noItemText)
	}
	p := s.b.View().Policy
	v := entered(p, req.Values)
	action := pipeline.ActionFile
	same := it.values()
	same.LearnScheme = v.LearnScheme
	if it.complete() && v == same {
		action = pipeline.ActionApprove // the proposal as it is: an approval, nothing was entered
	}
	next := s.afterItem(it.ID)
	ctx, cancel := commandContext(r)
	defer cancel()
	res, err := s.b.FileItem(ctx, it.ID, action, &v, req.Version, actorOf(r), shownAs(p, req.Expect))
	if err != nil {
		return err
	}
	text := masker(p, url.Values{})(it.Name + " was filed as " + shownDir(p, res.Target) + ".")
	return answer(s, w, wire.Done{Message: text + learnedNameNote(p, v, s.b.Text(it.FileID)), Tone: wire.ToneOK, Next: next, Filed: 1})
}

func (s *Server) v1Unfile(w http.ResponseWriter, r *http.Request) error {
	return s.v1Resolve(w, r, pipeline.ActionUnfile)
}

func (s *Server) v1Reopen(w http.ResponseWriter, r *http.Request) error {
	return s.v1Resolve(w, r, pipeline.ActionReopen)
}

func (s *Server) v1Resolve(w http.ResponseWriter, r *http.Request, action string) error {
	var req wire.VersionRequest
	if err := readBody(w, r, &req); err != nil {
		return err
	}
	it, err := s.loadItem(r.PathValue("id"))
	if err != nil {
		return readError(err, noItemText)
	}
	done := wire.Done{Message: "The document is open again.", Next: &wire.Target{Page: wire.PageWaiting, ID: it.ID}}
	if action == pipeline.ActionUnfile {
		done = wire.Done{Message: masker(s.b.View().Policy, url.Values{})(it.Name) + " was left unfiled.", Next: s.afterItem(it.ID)}
	}
	ctx, cancel := commandContext(r)
	defer cancel()
	if _, err := s.b.ResolveItem(ctx, it.ID, action, nil, req.Version, actorOf(r)); err != nil {
		return err
	}
	return answer(s, w, done)
}

// v1Trash deletes a waiting document, or takes it out after the PC has saved it in Downloads (C143).
func (s *Server) v1Trash(w http.ResponseWriter, r *http.Request, back bool) error {
	var req wire.VersionRequest
	if err := readBody(w, r, &req); err != nil {
		return err
	}
	it, err := s.loadItem(r.PathValue("id"))
	if err != nil {
		return readError(err, noItemText)
	}
	next := s.afterItem(it.ID)
	ctx, cancel := commandContext(r)
	defer cancel()
	if err := s.b.TrashItem(ctx, it.ID, back, req.Version, actorOf(r)); err != nil {
		return err
	}
	p := s.b.View().Policy
	name := masker(p, url.Values{})(it.Name)
	text := name + " was deleted. You can restore it from the Bin until " + trashEnd(s.clk.Now(), p.Location) + "."
	if back {
		text = name + " was moved back to Downloads."
	}
	return answer(s, w, wire.Done{Message: text, Tone: wire.ToneOK, Next: next})
}

func (s *Server) v1Restore(w http.ResponseWriter, r *http.Request) error {
	var req wire.VersionRequest
	if err := readBody(w, r, &req); err != nil {
		return err
	}
	f, err := s.loadFile(r.PathValue("file_id"))
	if err != nil {
		return readError(err, noItemText)
	}
	ctx, cancel := commandContext(r)
	defer cancel()
	res, err := s.b.RestoreFile(ctx, f.id, req.Version, actorOf(r))
	if err != nil {
		return err
	}
	name := masker(s.b.View().Policy, url.Values{})(f.name)
	return answer(s, w, wire.Done{Message: name + " waits for you again.", Tone: wire.ToneOK, Next: target("/waiting/" + res.ReviewID)})
}

// trashEnd is the day a document put into the trash at t is removed for good.
func trashEnd(t time.Time, loc *time.Location) string {
	return t.Add(pipeline.TrashDays * 24 * time.Hour).In(loc).Format("2006-01-02")
}

func (s *Server) v1Approve(w http.ResponseWriter, r *http.Request) error {
	var req wire.ApproveRequest
	if err := readBody(w, r, &req); err != nil {
		return err
	}
	if s.b.View().Policy.Runtime.Mode != config.ModeSupervised {
		return refuse(http.StatusConflict, wire.CodeConflict, "Several documents can be approved at once in supervised mode only. Nothing was moved.")
	}
	if len(req.Items) == 0 || len(req.Items) > pipeline.MaxBulkApprove {
		return refuse(http.StatusUnprocessableEntity, wire.CodeFields, fmt.Sprintf("Select 1 to %d documents. Nothing was moved.", pipeline.MaxBulkApprove))
	}
	p := s.b.View().Policy
	var items []pipeline.BulkItem
	for _, i := range req.Items {
		if !wire.ReviewID(i.ID) {
			return badRequest("The selection is not valid. Nothing was moved.")
		}
		if i.Expect == "" {
			return badRequest(noPlaceText)
		}
		items = append(items, pipeline.BulkItem{ID: i.ID, Version: i.Version, Wanted: shownAs(p, i.Expect)})
	}
	ctx, cancel := commandContext(r)
	defer cancel()
	res, err := s.b.BulkApproveItems(ctx, items, actorOf(r))
	if err != nil {
		return err
	}
	done := wire.Done{Message: fmt.Sprintf("%d documents were filed.", len(res.Done)), Tone: wire.ToneOK, Filed: len(res.Done), Next: &wire.Target{Page: wire.PageDashboard}}
	if len(res.Done) == 1 {
		done.Message = "1 document was filed."
	}
	if res.Failed != "" {
		_, why, _ := s.explain(res.Err)
		done.Message += " Stopped at " + res.Failed + ": " + why
		done.Tone, done.Next = wire.ToneWarning, target("/waiting/"+res.Failed)
	}
	return answer(s, w, done)
}

func ruleValues(v wire.RuleValues) pipeline.RuleInput {
	in := pipeline.RuleInput{Category: strings.TrimSpace(v.Category), Issuer: strings.TrimSpace(v.Sender), Use: v.Use, Phrases: v.Phrases, Priority: v.Order}
	if len(in.Phrases) > rulePhrases {
		in.Phrases = in.Phrases[:rulePhrases]
	}
	return in
}

func (s *Server) v1RuleCheck(w http.ResponseWriter, r *http.Request) error {
	var req wire.RuleRequest
	if err := readBody(w, r, &req); err != nil {
		return err
	}
	it, err := s.loadItem(r.PathValue("id"))
	if err != nil {
		return readError(err, noItemText)
	}
	ctx, cancel := commandContext(r)
	defer cancel()
	dr, err := s.b.DraftRule(ctx, it.ID, ruleValues(req.Rule))
	if err != nil {
		return err
	}
	return answer(s, w, s.wireDraft(it, dr, r.URL.Query()))
}

func (s *Server) v1CreateRule(w http.ResponseWriter, r *http.Request) error {
	var req wire.RuleRequest
	if err := readBody(w, r, &req); err != nil {
		return err
	}
	it, err := s.loadItem(r.PathValue("id"))
	if err != nil {
		return readError(err, noItemText)
	}
	ctx, cancel := commandContext(r)
	defer cancel()
	dr, err := s.b.CreateRule(ctx, it.ID, ruleValues(req.Rule), req.Accept, actorOf(r))
	if err != nil {
		no := s.refusalOf(err)
		if no.body.Code == wire.CodeFields {
			no.body.Message = "The rule was not created. Please correct the marked fields."
		}
		return no
	}
	return answer(s, w, wire.Done{Message: "The rule " + dr.ID + " is in force. Waiting documents are checked again within a minute.", Tone: wire.ToneOK, Next: ruleTarget(dr.ID)})
}

func (s *Server) v1Correct(w http.ResponseWriter, r *http.Request) error {
	var req wire.VersionRequest
	if err := readBody(w, r, &req); err != nil {
		return err
	}
	f, err := s.loadFile(r.PathValue("file_id"))
	if err != nil {
		return readError(err, noItemText)
	}
	ctx, cancel := commandContext(r)
	defer cancel()
	res, err := s.b.CorrectFile(ctx, f.id, req.Version, actorOf(r))
	if err != nil {
		return err
	}
	return answer(s, w, wire.Done{Message: "The document is back in review. Correct the values and file it again.", Next: target("/waiting/" + res.ReviewID)})
}

func (s *Server) v1Confirm(w http.ResponseWriter, r *http.Request) error {
	var req wire.ConfirmRequest
	if err := readBody(w, r, &req); err != nil {
		return err
	}
	f, err := s.loadFile(r.PathValue("file_id"))
	if err != nil {
		return readError(err, noItemText)
	}
	v := entered(s.b.View().Policy, req.Values)
	ctx, cancel := commandContext(r)
	defer cancel()
	res, err := s.b.ConfirmFile(ctx, f.id, req.Version, pipeline.ConfirmValues{Category: v.Category, Issuer: v.Issuer, Date: v.Date, LearnScheme: v.LearnScheme}, actorOf(r))
	if err != nil {
		return err
	}
	return answer(s, w, wire.Done{Message: confirmedText(res), Tone: wire.ToneOK, Next: fileTarget(f.id)})
}

// confirmedText says what *Confirm* learned.
func confirmedText(res pipeline.ConfirmResult) string {
	text := "Confirmed. TidySafe now knows this sender."
	if !res.Recognizable {
		text = "Confirmed, but the document contains neither the issuer as you entered it nor a single foreign IBAN. TidySafe cannot recognize the sender by it."
	}
	if res.NoDate {
		text += noDateInName
	}
	return text
}
