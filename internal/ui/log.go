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
	"unicode"
	"unicode/utf8"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// Log (§18.5 UI rework, C106): what is not about one document, by category, with the health now
// and the last check of the inbox on top. Technical lists every event, as the history did.

var (
	eventNameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{1,40}$`)
	filePartRE  = regexp.MustCompile(`^[0-9a-fA-F]{8,64}$`)
	fileIDRE    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// everything is the choice of the event filter that shows every event.
const everything = "all"

// logCategories are the categories of the Log and their events.
var logCategories = []struct {
	id, label string
	events    []string
}{
	{"settings", "Settings", []string{"config_loaded", "config_rejected", "mode_changed"}},
	{"rules", "Rules", []string{"rule_created", "rules_edited"}},
	{"safety", "Safety", []string{"halted", "resumed", "kill_switch", "journal_repaired"}},
	{"health", "Health", []string{"health", "attention_changed"}},
	{"uploads", "Uploads", []string{"ingest_started", "ingest_stopped"}},
	{"system", "System", []string{"daemon_started", "daemon_stopped", "error"}},
}

// configKey identifies what a config_loaded loaded; the Log lists a load only if it changed.
const configKey = `COALESCE(%[1]s.data->>'policy_sha256', '') || '/' || COALESCE(%[1]s.data->>'rules_sha256', '')`

// logEvents is the condition of the overview: the events of the categories, errors without a
// file, and loads of the configuration that changed something.
var logEvents, logCategoryOf = func() (string, map[string]string) {
	var names []string
	of := map[string]string{}
	for _, c := range logCategories {
		for _, e := range c.events {
			names = append(names, "'"+e+"'")
			of[e] = c.label
		}
	}
	return `e.event IN (` + strings.Join(names, ", ") + `) AND (e.event <> 'error' OR COALESCE(e.file_id, '') = '')
		AND (e.event <> 'config_loaded' OR ` + fmt.Sprintf(configKey, "e") + ` IS NOT (SELECT ` + fmt.Sprintf(configKey, "p") + `
			FROM events p WHERE p.event = 'config_loaded' AND p.seq < e.seq ORDER BY p.seq DESC LIMIT 1))`, of
}()

var logColumns = []column{{"time", "Time", "w-time", "desc"}, {"category", "Category", "w-cat", "asc"}}

// eventNames are the choices of the event filter in plain words; the others keep their name of §15.5.
var eventNames = map[string]string{
	"action_result": "Filed or sent to review", "review_resolved": "Decided by you", "undo": "Taken back", "archive_moved": "Moved by you",
	"archive_removed": "Deleted by you", "archive_added": "Found in the archive", "file_detected": "New in the inbox", "file_deferred": "Postponed",
	"mode_changed": "Mode changed", "config_rejected": "Settings refused", "config_loaded": "Settings loaded", "rule_created": "Rule created",
	"ingest_result": "Uploaded", "error": "Errors", "run_finished": "Checks of the inbox",
}

type logBody struct {
	Technical              bool
	Overview, TechnicalURL string
	From, To, Q, File      string
	Categories, Events     []option
	Headers                []sortHeader
	Rows                   []eventRow
	Error                  string
	Filtered               bool
	Total, Page, Pages     int
	Prev, Next, Clear      string
	Health                 []healthRow
	LastRun                *lastRun
}

// eventRow is one event in the Log and in the timeline of a file.
type eventRow struct {
	Seq                int64
	When, Event, Actor string
	FileID, Name, Text string
	Data               string // masked JSON (timeline)
	Short, By          string // time and actor for people
	Category           string // Log
}

// eventFilter collects the conditions of a list of events.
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

func (s *Server) logPage(w http.ResponseWriter, r *http.Request, user string) {
	q := r.URL.Query()
	if q.Get("view") == "technical" {
		s.technicalLog(w, r, user)
		return
	}
	b, l, err := s.loadLog(q)
	if err != nil {
		s.unavailable(w, r, user, "Log", err)
		return
	}
	b.Headers = l.headers()
	code := http.StatusOK
	if b.Error != "" {
		code = http.StatusUnprocessableEntity
	}
	s.render(w, r, code, "log", "/log", user, page{Title: "Log", Crumb: "Log",
		Desc: "What happened to TidySafe itself: settings, rules, safety, health, uploads.", Body: b})
}

// loadLog builds one page of the Log.
func (s *Server) loadLog(q url.Values) (logBody, *listState, error) {
	v := s.b.View()
	show := masker(v.Policy, q)
	loc := v.Policy.Location
	get := func(k string) string { return strings.TrimSpace(q.Get(k)) }
	category := get("category")
	b := logBody{From: get("from"), To: get("to"), Q: get("q"), Overview: "/log", TechnicalURL: "/log?view=technical", Clear: "/log"}
	l := newList("/log", q, logColumns, "time")
	for _, f := range [][2]string{{"from", b.From}, {"to", b.To}, {"category", category}, {"q", b.Q}} {
		l.keep(f[0], f[1])
	}
	b.Error = l.errorMessage

	var f eventFilter
	f.add(logEvents)
	lo, hi, msg := period(b.From, b.To, loc)
	if msg != "" {
		b.Error = msg
	}
	if lo != "" {
		f.add("e.ts >= ?", lo)
	}
	if hi != "" {
		f.add("e.ts < ?", hi)
	}
	known := category == ""
	b.Categories = []option{{Label: "Every category", Selected: known}}
	for _, c := range logCategories {
		b.Categories = append(b.Categories, option{ID: c.id, Label: c.label, Selected: c.id == category})
		if c.id == category {
			known = true
			f.add(`e.event IN ('` + strings.Join(c.events, "', '") + `')`)
		}
	}
	if !known {
		b.Error = "This category does not exist."
	}
	b.Filtered = b.From != "" || b.To != "" || category != "" || b.Q != ""

	var rows []eventRow
	err := s.b.Read(func(db *sql.DB) error {
		var err error
		if b.LastRun, err = loadLastRun(db, loc); err != nil || b.Error != "" {
			return err
		}
		needle := sortText(b.Q)
		return each(db, eventColumns+f.from()+` ORDER BY e.seq DESC`, func(r *sql.Rows) error {
			row, err := scanEvent(r, show, loc)
			row.Text = upperFirst(row.Text)
			row.Category = logCategoryOf[row.Event]
			if needle == "" || strings.Contains(sortText(row.Text), needle) {
				rows = append(rows, row)
			}
			return err
		}, f.args...)
	})
	if err != nil {
		return b, l, err
	}
	b.Health = s.health(v)
	if l.key == "category" {
		sort.SliceStable(rows, func(i, j int) bool { return l.less(rows[i].Category, rows[j].Category, rows[i].Seq > rows[j].Seq) })
	} else if l.keyDir == "asc" {
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Seq < rows[j].Seq })
	}
	var from, to int
	b.Total = len(rows)
	from, to, b.Pages, b.Prev, b.Next = l.pages(len(rows))
	b.Page, b.Rows = l.page, rows[from:to]
	if b.Error != "" {
		b.Rows = nil
	}
	return b, l, nil
}

// componentName names a part of TidySafe as Health now does.
func componentName(id string) string {
	if id == "llm" {
		return "language model"
	}
	return id
}

// upperFirst starts a text with a capital letter.
func upperFirst(s string) string {
	c, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(c)) + s[n:]
}

// technicalLog lists every event with its number and name (view=technical).
func (s *Server) technicalLog(w http.ResponseWriter, r *http.Request, user string) {
	b, err := s.loadTechnical(r.URL.Query())
	if err != nil {
		s.unavailable(w, r, user, "Log", err)
		return
	}
	code := http.StatusOK
	if b.Error != "" {
		code = http.StatusUnprocessableEntity
	}
	s.render(w, r, code, "log", "/log", user, page{Title: "Log", Crumb: "Log",
		Desc: "Every event of the journal, newest first, with its number.", Body: b})
}

// loadTechnical builds one page of the technical log.
func (s *Server) loadTechnical(q url.Values) (logBody, error) {
	v := s.b.View()
	show := masker(v.Policy, q)
	loc := v.Policy.Location
	get := func(k string) string { return strings.TrimSpace(q.Get(k)) }
	event := get("event")
	b := logBody{Technical: true, From: get("from"), To: get("to"), File: get("file"), Page: 1, Overview: "/log", TechnicalURL: "/log?view=technical",
		Clear: "/log?view=technical"}

	var f eventFilter
	lo, hi, msg := period(b.From, b.To, loc)
	b.Error = msg
	if lo != "" {
		f.add("e.ts >= ?", lo)
	}
	if hi != "" {
		f.add("e.ts < ?", hi)
	}
	if event != "" && event != everything {
		if eventNameRE.MatchString(event) {
			f.add("e.event = ?", event)
		} else {
			b.Error, event = "This event does not exist.", ""
		}
	}
	if b.File != "" {
		like := likeArg(b.File)
		cond, args := `f.original_name LIKE ? ESCAPE '\' OR f.rel_path LIKE ? ESCAPE '\'`, []any{like, like}
		if filePartRE.MatchString(b.File) {
			id := strings.ToLower(b.File)
			cond, args = cond+" OR (e.file_id >= ? AND e.file_id < ?)", append(args, id, id+"g") // "g" follows every hex digit
		}
		f.add("("+cond+")", args...)
	}
	b.Filtered = len(f.where) > 0
	b.Page = pageParam(q, "page")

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
		b.Pages = max((b.Total+listPageSize-1)/listPageSize, 1)
		b.Page = min(b.Page, b.Pages)
		return each(db, eventColumns+f.from()+` ORDER BY e.seq DESC LIMIT ? OFFSET ?`, func(rows *sql.Rows) error {
			row, err := scanEvent(rows, show, loc)
			b.Rows = append(b.Rows, row)
			return err
		}, append(f.args, listPageSize, (b.Page-1)*listPageSize)...)
	})
	if err != nil {
		return b, err
	}
	link := func(page int) string {
		u := url.Values{"view": {"technical"}}
		for k, val := range map[string]string{"from": b.From, "to": b.To, "event": event, "file": b.File} {
			if val != "" {
				u.Set(k, val)
			}
		}
		if page > 1 {
			u.Set("page", strconv.Itoa(page))
		}
		return "/log?" + u.Encode()
	}
	links(&b.Page, b.Pages, &b.Prev, &b.Next, link)
	return b, nil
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
	out := []option{{ID: everything, Label: "Every event", Selected: selected == "" || selected == everything}}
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

func scanEvent(rows *sql.Rows, show func(string) string, loc *time.Location) (eventRow, error) {
	var row eventRow
	var ts, actor, actorID, name, data string
	if err := rows.Scan(&row.Seq, &ts, &row.Event, &actor, &actorID, &row.FileID, &name, &data); err != nil {
		return row, err
	}
	if t, err := time.Parse(journal.TimeLayout, ts); err == nil {
		row.When, row.Short = t.In(loc).Format(timeFormatSeconds), t.In(loc).Format(timeFormat)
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

// list is a list of texts.
func (d eventData) list(k string) []string {
	l, _ := d[k].([]any)
	var out []string
	for _, v := range l {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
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
	case "rules_edited":
		var parts []string
		for _, k := range [][2]string{{"added", "added"}, {"changed", "changed"}, {"removed", "removed"}} {
			if ids := d.list(k[0]); len(ids) > 0 {
				parts = append(parts, strings.Join(ids, ", ")+" "+k[1])
			}
		}
		t := "rules.yaml edited"
		if len(parts) > 0 {
			t += ": " + strings.Join(parts, "; ")
		}
		if c := d.str("commit"); c != "" {
			t += " (commit " + c[:min(len(c), 7)] + ")"
		}
		return t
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
			return componentName(d.str("component")) + " works"
		}
		return componentName(d.str("component")) + " has a problem" + paren(d.str("detail"))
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
		return componentName(d.str("component")) + ": " + d.str("code") + paren(d.str("message"))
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
