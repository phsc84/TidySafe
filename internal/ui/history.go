package ui

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"golang.org/x/text/unicode/norm"
)

// History: the journal's events with filters (§18.2, §18.5), and how events are shown.

const historyPageSize = 50

var (
	eventNameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{1,40}$`)
	filePartRE  = regexp.MustCompile(`^[0-9a-fA-F]{8,64}$`)
	fileIDRE    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// methodFilters are the choices of the method filter: how the file of an event is filed now.
var methodFilters = []struct{ id, label, methods string }{
	{"rule", "Rule", "rule"}, {"archive", "Like the last one", "archive"}, {"llm", "Language model", "llm,llm_auto"},
	{"user", "You", "user"}, {"imported", "Imported", "imported"},
}

// everything is the choice of the event filter that also shows the technical events.
const everything = "all"

// essential are the events a user cares about: what became of documents, what the user did, and
// what stopped or changed TidySafe. Files found by the first reading of the archive are left out.
const essential = `(e.event IN ('action_result', 'review_resolved', 'undo', 'archive_moved', 'archive_removed', 'archive_added', 'rule_created', 'mode_changed',
	'config_rejected', 'kill_switch', 'halted', 'resumed', 'journal_repaired', 'error'))`
const notFirstReading = `NOT (e.event = 'archive_added' AND COALESCE(json_extract(e.data, '$.trigger'), '') = '` + pipeline.TriggerIndexArchive + `')`

// eventNames are the choices of the filter in plain words; the others keep their name of §15.5.
var eventNames = map[string]string{
	"action_result": "Filed or sent to review", "review_resolved": "Decided by you", "undo": "Taken back", "archive_moved": "Moved by you",
	"archive_removed": "Deleted by you", "archive_added": "Found in the archive", "file_detected": "New in the inbox", "file_deferred": "Postponed",
	"mode_changed": "Mode changed", "config_rejected": "Settings refused", "config_loaded": "Settings loaded", "rule_created": "Rule created",
	"ingest_result": "Uploaded", "error": "Errors", "run_finished": "Checks of the inbox",
}

type historyBody struct {
	From, To, File  string
	Events, Methods []option
	Rows            []eventRow
	Error           string
	Filtered        bool
	Technical       bool // with number and event name
	Total           int
	Page, Pages     int
	Prev, Next      string
}

// eventRow is one event in the history and in the timeline of a file.
type eventRow struct {
	Seq                int64
	When, Event, Actor string
	FileID, Name, Text string
	Data               string // masked JSON (timeline)
	Short, By          string // time and actor for people
}

// eventFilter collects the conditions of a history page.
type eventFilter struct {
	where []string
	args  []any
}

func (f *eventFilter) add(cond string, args ...any) {
	f.where, f.args = append(f.where, cond), append(f.args, args...)
}

func (f *eventFilter) from() string {
	q := `FROM events e LEFT JOIN files f ON f.file_id = e.file_id`
	if len(f.where) > 0 {
		q += " WHERE " + strings.Join(f.where, " AND ")
	}
	return q
}

func (s *Server) history(w http.ResponseWriter, r *http.Request, user string) {
	v := s.b.View()
	show := masker(v.Policy, r)
	loc := v.Policy.Location
	q := r.URL.Query()
	get := func(k string) string { return strings.TrimSpace(q.Get(k)) }
	event, method := get("event"), get("method")
	b := historyBody{From: get("from"), To: get("to"), File: get("file"), Page: 1, Technical: event != ""}

	var f eventFilter
	day := func(name, value, cond string, plus int) {
		if value == "" {
			return
		}
		t, err := time.ParseInLocation(time.DateOnly, value, loc)
		if err != nil {
			b.Error = "“" + name + "” is not a date (YYYY-MM-DD)."
			return
		}
		f.add(cond, t.AddDate(0, 0, plus).UTC().Format(journal.TimeLayout))
	}
	day("From", b.From, "e.ts >= ?", 0)
	day("To", b.To, "e.ts < ?", 1) // the whole day
	if event != "" && event != everything {
		if eventNameRE.MatchString(event) {
			f.add("e.event = ?", event)
		} else {
			b.Error, event = "This event does not exist.", ""
		}
	}
	known := method == ""
	b.Methods = []option{{Label: "Any method", Selected: known}}
	for _, m := range methodFilters {
		b.Methods = append(b.Methods, option{ID: m.id, Label: m.label, Selected: m.id == method})
		if m.id == method {
			known = true
			f.add("instr(',' || ? || ',', ',' || f.method || ',') > 0", m.methods)
		}
	}
	if !known {
		b.Error = "This method does not exist."
	}
	if b.File != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(norm.NFC.String(b.File)) + "%"
		cond, args := `f.original_name LIKE ? ESCAPE '\' OR f.rel_path LIKE ? ESCAPE '\'`, []any{like, like}
		if filePartRE.MatchString(b.File) {
			id := strings.ToLower(b.File)
			cond, args = cond+" OR (e.file_id >= ? AND e.file_id < ?)", append(args, id, id+"g") // "g" follows every hex digit
		}
		f.add("("+cond+")", args...)
	}
	b.Filtered = len(f.where) > 0 || event == everything
	if event == "" {
		f.add(essential)
		if b.File == "" { // a search finds every document
			f.add(notFirstReading)
		}
	}
	if n, err := strconv.Atoi(q.Get("page")); err == nil && n > 1 {
		b.Page = n
	}

	err := s.b.Read(func(db *sql.DB) error {
		var names []string
		if err := each(db, `SELECT DISTINCT event FROM events`, func(rows *sql.Rows) error {
			var n string
			err := rows.Scan(&n)
			names = append(names, n)
			return err
		}); err != nil {
			return err
		}
		b.Events = eventOptions(names, event)
		if b.Error != "" {
			return nil
		}
		if err := db.QueryRow(`SELECT COUNT(*) `+f.from(), f.args...).Scan(&b.Total); err != nil {
			return err
		}
		b.Pages = max((b.Total+historyPageSize-1)/historyPageSize, 1)
		b.Page = min(b.Page, b.Pages)
		return each(db, eventColumns+f.from()+` ORDER BY e.seq DESC LIMIT ? OFFSET ?`, func(rows *sql.Rows) error {
			row, err := scanEvent(rows, show, loc)
			b.Rows = append(b.Rows, row)
			return err
		}, append(f.args, historyPageSize, (b.Page-1)*historyPageSize)...)
	})
	if err != nil {
		s.unavailable(w, r, user, "History", err)
		return
	}
	link := func(page int) string {
		u := url.Values{}
		for k, val := range map[string]string{"from": b.From, "to": b.To, "event": event, "method": method, "file": b.File} {
			if val != "" {
				u.Set(k, val)
			}
		}
		if page > 1 {
			u.Set("page", strconv.Itoa(page))
		}
		if len(u) == 0 {
			return "/history"
		}
		return "/history?" + u.Encode()
	}
	if b.Page > 1 {
		b.Prev = link(b.Page - 1)
	}
	if b.Page < b.Pages {
		b.Next = link(b.Page + 1)
	}
	code := http.StatusOK
	if b.Error != "" {
		code = http.StatusUnprocessableEntity
	}
	s.render(w, r, code, "history", "/history", user, page{Title: "History", Crumb: "History",
		Desc: "What became of your documents, newest first.", Script: true, Body: b})
}

// eventOptions are the recorded events, and the selected one even if there is none of it yet.
func eventOptions(names []string, selected string) []option {
	label := func(n string) string {
		if t := eventNames[n]; t != "" {
			return t
		}
		return n
	}
	sort.Slice(names, func(i, j int) bool { // plain words first
		_, a := eventNames[names[i]]
		_, b := eventNames[names[j]]
		return a && !b || a == b && label(names[i]) < label(names[j])
	})
	out := []option{{Label: "What matters", Selected: selected == ""}, {ID: everything, Label: "Everything (technical)", Selected: selected == everything}}
	listed := selected == "" || selected == everything
	for _, n := range names {
		out = append(out, option{ID: n, Label: label(n), Selected: n == selected})
		listed = listed || n == selected
	}
	if !listed {
		out = append(out, option{ID: selected, Label: label(selected), Selected: true})
	}
	return out
}

// byWhom names an actor for people; changes found in the archive were made by the user.
func byWhom(event, actor string) string {
	switch {
	case actor == "user", event == "archive_moved", event == "archive_removed", event == "archive_added":
		return byYou
	case strings.HasPrefix(event, "ingest_"):
		return "Upload"
	}
	return "TidySafe"
}

const eventColumns = `SELECT e.seq, e.ts, e.event, e.actor, COALESCE(e.actor_id, ''), COALESCE(e.file_id, ''), COALESCE(f.original_name, ''), e.data `

// historyTime is the time of an event; unlike timeFormat it has the year.
const historyTime = "2006-01-02 15:04:05"

func scanEvent(rows *sql.Rows, show func(string) string, loc *time.Location) (eventRow, error) {
	var row eventRow
	var ts, actor, actorID, name, data string
	if err := rows.Scan(&row.Seq, &ts, &row.Event, &actor, &actorID, &row.FileID, &name, &data); err != nil {
		return row, err
	}
	if t, err := time.Parse(journal.TimeLayout, ts); err == nil {
		row.When, row.Short = t.In(loc).Format(historyTime), t.In(loc).Format("2 Jan 2006, 15:04")
	}
	row.By = byWhom(row.Event, actor)
	row.Actor = actor
	if actorID != "" {
		row.Actor = actorID
	}
	if !fileIDRE.MatchString(row.FileID) {
		row.FileID = ""
	}
	dec := json.NewDecoder(strings.NewReader(data))
	dec.UseNumber()
	var d map[string]any
	if err := dec.Decode(&d); err != nil {
		return row, err
	}
	if d["trigger"] == pipeline.TriggerIndexArchive { // TidySafe read the archive
		row.By = "TidySafe"
	}
	maskData(d, show)
	row.Name, row.Text, row.Data = show(name), eventText(row.Event, d), prettyData(d)
	return row, nil
}

// maskData masks every text in journal data in place (§18.6). Hashes stay: a part of one could
// look like an IBAN.
func maskData(v any, show func(string) string) any {
	switch t := v.(type) {
	case string:
		if fileIDRE.MatchString(strings.TrimPrefix(t, "sha256:")) {
			return t
		}
		return show(t)
	case []any:
		for i := range t {
			t[i] = maskData(t[i], show)
		}
	case map[string]any:
		for k := range t {
			t[k] = maskData(t[k], show)
		}
	}
	return v
}

func prettyData(d map[string]any) string {
	if len(d) == 0 {
		return ""
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // the template escapes
	enc.SetIndent("", "  ")
	if enc.Encode(d) != nil {
		return ""
	}
	return strings.TrimSpace(buf.String())
}

// eventData reads the (masked) data of §15.5; what is missing is "".
type eventData map[string]any

func (d eventData) str(k string) string {
	switch t := d[k].(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	}
	return ""
}

// place is a Loc; the archive is left out, because it is the usual one.
func (d eventData) place(k string) string {
	l, _ := d[k].(map[string]any)
	root, _ := l["root"].(string)
	p, _ := l["path"].(string)
	if root == "archive_root" || root == "" {
		return p
	}
	return root + "/" + p
}

// values are category, issuer and date as far as they are set.
func (d eventData) values() string {
	var parts []string
	for _, k := range []string{"category", "issuer", "date"} {
		if t := d.str(k); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " · ")
}

func paren(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

func arrow(s string) string {
	if s == "" {
		return ""
	}
	return " → " + s
}

// eventText says in a few words what happened.
func eventText(event string, data map[string]any) string {
	d := eventData(data)
	switch event {
	case "daemon_started":
		return "TidySafe " + d.str("tidysafe_version") + " started"
	case "daemon_stopped":
		return "TidySafe stopped" + paren(d.str("signal"))
	case "config_loaded":
		return "configuration loaded" + paren(d.str("trigger"))
	case "config_rejected":
		return "configuration refused, the previous one stays active"
	case "mode_changed":
		return "mode " + d.str("from") + arrow(d.str("to"))
	case "run_started":
		return "run started" + paren(d.str("trigger"))
	case "run_finished":
		var c pipeline.RunCounts
		raw, _ := json.Marshal(d["counts"])
		json.Unmarshal(raw, &c)
		return "run finished: " + runText(c)
	case "file_detected":
		return "new file " + d.str("original_name")
	case "file_skipped":
		return d.str("original_name") + " skipped" + paren(d.str("reason"))
	case "file_deferred":
		return d.str("original_name") + " waits" + paren(d.str("reason"))
	case "extraction_done":
		if d["rekey"] == true {
			return "sender key computed again"
		}
		t := "text read, " + d.str("page_count") + " pages"
		if d.str("page_count") == "1" {
			t = "text read, 1 page"
		}
		if d["ocr_used"] == true {
			t += ", by OCR"
		}
		return t
	case "classification":
		if d["archive_signal_conflict"] == true {
			return "looks like another category than the earlier documents of this sender"
		}
		how := methodNames[d.str("method")]
		if id := d.str("rule_id"); id != "" {
			how = "rule " + id
		}
		return d.values() + paren(how)
	case "decision":
		if d.str("mode") == config.ModeDryRun {
			switch d.str("decision") {
			case "file":
				return "would be filed"
			case "review":
				return "would need you" + paren(shortReason(d.str("reason")))
			}
		}
		return "decided: " + d.str("decision") + paren(d.str("reason"))
	case "mkdir":
		return "folder created: " + d.place("dir")
	case "action_intent":
		return "about to move" + arrow(d.place("dst"))
	case "action_result":
		switch st := d.str("status"); st {
		case "ok", "recovered_ok", "dry_run":
			if d.str("op") == "to_review" { // its place there says nothing
				return actionText("to_review", st)
			}
			return actionText(d.str("op"), st) + arrow(d.place("dst"))
		default:
			e, _ := d["error"].(map[string]any)
			return "not moved: " + st + paren(eventData(e).str("code"))
		}
	case "review_created":
		return "in review as " + d.str("review_id") + paren(d.str("reason"))
	case "review_resolved":
		t := map[string]string{"approve": "approved", "file": "filed by you", "unfile": "left unfiled", "reopen": "opened again",
			"vanished": "the file is no longer in review"}[d.str("action")]
		v, _ := d["values"].(map[string]any)
		if s := eventData(v).values(); s != "" {
			t += ": " + s
		}
		return t + paren(d.str("review_id"))
	case "undo":
		return "back to review as " + d.str("review_id")
	case "rule_proposed":
		return "rule drafted" + paren(d.str("review_id"))
	case "rule_created":
		return "rule " + d.str("rule_id") + " created"
	case "archive_moved":
		from := d.place("from")
		if from == "" {
			from = "it"
		}
		return "you moved " + from + arrow(d.place("to"))
	case "archive_removed":
		return "you deleted " + orDash(d.place("from"))
	case "archive_added":
		if d.str("trigger") == pipeline.TriggerIndexArchive {
			return "found in the archive: " + d.place("to")
		}
		return "you added " + d.place("to")
	case "archive_sync_done":
		return fmt.Sprintf("archive compared: %s moved, %s deleted, %s added", d.str("moved"), d.str("removed"), d.str("added"))
	case "retry":
		return "tried again"
	case "health":
		if d["ok"] == true {
			return d.str("component") + " works"
		}
		return d.str("component") + " has a problem" + paren(d.str("detail"))
	case "attention_changed":
		t := attentionTexts[d.str("kind")][0]
		if t == "" {
			t = d.str("kind")
		}
		if d["active"] == true {
			return t + paren(d.str("detail"))
		}
		return "solved: " + t
	case "seen":
		return "seen up to seq " + d.str("to_seq")
	case "kill_switch":
		if d["present"] == true {
			return "kill switch on"
		}
		return "kill switch off"
	case "halted":
		return "stopped: " + d.str("reason") + paren(d.str("detail"))
	case "resumed":
		return "resumed"
	case "journal_repaired":
		return "incomplete last line of the journal removed"
	case "error":
		return d.str("component") + " " + d.str("code") + paren(d.str("message"))
	case "ingest_started":
		return "upload agent started"
	case "ingest_stopped":
		return "upload agent stopped" + paren(d.str("reason"))
	case "ingest_intent", "ingest_deferred":
		return "upload " + d.str("src_name") + paren(d.str("reason"))
	case "ingest_result":
		return "upload " + d.str("status") + arrow(d.str("dst_name"))
	}
	return ""
}

// lastRefusal is the time and reason of the newest config_rejected event e that meets cond, ""
// if there is none.
func lastRefusal(db *sql.DB, p *config.Policy, show func(string) string, cond string) (string, error) {
	text := ""
	err := each(db, `SELECT e.ts, COALESCE(json_extract(e.data, '$.error'), '') FROM events e
		WHERE e.event = 'config_rejected' AND `+cond+` ORDER BY e.seq DESC LIMIT 1`, func(rows *sql.Rows) error {
		var ts, msg string
		err := rows.Scan(&ts, &msg)
		text = localTime(ts, p.Location) + ": " + show(msg)
		return err
	})
	return text, err
}
