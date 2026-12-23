package api

import (
	"database/sql"
	"encoding/json"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/journal"
)

// The audit trail of a document in plain words (§18.6, C50): who decided each part of its folder
// and name, and why; then what happened, step by step. It is built from the journal events, which
// the page still offers as technical log.

// decidedRow says who decided one value.
type decidedRow struct {
	What, Value, By, Why string
	RuleID, RefID, Ref   string // links: the rule, or the document it was learned from
}

// trailStep is one step of the history. Repeated checks with the same result are one step.
type trailStep struct {
	When, Who, Title string
	Lines            []string
	Last             string // time of the last repetition
	Repeats          int
	ReviewID         string
}

// Who decides.
const (
	byYou      = "You"
	byLearned  = "Learned from your archive"
	bySettings = "Settings"
	byRead     = "Read from the document"
	byModel    = "Language model"
	byNobody   = "Open"
)

type trailEvent struct {
	ts, event, actor string
	d                eventData
	raw              string
}

// trailRun is the latest decision of TidySafe with the facts it was made from.
type trailRun struct {
	class    eventData // classification
	decision eventData
	proposal *decide.Proposal
	target   string    // path below archive_root
	user     eventData // values of the user's resolution
	method   string
}

// loadTrail reads the events of a file and tells them.
func loadTrail(db *sql.DB, p *config.Policy, show func(string) string, f fileRow, o *outcome, text string) ([]decidedRow, []trailStep, error) {
	var events []trailEvent
	if err := each(db, `SELECT ts, event, actor, data FROM events WHERE file_id = ? ORDER BY seq`, func(rows *sql.Rows) error {
		var e trailEvent
		if err := rows.Scan(&e.ts, &e.event, &e.actor, &e.raw); err != nil {
			return err
		}
		dec := json.NewDecoder(strings.NewReader(e.raw))
		dec.UseNumber()
		var d map[string]any
		if err := dec.Decode(&d); err != nil {
			return err
		}
		e.d = d
		events = append(events, e)
		return nil
	}, f.id); err != nil {
		return nil, nil, err
	}
	t := trail{p: p, show: show, f: f}
	for _, e := range events {
		t.add(e)
	}
	t.endCheck()
	if t.run.target == "" && o != nil {
		t.run.target = o.rel // in review: as far as it is known
	}
	rows, err := t.decided(db, text)
	for i := range t.steps {
		for j := range t.steps[i].Lines {
			t.steps[i].Lines[j] = show(t.steps[i].Lines[j])
		}
	}
	return rows, t.steps, err
}

type trail struct {
	p     *config.Policy
	show  func(string) string
	f     fileRow
	steps []trailStep
	run   trailRun

	check     *trailStep // the decision being told
	checkKey  string
	lastKey   string
	lastCheck int // index of the step of the last decision
	class     eventData
	read      bool
}

func (t *trail) time(ts string) string {
	if v, err := time.Parse(journal.TimeLayout, ts); err == nil {
		return v.In(t.p.Location).Format(timeFormat)
	}
	return ""
}

func (t *trail) step(e trailEvent, who, title string, lines ...string) *trailStep {
	t.endCheck()
	s := trailStep{When: t.time(e.ts), Who: who, Title: title}
	for _, l := range lines {
		if l != "" {
			s.Lines = append(s.Lines, l)
		}
	}
	t.steps = append(t.steps, s)
	t.lastKey = "" // a decision after something else is told again
	return &t.steps[len(t.steps)-1]
}

// endCheck closes a decision: the same result as the last one only counts up.
func (t *trail) endCheck() {
	c := t.check
	if c == nil {
		return
	}
	t.check = nil
	if t.checkKey == t.lastKey && t.lastCheck < len(t.steps) {
		s := &t.steps[t.lastCheck]
		s.Repeats++
		s.Last, s.ReviewID = c.When, c.ReviewID
		return
	}
	t.lastKey, t.lastCheck = t.checkKey, len(t.steps)
	t.steps = append(t.steps, *c)
}

func (t *trail) add(e trailEvent) {
	d := e.d
	place := func(key string) string {
		l, _ := d[key].(map[string]any)
		if l == nil {
			return ""
		}
		rel := eventData(l).str("path")
		if eventData(l).str("root") == "archive_root" {
			return fullPath(t.p, rel)
		}
		return rel
	}
	switch e.event {
	case "ingest_result":
		switch d.str("status") {
		case "ok", "recovered_ok":
			t.step(e, "Upload", "Arrived through iCloud", "Copied into the inbox as "+d.str("dst_name"))
		case "duplicate_skipped":
			t.step(e, "Upload", "Uploaded again", "TidySafe already has this document, so it was not copied.")
		}
	case "ingest_discarded":
		switch d.str("status") {
		case "trashed":
			t.step(e, "Upload", "The original in iCloud is in the Mac's Trash")
		case "failed":
			t.step(e, "Upload", "The original in iCloud could not be moved to the Mac's Trash", "It is still at "+d.str("done_path")+" in the upload folder. TidySafe tries again.")
		case "changed":
			t.step(e, "Upload", "The original in iCloud stays", "The file at "+d.str("done_path")+" is not this document any more.")
		}
	case "file_detected":
		if !t.read {
			t.step(e, "TidySafe", "Found in the inbox", "Original name: "+d.str("original_name"))
		}
	case "extraction_done":
		if n := d.str("page_count"); n != "" && !t.read {
			t.read = true
			how := "Text taken from the file"
			if d["ocr_used"] == true {
				how = "Text recognized in the image (OCR)"
			}
			pages := n + " pages"
			if n == "1" {
				pages = "1 page"
			}
			t.step(e, "TidySafe", "Read", how+", "+pages)
		}
	case "classification":
		if d.str("method") == "imported" {
			who, title := "TidySafe", "Learned from this document"
			if e.actor == journal.ActorUser {
				who, title = byYou, "You said what this document is"
			}
			t.run.class, t.run.method = d, "imported"
			t.step(e, who, title, t.label(d.str("category"))+" from "+d.str("issuer")+", "+d.str("date"), prefixed("Paid with ", d.str("payment")))
			return
		}
		t.class = d
	case "decision":
		t.endCheck()
		c := trailStep{When: t.time(e.ts), Who: "TidySafe"}
		t.check, t.run = &c, trailRun{class: t.class, decision: d, method: t.class.str("method")}
		t.class = nil
		dry := d.str("mode") == config.ModeDryRun
		switch d.str("decision") {
		case decide.File:
			c.Title = either(dry, "Would file it", "Decided to file it")
		case decide.Review:
			c.Title = either(dry, "Would ask you", "Asks you")
			if text := reasonTexts[d.str("reason")]; text != "" {
				c.Lines = append(c.Lines, text)
			}
		case decide.Duplicate:
			c.Title = "Recognized a document you already have"
		default:
			c.Title = "Decided: " + d.str("decision")
		}
		t.checkKey = strings.Join([]string{d.str("decision"), d.str("reason"), d.str("mode"), t.run.class.str("category"), t.run.class.str("issuer"), d.str("date"), d.str("payment")}, "|")
	case "action_intent":
		if d.str("op") == "file" && t.check != nil {
			l, _ := d["dst"].(map[string]any)
			t.run.target = eventData(l).str("path")
			t.check.Lines = append(t.check.Lines, "As "+place("dst"))
			t.checkKey += "|" + t.run.target
		}
	case "action_result":
		switch status := d.str("status"); {
		case status == "failed":
			t.step(e, "TidySafe", "Moving it failed")
		case status == "ok" && d.str("op") == "file":
			t.step(e, "TidySafe", "Filed", place("dst"))
		case status == "ok" && d.str("op") == "to_duplicates":
			t.step(e, "TidySafe", "Put with the duplicates", place("dst"))
		case status != "ok" && status != "recovered_ok":
		case d.str("op") == "delete":
			t.step(e, byYou, "You deleted it")
		case d.str("op") == "return":
			t.step(e, byYou, "You moved it back to Downloads")
		case d.str("op") == "restore":
			t.step(e, byYou, "You restored it from the bin")
		case d.str("op") == "purge" && e.actor == journal.ActorUser:
			t.step(e, byYou, "You emptied the bin", "It is removed for good.")
		case d.str("op") == "purge":
			t.step(e, "TidySafe", "Removed from the bin for good")
		}
	case "review_created":
		var r struct {
			Proposal *decide.Proposal `json:"proposal"`
		}
		json.Unmarshal([]byte(e.raw), &r)
		if t.check != nil {
			t.check.ReviewID = d.str("review_id")
			t.run.proposal = r.Proposal
			if r.Proposal != nil {
				b, _ := json.Marshal(r.Proposal)
				t.checkKey += "|" + string(b)
			}
		} else if r.Proposal != nil { // after undo: the values it was filed with
			t.run.proposal = r.Proposal
		}
	case "review_resolved":
		t.resolved(e)
	case "undo":
		t.step(e, byYou, "You took it back from the archive")
	case "archive_added":
		if d["copy_of"] != nil {
			t.step(e, byYou, "You put a copy into the archive", place("to"))
		} else {
			t.step(e, byYou, "You put it into the archive", place("to"))
		}
	case "archive_moved":
		t.step(e, byYou, "You moved or renamed it", "From "+place("from"), "To "+place("to"))
		t.run.user = eventData{"dir": "x", "name": "x"}
	case "archive_removed":
		t.step(e, byYou, "It is no longer in the archive", "It was "+place("from"))
	case "retry":
		t.step(e, byYou, "You asked TidySafe to try again")
	}
}

// resolved tells an action of the user in review, with what was changed against the proposal.
func (t *trail) resolved(e trailEvent) {
	d := e.d
	v, _ := d["values"].(map[string]any)
	values := eventData(v)
	switch d.str("action") {
	case "unfile":
		t.step(e, byYou, "You left it unfiled")
		return
	case "reopen":
		t.step(e, byYou, "You opened it again")
		return
	case "vanished":
		t.step(e, "TidySafe", "It is no longer in the review folder")
		return
	}
	pr := t.run.proposal
	if pr == nil {
		pr = &decide.Proposal{}
	}
	var lines []string
	for _, c := range []struct{ what, before, now string }{
		{"category", t.label(pr.Category), t.label(values.str("category"))}, {"sender", pr.Issuer, values.str("issuer")},
		{"date", pr.Date, values.str("date")}, {"paid with", pr.Payment, values.str("payment")}, {"suffix", pr.Suffix, values.str("suffix")},
		{"folder", "", shownDir(t.p, values.str("dir"))}, {"file name", "", values.str("name")},
	} {
		switch {
		case c.now == c.before || c.now == "":
		case c.before == "":
			lines = append(lines, "You added "+c.what+": "+c.now)
		default:
			lines = append(lines, "You changed "+c.what+": "+c.before+" → "+c.now)
		}
	}
	if len(lines) == 0 {
		lines = []string{"As TidySafe proposed."}
	}
	t.step(e, byYou, "You approved and filed it", lines...)
	t.run.user = values
}

func (t *trail) label(category string) string {
	if c, ok := t.p.Categories[category]; ok {
		return c.Label
	}
	return category
}

func either(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

func prefixed(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}

// keyWords say in plain words what pointed to the sender (§10.8).
func keyWords(kind string, features []any) string {
	switch kind {
	case "iban", "qr_iban":
		return "recognized by the sender's IBAN"
	case "issuer_text", "text":
		var out []string
		for _, f := range features {
			s, _ := f.(string)
			k, v, _ := strings.Cut(s, ":")
			switch k {
			case "web":
				out = append(out, "the web address "+v)
			case "id":
				out = append(out, "the company number "+strings.ToUpper(v))
			case "name":
				out = append(out, "the name “"+v+"”")
			}
		}
		if len(out) == 0 {
			return "recognized by the sender's name"
		}
		sort.Strings(out)
		return "recognized by " + strings.Join(out, " and ")
	}
	return ""
}

// decided lists who decided each value of the document as it stands now.
func (t *trail) decided(db *sql.DB, text string) ([]decidedRow, error) {
	r, p := t.run, t.p
	if r.class == nil && r.decision == nil && r.user == nil {
		return nil, nil
	}
	ref, err := refName(db, t.show, r.class.str("ref_file_id"))
	if err != nil {
		return nil, err
	}
	scheme, err := refName(db, t.show, r.class.str("scheme_ref"))
	if err != nil {
		return nil, err
	}
	category, issuer, date, payment := t.f.category, t.f.issuer, t.f.date, r.decision.str("payment")
	if pr := r.proposal; pr != nil {
		category, issuer, date, payment = pr.Category, pr.Issuer, pr.Date, pr.Payment
	}
	if r.method == "imported" {
		payment = r.class.str("payment")
	}
	if r.user != nil && r.user.str("category") != "" {
		category, issuer, date, payment = r.user.str("category"), r.user.str("issuer"), r.user.str("date"), r.user.str("payment")
	}
	proposed := func() *decide.Proposal { // what TidySafe had proposed, to see what the user changed
		if r.proposal != nil {
			return r.proposal
		}
		return &decide.Proposal{Category: r.class.str("category"), Issuer: r.class.str("issuer"), Date: r.decision.str("date"), Payment: r.decision.str("payment")}
	}()
	byUser := func(value, before string) bool { return r.user.str("category") != "" && value != before }

	base := func(what, value, before string) decidedRow {
		row := decidedRow{What: what, Value: orDash(t.show(value)), By: byNobody}
		switch {
		case value == "":
		case byUser(value, before):
			row.By = byYou
		case r.method == "rule":
			row.By, row.RuleID = "Rule "+r.class.str("rule_id"), r.class.str("rule_id")
		case r.method == "archive":
			features, _ := r.class["features"].([]any)
			row.By, row.Why, row.RefID, row.Ref = byLearned, keyWords(r.class.str("key_kind"), features), r.class.str("ref_file_id"), ref
		case r.method == "precedent":
			from, _ := r.class["from_model"].([]any)
			if row.By = byLearned; slices.Contains(from, any(strings.ToLower(what))) {
				row.By = byModel
			} else {
				row.Why, row.RefID, row.Ref = "from a similar document in your archive", r.class.str("ref_file_id"), ref
			}
		case r.method == "imported":
			row.By, row.Why = byYou, "from the folder and name you gave it"
		case r.method == "llm" || r.method == "llm_auto":
			row.By = byModel
		default:
			row.By = byYou
		}
		return row
	}
	rows := []decidedRow{base("Category", t.label(category), t.label(proposed.Category)), base("Sender", issuer, proposed.Issuer)}
	if r.method == "llm" || r.method == "llm_auto" {
		t.modelReasons(&rows[0], &rows[1], issuer)
	}

	paid := p.HasPayment(category)
	day := decidedRow{What: either(paid, "Paid on", "Date"), Value: orDash(date), By: byNobody}
	switch source := proposedSource(r); {
	case date == "":
		day.Why = either(paid, "the document cannot tell when it was paid", "no clear date in the document")
	case byUser(date, proposed.Date):
		day.By = byYou
	case r.method == "imported":
		day.By, day.Why = byYou, "from the name you gave it"
	case source == decide.DateFromRule:
		day.By, day.RuleID, day.Why = "Rule "+r.class.str("rule_id"), r.class.str("rule_id"), "it says where the date stands"
	case source == decide.DateFromLetterhead:
		day.By, day.Why = byRead, "it stands in the letterhead"
	case source == decide.DateFromLLM:
		day.By, day.Why = byModel, "it is printed in the document"
	case source == decide.DateFromPrint:
		day.By, day.Why = byLearned, "the date printed on the invoice; it was the payment date of the sender's latest three"
	default:
		day.By = byRead
	}
	rows = append(rows, day)
	if paid {
		pay := decidedRow{What: "Paid with", Value: orDash(t.show(payment)), By: byLearned, Why: "the sender's latest three invoices were paid this way"}
		switch {
		case payment == "":
			pay.By, pay.Why = byNobody, "the sender's latest three invoices were not all paid the same way"
		case byUser(payment, proposed.Payment):
			pay.By, pay.Why = byYou, ""
		case r.method == "imported":
			pay.By, pay.Why = byYou, "from the name you gave it"
		}
		rows = append(rows, pay)
	}

	// Folder and name.
	rel := r.target
	if t.f.root == "archive_root" {
		rel = t.f.rel
	}
	c := p.Categories[category]
	place := func(what, value, pattern, userValue, setting string) decidedRow {
		row := decidedRow{What: what, Value: orDash(t.show(value)), By: bySettings, Why: setting}
		switch {
		case userValue != "" || r.method == "imported":
			row.By, row.Why = byYou, ""
		case pattern != "" && c.SeparateBy != "":
			row.By, row.Why, row.RefID, row.Ref = byLearned, "as for the other documents of this "+c.SeparateBy+prefixed(", ", ownLabel(p, c.SeparateBy, text)), r.class.str("scheme_ref"), scheme
		case pattern != "" && r.method == "precedent":
			row.By, row.Why, row.RefID, row.Ref = byLearned, "as for similar documents in your archive", r.class.str("ref_file_id"), ref
		case pattern != "":
			row.By, row.Why, row.RefID, row.Ref = byLearned, "as for the sender's latest document", r.class.str("scheme_ref"), scheme
		case c.SeparateBy != "" && category != "":
			row.By, row.Why = byNobody, "no folder is known for this "+c.SeparateBy+" yet"
		case category == "":
			row.By, row.Why = byNobody, ""
		}
		return row
	}
	dir, name := "", ""
	if rel != "" {
		dir, name = shownDir(p, path.Dir(rel)), path.Base(rel)
	}
	if r.user != nil && r.user.str("suffix") != "" {
		defer func() {
			rows[len(rows)-1].Why = strings.TrimPrefix(rows[len(rows)-1].Why+"; suffix added by you", "; ")
		}()
	}
	rows = append(rows, place("Folder", dir, r.class.str("dir_pattern"), r.user.str("dir"), "folder of the category "+t.label(category)),
		place("File name", name, r.class.str("name_pattern"), r.user.str("name"), "name template of the category "+t.label(category)))
	return rows, nil
}

// modelReasons says what the language model's proposal of category and sender is worth.
func (t *trail) modelReasons(category, sender *decidedRow, issuer string) {
	c := t.run.class
	several := false
	if l, ok := c["sender_categories"].([]any); ok && len(l) > 0 {
		several = true
	}
	switch {
	case category.By == byModel:
		category.Why = "a suggestion; please check it"
		if several {
			category.Why = "a suggestion, because this sender sends several kinds of documents, or this one is of another kind than usual"
		}
	case category.By == byNobody:
		category.Why = "the language model found no matching category"
	}
	read := c.str("issuer_read")
	switch {
	case sender.By == byNobody && read != "":
		sender.Why = "the language model read “" + t.show(read) + "”, but that does not stand in the document"
	case sender.By != byModel:
	case several:
		sender.By, sender.Why = byLearned, "the sender is known, only the category was open"
	case read != issuer:
		sender.Why = "it read “" + t.show(read) + "”, which your archive calls “" + t.show(issuer) + "”"
	default:
		sender.Why = "it stands in the document"
	}
}

func proposedSource(r trailRun) string {
	if r.proposal != nil && r.proposal.DateSource != "" {
		return r.proposal.DateSource
	}
	return r.decision.str("date_source")
}

// ownLabel is the short name of the account the document names; "" for clients, whose numbers are
// not looked up again here.
func ownLabel(p *config.Policy, by, text string) string {
	if by != config.SeparateByAccount {
		return ""
	}
	label, n := "", 0
	for _, iban := range extract.IBANs(text) {
		if l := p.Accounts[iban]; l != "" {
			label, n = l, n+1
		}
	}
	if n != 1 {
		return ""
	}
	return label
}

func repeatText(n int) string {
	if n == 1 {
		return "once more"
	}
	return strconv.Itoa(n) + " more times"
}
