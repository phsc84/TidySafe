package api

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

// The pages of the window (SPEC-gui §18.6) as data.

func (s *Server) v1Pages(handle func(string, v1Handler)) {
	handle("GET /v1/hello", func(w http.ResponseWriter, r *http.Request) error {
		return answer(s, w, wire.Hello{Version: s.version, PC: pcOf(r)})
	})
	handle("GET /v1/summary", s.v1Summary)
	handle("GET /v1/anchor", s.v1Anchor)
	handle("GET /v1/dashboard", s.v1Dashboard)
	handle("GET /v1/waiting/{id}", s.v1Waiting)
	handle("GET /v1/waiting/{id}/places", s.v1Places)
	handle("GET /v1/waiting/{id}/rule", s.v1RuleDraft)
	handle("GET /v1/documents", s.v1Documents)
	handle("GET /v1/documents.csv", s.v1CSV)
	handle("GET /v1/documents/{file_id}", s.v1Document)
	handle("GET /v1/documents/{file_id}/pages/{n}", s.v1Image)
	handle("GET /v1/documents/{file_id}/original", s.v1Original)
	handle("GET /v1/bin", s.v1Bin)
	handle("GET /v1/rules", s.v1Rules)
	handle("GET /v1/rules/{id}", s.v1Rule)
	handle("GET /v1/settings", s.v1Settings)
	handle("GET /v1/log", s.v1Log)
	handle("GET /v1/log/technical", s.v1Technical)
}

// blank: the app shows the dash for an empty value itself (§18.3.5).
func blank(s string) string {
	if s == "—" {
		return ""
	}
	return s
}

func wireFacts(facts []fact) []wire.Fact {
	out := []wire.Fact{}
	for _, f := range facts {
		out = append(out, wire.Fact{Name: f.Name, Text: blank(f.Text)})
	}
	return out
}

func wireOptions(o []option) []wire.Option {
	out := []wire.Option{}
	for _, o := range o {
		out = append(out, wire.Option{ID: o.ID, Label: o.Label})
	}
	return out
}

func wireImages(b previewBody) wire.Images {
	return wire.Images{Pages: b.Pages, More: b.MorePages}
}

func fileTarget(id string) *wire.Target { return &wire.Target{Page: wire.PageDocument, ID: id} }

// ruleTarget is nil for an ID of another form: the user can edit rules.yaml.
func ruleTarget(id string) *wire.Target {
	if !wire.RuleID(id) {
		return nil
	}
	return &wire.Target{Page: wire.PageRule, ID: id}
}

// target is the place in the window for a link of attentionTexts and the like; nil for "".
func target(link string) *wire.Target {
	u, err := url.Parse(link)
	if err != nil || link == "" {
		return nil
	}
	t := wire.Target{}
	head, id, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	switch {
	case head == "":
		t.Page = wire.PageDashboard
	case head == "waiting":
		t.Page, t.ID = wire.PageWaiting, id
	case head == "documents" && id != "":
		t.Page, t.ID = wire.PageDocument, id
	case head == "rules" && id != "":
		t.Page, t.ID = wire.PageRule, id
	case head == "log" && u.Query().Get("view") == "technical":
		t.Page = wire.PageTechnical
	default:
		t.Page = head
	}
	for k, v := range u.Query() {
		if k != "view" {
			if t.With == nil {
				t.With = map[string]string{}
			}
			t.With[k] = v[0]
		}
	}
	if !t.Valid() {
		return nil
	}
	return &t
}

func (r docRow) wire() wire.DocumentRow {
	out := wire.DocumentRow{FileID: r.FileID, Name: r.Name, Time: r.Time, Result: r.Result, Sender: r.Sender, Category: r.Category, Date: r.Date,
		Decided: blank(r.Decided), Waiting: r.Waiting, Place: r.place, To: *fileTarget(r.FileID)}
	if r.reviewID != "" {
		out.To = wire.Target{Page: wire.PageWaiting, ID: r.reviewID}
	}
	return out
}

func (s *Server) v1Summary(w http.ResponseWriter, r *http.Request) error {
	out, err := s.loadSummary(r.URL.Query())
	if errors.Is(err, errRange) {
		return badRequest("After must be a number within the journal.")
	}
	if err != nil {
		return readError(err, "")
	}
	return sendJSON(w, http.StatusOK, out)
}

func (s *Server) v1Anchor(w http.ResponseWriter, r *http.Request) error {
	var seq int64
	if q := r.URL.Query().Get("seq"); q != "" {
		var err error
		if seq, err = strconv.ParseInt(q, 10, 64); err != nil || seq < 1 {
			return badRequest("Seq must be a positive number.")
		}
	}
	n, hash, ts, err := s.b.AnchorAt(seq)
	switch {
	case errors.Is(err, pipeline.ErrNoRecord):
		return refuse(http.StatusNotFound, wire.CodeNotFound, "The journal has no such record.")
	case err != nil:
		return readError(err, "")
	}
	return sendJSON(w, http.StatusOK, wire.Anchor{API: wire.API, Seq: n, Hash: hash, TS: ts})
}

func (s *Server) v1Dashboard(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	q.Set("wait", q.Get("waiting_page"))
	b, err := s.loadDashboard(q)
	if err != nil {
		return readError(err, "")
	}
	out := wire.Dashboard{Attention: []wire.Attention{}, Waiting: []wire.WaitingRow{}, New: []wire.DocumentRow{},
		WaitingAt: wire.Pages{Page: b.Waiting.Page, Pages: b.Waiting.Pages, Total: b.Waiting.Total}, Bulk: b.Waiting.Bulk,
		Since: b.New.Since, NewAt: wire.Pages{Page: b.New.Page, Pages: b.New.Pages, Total: b.New.total},
		From: b.New.From, To: b.New.To, Hash: b.New.Hash, FoundInArchive: b.New.added, Changes: b.New.Changes}
	for _, a := range b.Attention {
		out.Attention = append(out.Attention, wire.Attention{Severity: a.Severity, Text: a.Text, Since: a.Since, To: target(a.Link)})
	}
	for _, r := range b.Waiting.Rows {
		out.Waiting = append(out.Waiting, wire.WaitingRow{ID: r.ID, Name: r.Name, Reason: r.Reason, Why: r.Why, Age: r.Age, Place: r.place, Open: r.open,
			Version: r.Version, Selectable: r.Selectable})
	}
	for _, r := range b.New.Rows {
		out.New = append(out.New, r.wire())
	}
	return answer(s, w, out)
}

const (
	noItemText = "This document no longer exists."
	noRuleText = "This rule no longer exists."
)

func (s *Server) v1Waiting(w http.ResponseWriter, r *http.Request) error {
	q := url.Values{"reveal": r.URL.Query()["reveal"]}
	b, it, err := s.loadItemBody(r.PathValue("id"), q)
	if err != nil {
		return readError(err, noItemText)
	}
	p := s.b.View().Policy
	out := wire.Waiting{ID: b.ID, FileID: b.FileID, Name: b.Title, Status: b.Status, Reason: b.Reason, ReasonText: b.ReasonText, Check: b.Check, Note: b.Note,
		Version: b.Version, Prev: b.Prev, Next: b.Next, Position: b.Pos, Total: b.Total, CanFile: b.CanFile, CanTry: b.CanTry, CanReopen: b.CanReopen, CanDelete: b.CanDelete,
		Images: wireImages(b.Preview), Values: wireValues(p, it.values()), Account: b.Account, Ext: b.Ext, Payments: wireOptions(b.Payments), Senders: b.Senders, Known: b.Known,
		Folders: b.Folders, Printed: b.Printed, Facts: append(b.Similar, wireFacts(b.Facts)...), Masked: b.Masked, CanRule: b.CanRule, SeveralKinds: b.SeveralKinds, Like: b.Like,
		Source: wire.Fact{Name: "Proposal", Text: b.Source}}
	if b.Categories != nil {
		out.Categories = wireOptions(b.Categories)
	}
	switch {
	case b.RefID != "":
		out.Source.Link, out.Source.To = b.RefName, fileTarget(b.RefID)
	case b.RuleID != "":
		out.Source.To = ruleTarget(b.RuleID)
	}
	if b.CanFile || b.CanTry {
		if out.Preview, err = s.previewValues(it, it.values(), masker(p, q)); err != nil {
			return readError(err, noItemText)
		}
	}
	return answer(s, w, out)
}

func (s *Server) v1Documents(w http.ResponseWriter, r *http.Request) error {
	q := listQuery(r)
	b, l, err := s.loadDocuments(q)
	if err != nil {
		return readError(err, "")
	}
	out := wire.Documents{Filter: filterOf(q, l), Problem: b.Error, Filtered: b.Filtered, Results: wireOptions(b.Results), Methods: wireOptions(b.Methods),
		Categories: append([]wire.Option{{Label: "Any category"}}, wireOptions(b.Categories)...), Rows: []wire.DocumentRow{},
		At: wire.Pages{Page: b.Page, Pages: b.Pages, Total: b.Total}}
	for _, row := range b.Rows {
		out.Rows = append(out.Rows, row.wire())
	}
	return answer(s, w, out)
}

// listQuery translates the direction of a list: desc=1 or desc=0, with sort.
func listQuery(r *http.Request) url.Values {
	q := r.URL.Query()
	q.Del("dir")
	if q.Get("sort") != "" {
		q.Set("dir", map[bool]string{true: "desc", false: "asc"}[q.Get("desc") == "1"])
	}
	return q
}

// filterOf is what a list was asked for, with the order in force; l is nil for a list without one.
func filterOf(q url.Values, l *listState) wire.ListFilter {
	get := func(k string) string { return strings.TrimSpace(q.Get(k)) }
	f := wire.ListFilter{From: get("from"), To: get("to"), Result: get("result"), Method: get("method"), Category: get("category"), Event: get("event"),
		File: get("file"), Q: get("q")}
	if l != nil {
		f.Sort, f.Desc = l.key, l.keyDir == "desc"
	}
	return f
}

func (s *Server) v1CSV(w http.ResponseWriter, r *http.Request) error {
	data, problem, err := s.loadCSV(listQuery(r))
	if err != nil {
		return readError(err, "")
	}
	if problem != "" {
		return refuse(http.StatusUnprocessableEntity, wire.CodeFields, problem)
	}
	sendCSV(w, data)
	return nil
}

func (s *Server) v1Document(w http.ResponseWriter, r *http.Request) error {
	b, err := s.loadFileBody(r.PathValue("file_id"), r.URL.Query())
	if err != nil {
		return readError(err, noItemText)
	}
	p := s.b.View().Policy
	out := wire.Document{FileID: b.ID, Name: b.Title, Status: b.Status, Waiting: b.ReviewID, Available: b.Available, Images: wireImages(b.Preview),
		Facts: wireFacts(b.Facts), Recognized: wire.Fact{Name: "Recognized", Text: b.How}, Masked: b.Masked, Version: b.Version,
		Archived: b.CanCorrect, CanCorrect: b.CanCorrect && !b.DryRun, Trash: b.Trash}
	if o := b.Outcome; o != nil {
		out.Label, out.Place, out.Open = o.Label, &o.place, o.open
		if o.ReviewID != "" {
			out.Waiting = o.ReviewID
		}
	}
	switch {
	case b.RuleID != "":
		out.Recognized.Link, out.Recognized.To = b.RuleID, ruleTarget(b.RuleID)
	case b.RefID != "":
		out.Recognized.Link, out.Recognized.To = b.Ref, fileTarget(b.RefID)
	}
	if c := b.Confirm; c != nil {
		v := pipeline.ResolveValues{Category: c.Category, Issuer: c.Issuer, Date: c.Date, LearnScheme: c.LearnScheme}
		out.Confirm = &wire.Confirm{Categories: wireOptions(categoryChoices(p)), Values: wireValues(p, v)}
	}
	for _, d := range b.Decided {
		row := wire.Decided{What: d.What, Value: blank(d.Value), By: blank(d.By), Why: d.Why, Like: d.Ref}
		switch {
		case d.RuleID != "":
			row.To = ruleTarget(d.RuleID)
		case d.RefID != "":
			row.To = fileTarget(d.RefID)
		}
		out.Decided = append(out.Decided, row)
	}
	for _, st := range b.Steps {
		step := wire.Step{Time: st.When, Who: st.Who, Title: st.Title, Lines: st.Lines}
		if st.Repeats > 0 {
			step.Repeat = "Checked " + repeatText(st.Repeats) + " with the same result, last on " + st.Last + "."
		}
		out.Steps = append(out.Steps, step)
	}
	for _, e := range b.Events {
		out.Events = append(out.Events, e.technical())
	}
	return answer(s, w, out)
}

// technical is an event with its number and name.
func (e eventRow) technical() wire.LogEntry {
	return wire.LogEntry{Seq: e.Seq, Time: e.When, Text: e.Text, By: e.Actor, Event: e.Event, Name: e.Name, FileID: e.FileID, Data: e.Data}
}

func (s *Server) v1Image(w http.ResponseWriter, r *http.Request) error {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		return badRequest("The page must be a number.")
	}
	ctx, cancel := commandContext(r)
	defer cancel()
	b, err := s.b.Preview(ctx, r.PathValue("file_id"), n)
	if err != nil {
		return documentError(err)
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(b)
	return nil
}

// v1Original sends the file itself; its name is in the header.
func (s *Server) v1Original(w http.ResponseWriter, r *http.Request) error {
	f, name, err := s.b.OpenDocument(r.PathValue("file_id"))
	if err != nil {
		return documentError(err)
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	var changed time.Time // the PC gives it to the saved file (C235)
	if fi, err := f.Stat(); err == nil {
		changed = fi.ModTime()
	}
	http.ServeContent(w, r, "", changed, f)
	return nil
}

func documentError(err error) error {
	switch {
	case errors.Is(err, pipeline.ErrNoDocument):
		return refuse(http.StatusNotFound, wire.CodeNotFound, "This document is not available. It was moved or changed.")
	case errors.Is(err, pipeline.ErrNoIndex):
		return readError(err, "")
	}
	return err
}

func (s *Server) v1RuleDraft(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := commandContext(r)
	defer cancel()
	it, err := s.loadItem(r.PathValue("id"))
	if err != nil {
		return readError(err, noItemText)
	}
	dr, err := s.b.DraftRule(ctx, it.ID, pipeline.RuleInput{Proposed: true})
	if err != nil {
		return err
	}
	return answer(s, w, s.wireDraft(it, dr, r.URL.Query()))
}

// wireDraft shows a draft; q may ask to see the IBANs.
func (s *Server) wireDraft(it reviewItem, dr pipeline.RuleDraft, q url.Values) wire.RuleDraft {
	b := s.loadRuleDraft(it, dr, q)
	out := wire.RuleDraft{ID: it.ID, Name: b.Name, Categories: wireOptions(b.Categories), Conditions: []wire.Condition{}, MaxPhrases: rulePhrases,
		Suggested: b.Suggested, Masked: b.Masked, Fields: wireFields(b.Errors),
		Values: wire.RuleValues{Category: dr.Category, Sender: dr.Issuer, Order: dr.Priority, Use: []string{}, Phrases: append([]string{}, dr.Phrases...)}}
	for _, c := range b.Conditions {
		out.Conditions = append(out.Conditions, wire.Condition{Key: c.Key, Text: c.Text})
		if c.Used {
			out.Values.Use = append(out.Values.Use, c.Key)
		}
	}
	if b.Checked {
		out.Check = &wire.RuleCheck{RuleID: b.RuleID, OK: b.OK, Problem: b.Origin, DateOpen: b.DateOpen, Matches: b.Matches, Changed: b.Changed}
		for _, c := range b.Changes {
			out.Check.Changes = append(out.Check.Changes, wire.RuleChange{FileID: c.ID, Name: c.Name, Category: blank(c.Category), Sender: blank(c.Issuer)})
		}
	}
	return out
}

func (s *Server) v1Rules(w http.ResponseWriter, r *http.Request) error {
	b, err := s.loadRules(listQuery(r))
	if err != nil {
		return readError(err, "")
	}
	out := wire.Rules{Sorted: b.Order, Path: b.Path, Refused: b.Refused, Rows: []wire.RuleRow{}}
	for _, r := range b.Rows {
		out.Rows = append(out.Rows, wire.RuleRow{ID: r.ID, Active: r.Enabled, Order: r.Priority, Category: r.Category, Sender: r.Issuer, Conditions: r.Conditions,
			Used: r.Hits, LastUsed: r.LastHit, Origin: blank(r.Origin), To: target(r.OriginLink)})
	}
	return answer(s, w, out)
}

func (s *Server) v1Rule(w http.ResponseWriter, r *http.Request) error {
	b, err := s.loadRule(r.PathValue("id"), r.URL.Query())
	if err != nil {
		return readError(err, noRuleText)
	}
	out := wire.Rule{ID: b.ID, Facts: append(wireFacts(b.Facts), wire.Fact{Name: "Origin", Text: blank(b.Origin), To: target(b.OriginLink)}),
		Recent: []wire.DocumentRow{}, Masked: b.Masked}
	for _, d := range b.Recent {
		out.Recent = append(out.Recent, wire.DocumentRow{FileID: d.ID, Name: d.Name, Time: d.When, To: *fileTarget(d.ID)})
	}
	return answer(s, w, out)
}

func (s *Server) v1Settings(w http.ResponseWriter, r *http.Request) error {
	b, err := s.loadConfig(listQuery(r))
	if err != nil {
		return readError(err, "")
	}
	out := wire.Settings{Sorted: b.Order, Refused: b.Refused, Path: b.PolicyPath, Masked: b.Masked, Modes: []wire.Mode{}, Categories: []wire.Category{}, Sections: []wire.Section{}}
	for _, m := range b.Modes {
		out.Modes = append(out.Modes, wire.Mode{ID: m.Name, What: m.What, Access: m.Access, Current: m.Current})
	}
	for _, c := range b.Categories {
		row := wire.Category{Order: c.Precedence, ID: c.ID, Label: c.Label, Folder: c.Dir, File: c.Name}
		if t := blank(c.Signals); t != "" {
			row.Signals = strings.Split(t, "\n")
		}
		out.Categories = append(out.Categories, row)
	}
	for _, c := range b.Sections {
		out.Sections = append(out.Sections, wire.Section{ID: c.ID, Title: c.Title, Rows: wireFacts(c.Rows)})
	}
	return answer(s, w, out)
}

func (s *Server) v1Log(w http.ResponseWriter, r *http.Request) error {
	q := listQuery(r)
	b, l, err := s.loadLog(q)
	if err != nil {
		return readError(err, "")
	}
	out := wire.Log{Filter: filterOf(q, l), Problem: b.Error, Filtered: b.Filtered, Categories: wireOptions(b.Categories), Rows: []wire.LogEntry{}, New: b.New,
		At: wire.Pages{Page: b.Page, Pages: b.Pages, Total: b.Total}, Health: []wire.Fact{}}
	for _, h := range b.Health {
		f := wire.Fact{Name: h.Name, Text: h.Label, Tone: map[string]wire.Tone{"ok": wire.ToneOK, "bad": wire.ToneCritical}[h.State]}
		if h.Text != "" {
			f.Text += " · " + h.Text
		}
		out.Health = append(out.Health, f)
	}
	if b.LastRun != nil {
		out.LastCheck = b.LastRun.When + " · " + b.LastRun.Took + " · " + b.LastRun.Counts
	}
	for _, e := range b.Rows {
		out.Rows = append(out.Rows, wire.LogEntry{Seq: e.Seq, Time: e.Short, Category: e.Category, Text: e.Text, By: e.By})
	}
	return answer(s, w, out)
}

func (s *Server) v1Technical(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	b, err := s.loadTechnical(q)
	if err != nil {
		return readError(err, "")
	}
	out := wire.Technical{Filter: filterOf(q, nil), Problem: b.Error, Filtered: b.Filtered, Events: wireOptions(b.Events), Rows: []wire.LogEntry{},
		At: wire.Pages{Page: b.Page, Pages: b.Pages, Total: b.Total}}
	for _, e := range b.Rows {
		row := e.technical()
		row.Data = "" // only for one document
		out.Rows = append(out.Rows, row)
	}
	return answer(s, w, out)
}
