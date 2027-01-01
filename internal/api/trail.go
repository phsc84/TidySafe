package api

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/journal"
)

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

// add tells one event.
func (t *trail) add(e trailEvent) {
	d := e.d
	switch e.event {
	case "ingest_result", "ingest_discarded":
		t.upload(e)
	case "file_detected":
		if !t.read {
			t.step(e, "TidySafe", "Found in the inbox", "Original name: "+d.str("original_name"))
		}
	case "extraction_done":
		t.extracted(e)
	case "classification":
		t.classified(e)
	case "decision":
		t.decision(e)
	case "action_intent":
		if d.str("op") == "file" && t.check != nil {
			l, _ := d["dst"].(map[string]any)
			t.run.target = eventData(l).str("path")
			t.check.Lines = append(t.check.Lines, "As "+t.place(d, "dst"))
			t.checkKey += "|" + t.run.target
		}
	case "action_result":
		t.moved(e)
	case "review_created":
		t.asked(e)
	case "review_resolved":
		t.resolved(e)
	case "undo":
		t.step(e, byYou, "You took it back from the archive")
	case "archive_added":
		t.step(e, byYou, either(d["copy_of"] != nil, "You put a copy into the archive", "You put it into the archive"), t.place(d, "to"))
	case "archive_moved":
		t.step(e, byYou, "You moved or renamed it", "From "+t.place(d, "from"), "To "+t.place(d, "to"))
		t.run.user = eventData{"dir": "x", "name": "x"}
	case "archive_removed":
		t.step(e, byYou, "It is no longer in the archive", "It was "+t.place(d, "from"))
	case "retry":
		t.step(e, byYou, "You asked TidySafe to try again")
	}
}

// place is the Loc key of an event, in the archive with the archive's folder.
func (t *trail) place(d eventData, key string) string {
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

// upload tells what the upload agent did with the document or its original.
func (t *trail) upload(e trailEvent) {
	d := e.d
	switch e.event + " " + d.str("status") {
	case "ingest_result ok", "ingest_result recovered_ok":
		t.step(e, "Upload", "Arrived through iCloud", "Copied into the inbox as "+d.str("dst_name"))
	case "ingest_result duplicate_skipped":
		t.step(e, "Upload", "Uploaded again", "TidySafe already has this document, so it was not copied.")
	case "ingest_discarded trashed":
		t.step(e, "Upload", "The original in iCloud is in the Mac's Trash")
	case "ingest_discarded failed":
		t.step(e, "Upload", "The original in iCloud could not be moved to the Mac's Trash", "It is still at "+d.str("done_path")+" in the upload folder. TidySafe tries again.")
	case "ingest_discarded changed":
		t.step(e, "Upload", "The original in iCloud stays", "The file at "+d.str("done_path")+" is not this document any more.")
	}
}

// extracted tells the first reading of the document; a rekey has no page count.
func (t *trail) extracted(e trailEvent) {
	n := e.d.str("page_count")
	if n == "" || t.read {
		return
	}
	t.read = true
	how := either(e.d["ocr_used"] == true, "Text recognized in the image (OCR)", "Text taken from the file")
	t.step(e, "TidySafe", "Read", how+", "+either(n == "1", "1 page", n+" pages"))
}

// classified keeps a classification for the decision that follows it. That of a document taken
// from the archive has none and is told at once.
func (t *trail) classified(e trailEvent) {
	d := e.d
	if d.str("method") != "imported" {
		t.class = d
		return
	}
	who, title := "TidySafe", "Learned from this document"
	if e.actor == journal.ActorUser {
		who, title = byYou, "You said what this document is"
	}
	t.run.class, t.run.method = d, "imported"
	t.step(e, who, title, t.label(d.str("category"))+" from "+d.str("issuer")+", "+d.str("date"), prefixed("Paid with ", d.str("payment")))
}

// decision begins to tell a decision; the events after it add to it, up to endCheck.
func (t *trail) decision(e trailEvent) {
	t.endCheck()
	d := e.d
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
}

// moved tells what became of a move. Filing it is told only when TidySafe finished it itself, not
// after a recovery.
func (t *trail) moved(e trailEvent) {
	d := e.d
	op := d.str("op")
	switch d.str("status") {
	case "failed":
		t.step(e, "TidySafe", "Moving it failed")
		return
	case "ok":
		switch op {
		case "file":
			t.step(e, "TidySafe", "Filed", t.place(d, "dst"))
		case "to_duplicates":
			t.step(e, "TidySafe", "Put with the duplicates", t.place(d, "dst"))
		}
	case "recovered_ok":
	default:
		return
	}
	switch op {
	case "delete":
		t.step(e, byYou, "You deleted it")
	case "return":
		t.step(e, byYou, "You moved it back to Downloads")
	case "restore":
		t.step(e, byYou, "You restored it from the bin")
	case "purge":
		if e.actor == journal.ActorUser {
			t.step(e, byYou, "You emptied the bin", "It is removed for good.")
		} else {
			t.step(e, "TidySafe", "Removed from the bin for good")
		}
	}
}

// asked adds the review item to the decision being told. After undo there is none: the proposal
// holds the values the document was filed with.
func (t *trail) asked(e trailEvent) {
	var r struct {
		Proposal *decide.Proposal `json:"proposal"`
	}
	json.Unmarshal([]byte(e.raw), &r)
	if t.check == nil {
		if r.Proposal != nil {
			t.run.proposal = r.Proposal
		}
		return
	}
	t.check.ReviewID = e.d.str("review_id")
	t.run.proposal = r.Proposal
	if r.Proposal != nil {
		b, _ := json.Marshal(r.Proposal)
		t.checkKey += "|" + string(b)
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
	case config.KeyContract:
		return "recognized by the number of the contract"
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

func repeatText(n int) string {
	if n == 1 {
		return "once more"
	}
	return strconv.Itoa(n) + " more times"
}
