package ui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

// Dashboard, the one start page (§18.5 UI rework, §19.4, C103): what needs attention, what waits
// for the user, and the documents since the last visit.

const waitingPageSize = 50

type dashboardBody struct {
	Attention []attentionRow
	Waiting   waitingBody
	New       newBody
}

// waitingBody lists every open review item, oldest first (C103).
type waitingBody struct {
	Rows        []queueRow
	Total       int
	Bulk        bool // supervised: approve several at once
	Approvable  bool // at least one of them is complete
	Disabled    bool
	CSRF        string
	Page, Pages int
	Prev, Next  string
}

type queueRow struct {
	ID, Name, Reason, Why, Dir, File, Open, Age string
	Version                                     int64
	Selectable                                  bool
	place                                       wire.Place
	open                                        []string
}

// newBody is the range after the seen cursor, one row per document (§19.4).
type newBody struct {
	Since       string // local time of the last "mark as seen", "" before the first
	From, To    int64  // the range: From < seq ≤ To
	Hash        string
	Rows        []docRow
	More        string // files found in the archive, only counted
	added       int    // how many
	total       int    // documents
	Changes     int    // events in the range that are not about a document
	CSRF        string
	Page, Pages int
	Prev, Next  string
	Nothing     bool
}

type attentionRow struct{ Severity, Text, Since, Link string }

type lastRun struct{ When, Took, Counts string }

type healthRow struct{ Name, State, Label, Text string }

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request, user string) {
	s.renderDashboard(w, r, user, http.StatusOK, nil)
}

func (s *Server) renderDashboard(w http.ResponseWriter, r *http.Request, user string, code int, fl *flash) {
	b, err := s.loadDashboard(r.URL.Query())
	if err != nil {
		s.unavailable(w, r, user, "Dashboard", err)
		return
	}
	v, now := s.b.View(), s.clk.Now()
	b.Waiting.CSRF, b.New.CSRF = s.csrfToken(user, "/waiting/approve-selected", now), s.csrfToken(user, "/seen", now)
	links(&b.Waiting.Page, b.Waiting.Pages, &b.Waiting.Prev, &b.Waiting.Next, func(n int) string { return dashboardURL(n, b.New.Page, b.New.To) })
	links(&b.New.Page, b.New.Pages, &b.New.Prev, &b.New.Next, func(n int) string { return dashboardURL(b.Waiting.Page, n, b.New.To) })

	desc := "What needs you, and the documents since your last visit."
	if v.Policy.Runtime.Mode == config.ModeDryRun {
		desc += " Dry run: " + modeBadges[config.ModeDryRun][2]
	}
	refresh := v.Policy.UI.Since.RefreshSeconds
	if b.New.Page > 1 || b.Waiting.Page > 1 || code != http.StatusOK { // a refused form: its address has no page to load again
		refresh = 0
	}
	s.render(w, r, code, "dashboard", "/", user, page{Title: "Dashboard", Crumb: "Dashboard", Desc: desc, Refresh: refresh,
		Flash: fl, Body: b})
}

// loadDashboard builds the start page; q has wait, page, to and reveal.
func (s *Server) loadDashboard(q url.Values) (dashboardBody, error) {
	v := s.b.View()
	show := masker(v.Policy, q)
	dry := v.Policy.Runtime.Mode == config.ModeDryRun
	now := s.clk.Now()
	b := dashboardBody{}
	b.Waiting = waitingBody{Page: pageParam(q, "wait"), Disabled: locked(v), Bulk: v.Policy.Runtime.Mode == config.ModeSupervised}
	b.New = newBody{Page: pageParam(q, "page")}
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64) // a later page shows the same range as the first one
	var items []reviewItem
	var docs []docState
	var times []string
	if err := s.b.Read(func(db *sql.DB) error {
		var err error
		if b.Attention, err = loadAttention(db, v); err != nil {
			return err
		}
		if items, err = loadWaiting(db, v.Policy, dry, &b.Waiting); err != nil {
			return err
		}
		if docs, times, err = loadNew(db, v, dry, to, &b.New); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return b, err
	}
	for _, it := range items {
		row := queueRow{ID: it.ID, Name: show(it.Name), Reason: shortReason(it.Reason), Why: reasonTexts[it.Reason], Age: age(it.Created, now), Version: it.Version,
			Open: "—", Selectable: b.Waiting.Bulk && !it.Virtual && it.complete()}
		res := it.result(v.Policy, it.values(), s.b.Text(it.FileID))
		row.Dir, row.File = show(shownDir(v.Policy, res.Dir)), show(res.File)
		row.place, row.open = place(v.Policy, show, res.Dir, res.File, false), res.Open
		if !res.complete() {
			row.Open = strings.Join(res.Open, ", ")
			row.Selectable = false // nothing to approve without a target
		}
		b.Waiting.Approvable = b.Waiting.Approvable || row.Selectable
		b.Waiting.Rows = append(b.Waiting.Rows, row)
	}
	b.Waiting.Bulk = b.Waiting.Bulk && len(b.Waiting.Rows) > 0
	for i, d := range docs {
		b.New.Rows = append(b.New.Rows, s.docRow(v.Policy, show, d, times[i]))
	}
	return b, nil
}

func pageParam(q url.Values, key string) int {
	if n, err := strconv.Atoi(q.Get(key)); err == nil && n > 1 {
		return n
	}
	return 1
}

// links sets the previous and next page of a list.
func links(page *int, pages int, prev, next *string, url func(int) string) {
	*page = min(*page, max(pages, 1))
	if *page > 1 {
		*prev = url(*page - 1)
	}
	if *page < pages {
		*next = url(*page + 1)
	}
}

func dashboardURL(wait, page int, to int64) string {
	u := url.Values{}
	if wait > 1 {
		u.Set("wait", strconv.Itoa(wait))
	}
	if page > 1 {
		u.Set("page", strconv.Itoa(page))
		u.Set("to", strconv.FormatInt(to, 10))
	}
	if len(u) == 0 {
		return "/"
	}
	return "/?" + u.Encode()
}

// loadWaiting reads the open review items of one page, oldest first.
func loadWaiting(db *sql.DB, p *config.Policy, dry bool, b *waitingBody) ([]reviewItem, error) {
	b.Total = count(db, openReview, dry)
	b.Pages = max((b.Total+waitingPageSize-1)/waitingPageSize, 1)
	b.Page = min(b.Page, b.Pages)
	var items []reviewItem
	if err := each(db, itemColumns+`WHERE r.status = 'open' AND `+listedItem+` ORDER BY r.created_seq LIMIT ? OFFSET ?`, func(rows *sql.Rows) error {
		it, err := scanItem(rows.Scan)
		items = append(items, it)
		return err
	}, dry, waitingPageSize, (b.Page-1)*waitingPageSize); err != nil {
		return nil, err
	}
	for i := range items {
		var err error
		if items[i].Own, err = pipeline.OwnSchemes(db, p, items[i].FileID); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// loadNew reads the documents with a notable event after the seen cursor, the latest first.
func loadNew(db *sql.DB, v pipeline.View, dry bool, to int64, b *newBody) ([]docState, []string, error) {
	var seenAt string
	if err := db.QueryRow(`SELECT COALESCE((SELECT value FROM meta WHERE key = 'last_seen_at'), ''), COALESCE((SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'last_seq'), 0),
		COALESCE((SELECT value FROM meta WHERE key = 'last_hash'), '')`).Scan(&seenAt, &b.To, &b.Hash); err != nil {
		return nil, nil, err
	}
	b.Since = localTime(seenAt, v.Policy.Location)
	b.From = pipeline.SeenSeq(db)
	if to > b.From && to < b.To {
		b.To, b.Hash = to, ""
	}
	added := count(db, `SELECT COUNT(*) FROM events WHERE notable = 1 AND seq > ? AND seq <= ? AND event = 'archive_added'`, b.From, b.To)
	listAdded := added <= maxAddedListed
	if !listAdded {
		b.added = added
		b.More = fmt.Sprintf("%d files were found in the archive for the first time", added)
	}
	b.Changes = count(db, `SELECT COUNT(*) FROM events e WHERE `+sinceChanges, b.From, b.To)
	size := max(v.Policy.UI.Since.MaxRows, 1)
	total := count(db, `SELECT COUNT(DISTINCT e.file_id) FROM events e WHERE `+sinceActivity+` AND e.file_id IS NOT NULL`, b.From, b.To, listAdded)
	b.total = total
	b.Pages = max((total+size-1)/size, 1)
	b.Page = min(b.Page, b.Pages)
	var ids, times []string // first the page, then each document: one connection may be all there is
	if err := each(db, `SELECT l.file_id, (SELECT ts FROM events WHERE seq = l.last) FROM (SELECT e.file_id, MAX(e.seq) AS last FROM events e
		WHERE `+sinceActivity+` AND e.file_id IS NOT NULL GROUP BY e.file_id) l ORDER BY l.last DESC LIMIT ?4 OFFSET ?5`, func(rows *sql.Rows) error {
		var id, ts string
		err := rows.Scan(&id, &ts)
		ids, times = append(ids, id), append(times, localTime(ts, v.Policy.Location))
		return err
	}, b.From, b.To, listAdded, size, (b.Page-1)*size); err != nil {
		return nil, nil, err
	}
	var docs []docState
	for _, id := range ids {
		f, err := scanFile(db.QueryRow(fileColumns+`WHERE f.file_id = ?`, id).Scan)
		if err != nil {
			return nil, nil, err
		}
		d, err := loadDocState(db, dry, f)
		if err != nil {
			return nil, nil, err
		}
		docs = append(docs, d)
	}
	b.Nothing = b.From >= b.To || len(docs) == 0 && b.More == "" && b.Changes == 0
	return docs, times, nil
}

func loadLastRun(db *sql.DB, loc *time.Location) (*lastRun, error) {
	var out *lastRun
	err := each(db, `SELECT ts, data FROM events WHERE event = 'run_finished' ORDER BY seq DESC LIMIT 1`, func(rows *sql.Rows) error {
		var ts, data string
		if err := rows.Scan(&ts, &data); err != nil {
			return err
		}
		var d struct {
			DurationMS int64              `json:"duration_ms"`
			Counts     pipeline.RunCounts `json:"counts"`
		}
		if err := json.Unmarshal([]byte(data), &d); err != nil {
			return err
		}
		out = &lastRun{When: localTime(ts, loc), Took: fmt.Sprintf("%.1f s", float64(d.DurationMS)/1000), Counts: runText(d.Counts)}
		return nil
	})
	return out, err
}

// health reads the journal tail for the health rows.
func (s *Server) health(v pipeline.View) []healthRow {
	seq, hash := "0", ""
	s.b.Read(func(db *sql.DB) error {
		return db.QueryRow(`SELECT COALESCE((SELECT value FROM meta WHERE key = 'last_seq'), '0'), COALESCE((SELECT value FROM meta WHERE key = 'last_hash'), '')`).Scan(&seq, &hash)
	})
	return healthRows(v, seq, hash)
}

// each runs a query and calls fn for every row.
func each(db *sql.DB, q string, fn func(*sql.Rows) error, args ...any) error {
	rows, err := db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// actionText names a move for the user (op of §12.1).
func actionText(op, status string) string {
	done := map[string][2]string{"file": {"filed", "file"}, "resolve": {"filed", "file"}, "to_review": {"sent to review", "ask you"},
		"to_duplicates": {"duplicate", "move to duplicates"}, "undo": {"back to review", "send back to review"}}[op]
	switch status {
	case "dry_run":
		return "would " + done[1]
	case "failed":
		return "could not be moved"
	}
	return done[0]
}

var methodNames = map[string]string{"rule": "rule", "archive": "like the last one", "user": "you", "llm": "language model", "llm_auto": "language model", "imported": "imported", "precedent": "like a similar one"}

func runText(c pipeline.RunCounts) string {
	var parts []string
	for _, p := range []struct {
		n    int
		text string
	}{{c.Filed, "filed"}, {c.Review, "to review"}, {c.Duplicate, "duplicate"}, {c.Deferred, "deferred"}, {c.Skipped, "skipped"}, {c.Errors, "errors"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.text))
		}
	}
	if len(parts) == 0 {
		return "nothing to do"
	}
	return strings.Join(parts, ", ")
}

// attentionTexts are the items of §19.3: what is wrong, and the page that helps.
var attentionTexts = map[string][2]string{
	"halted":                {"TidySafe is stopped", ""},
	"kill_switch":           {"The kill switch is on", ""},
	"chain_mismatch":        {"Journal and index do not match; run tidysafe verify-log on the Mac", ""},
	"config_rejected":       {"The changed configuration is not valid; the previous one stays active", "/settings"},
	"config_tamper":         {"The policy file is writable for TidySafe", "/settings"},
	"archive_unavailable":   {"The archive is not available", ""},
	"disk_low":              {"The disk is almost full", ""},
	"llm_unavailable":       {"The language model is not available", ""},
	"egress_open":           {"The firewall for TidySafe is not active; run the installer on the Mac again", ""},
	"llm_not_isolated":      {"The language model does not run as its own user; run the installer on the Mac again", ""},
	"file_blocked":          {"Files are blocked after repeated errors", "/documents?result=blocked"},
	"review_open":           {"Documents are waiting for your review", "/"},
	"deferred":              {"Documents have been waiting for more than an hour", "/documents?result=postponed"},
	"ingest_stale":          {"The upload agent does not answer; is somebody logged in at the Mac?", ""},
	"icloud_not_downloaded": {"Uploads are not downloaded by iCloud yet", "/log?view=technical&event=ingest_deferred"},
	"ingest_failed":         {"Uploads could not be taken over", "/log?view=technical&event=ingest_result"},
	"rules_commit_failed":   {"A new rule is in force, but git did not record it; see the log on the Mac", "/rules"},
	"rules_repo_has_remote": {"The rules repository has a remote; new rules are not recorded, because they could leave the Mac", "/rules"},
}

func attentionItem(kind, severity, since, detail string) attentionRow {
	t, ok := attentionTexts[kind]
	if !ok {
		t[0] = kind
	}
	if detail == "many_files_missing" {
		t[0] = "Many archived files are missing; nothing was recorded as deleted"
	} else if detail != "" {
		t[0] += " (" + detail + ")"
	}
	return attentionRow{Severity: severity, Text: t[0], Since: since, Link: t[1]}
}

func healthRows(v pipeline.View, seq, hash string) []healthRow {
	var out []healthRow
	for _, c := range []struct{ id, name, text string }{
		{"llm", "Language model", strings.TrimSpace(v.Policy.Classification.LLM.Model + " " + short(v.ModelDigest))},
		{"archive", "Archive", "marker and volume"},
		{"disk", "Disk", fmt.Sprintf("%d GB free", v.DiskFreeMB/1024)},
	} {
		h := v.Health[c.id]
		row := healthRow{Name: c.name, State: "ok", Label: "OK", Text: c.text}
		switch {
		case !h.Known:
			row.State, row.Label, row.Text = "unknown", "Not checked yet", ""
		case !h.OK:
			row.State, row.Label, row.Text = "bad", "Problem", h.Detail
		}
		out = append(out, row)
	}
	j := healthRow{Name: "Journal", State: "ok", Label: "OK",
		Text: fmt.Sprintf("seq %s · %s · checked at start, %s", seq, short(hash), v.Started.In(v.Policy.Location).Format(timeFormat))}
	if !v.IndexOK {
		j.State, j.Label, j.Text = "bad", "Problem", "the index does not match the journal"
	}
	return append(out, j)
}

// short is the beginning of a hash or digest.
func short(h string) string {
	h = strings.TrimPrefix(h, "sha256:")
	return h[:min(len(h), 12)]
}

// timeFormat is how every page writes a time (C129): the same order as the dates of documents and
// file names, so columns line up. The technical log adds the seconds.
const (
	timeFormat        = "2006-01-02 15:04"
	timeFormatSeconds = "2006-01-02 15:04:05"
)

// localTime formats a journal time in ui.timezone; "" if it cannot be read.
func localTime(ts string, loc *time.Location) string {
	t, err := time.Parse(journal.TimeLayout, ts)
	if err != nil {
		return ""
	}
	return t.In(loc).Format(timeFormat)
}

func age(ts string, now time.Time) string {
	t, err := time.Parse(journal.TimeLayout, ts)
	if err != nil {
		return ""
	}
	switch d := now.Sub(t); {
	case d < time.Hour:
		return fmt.Sprintf("%d min", max(int(d.Minutes()), 0))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	}
}

// maskIBANs shows IBANs as country, check digits and the last 4 characters (§18.6).
func maskIBANs(text string) string {
	for _, iban := range extract.IBANs(text) {
		re := regexp.MustCompile("(?i)" + strings.Join(strings.Split(iban, ""), " ?"))
		text = re.ReplaceAllString(text, iban[:4]+" •••• "+iban[len(iban)-4:])
	}
	return text
}
