package ui

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// "Since your last visit" (§19): what happened after the seen cursor, and what needs the user now.

type sinceBody struct {
	From, To    int64 // the range: From < seq ≤ To
	Hash        string
	Attention   []attentionRow
	Summary     []tile
	Changes     []sinceRow
	Days        []sinceDay
	More        string // what is not listed one by one
	Page, Pages int
	Prev, Next  string
	CSRF        string
	Nothing     bool
}

type sinceDay struct {
	Name string
	Rows []sinceRow
}

type sinceRow struct{ Time, FileID, Name, Text, By string }

// sinceActivity are the notable events about documents. Moves into review and out of it have an
// event of their own. In dry run a document is decided again and again; its last decision counts.
const sinceActivity = `e.notable = 1 AND e.seq > ?1 AND e.seq <= ?2 AND (
	e.event IN ('review_created', 'review_resolved', 'undo', 'retry', 'archive_moved', 'archive_removed', 'ingest_result', 'error')
	OR e.event = 'archive_added' AND ?3
	OR e.event = 'action_result' AND json_extract(e.data, '$.op') NOT IN ('to_review', 'resolve', 'undo')
	OR e.event = 'decision' AND e.seq IN (SELECT MAX(seq) FROM events WHERE event = 'decision' AND seq > ?1 AND seq <= ?2 GROUP BY file_id))`

const sinceChanges = `e.notable = 1 AND e.seq > ? AND e.seq <= ? AND e.event IN ('rule_created', 'mode_changed', 'config_loaded', 'config_rejected', 'halted', 'resumed', 'kill_switch', 'journal_repaired')`

// maxAddedListed: more files than this put into the archive are only counted, e.g. after the first
// reading of an existing archive.
const maxAddedListed = 20

func (s *Server) since(w http.ResponseWriter, r *http.Request, user string) {
	v := s.b.View()
	show := masker(v.Policy, r)
	b := sinceBody{Page: 1, CSRF: s.csrfToken(user, "/since/seen", s.clk.Now())}
	if n, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && n > 1 {
		b.Page = n
	}
	// A later page shows the same range as the first one, even if something happened since.
	to, _ := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)
	seenAt := ""
	if err := s.b.Read(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT COALESCE((SELECT value FROM meta WHERE key = 'last_seen_at'), ''), COALESCE((SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'last_seq'), 0),
			COALESCE((SELECT value FROM meta WHERE key = 'last_hash'), '')`).Scan(&seenAt, &b.To, &b.Hash); err != nil {
			return err
		}
		b.From = pipeline.SeenSeq(db)
		if to > b.From && to < b.To {
			b.To, b.Hash = to, ""
		}
		return s.loadSince(db, v, show, &b)
	}); err != nil {
		s.unavailable(w, r, user, "Since your last visit", err)
		return
	}
	desc := "Everything so far. Mark it as seen, and from then on this page shows only what is new."
	if t := localTime(seenAt, v.Policy.Location); t != "" {
		desc = "What happened after " + t + "."
	}
	if v.Policy.Runtime.Mode == config.ModeDryRun {
		desc += " Dry run: " + modeBadges[config.ModeDryRun][2]
	}
	refresh := v.Policy.UI.Since.RefreshSeconds
	if b.Page > 1 {
		refresh = 0
	}
	s.render(w, r, http.StatusOK, "since", "/since", user, page{Title: "Since your last visit", Crumb: "Since", Desc: desc, Refresh: refresh, Body: b})
}

func (s *Server) loadSince(db *sql.DB, v pipeline.View, show func(string) string, b *sinceBody) error {
	loc, mode := v.Policy.Location, v.Policy.Runtime.Mode
	var err error
	if b.Attention, err = loadAttention(db, v); err != nil {
		return err
	}
	c, err := pipeline.CountRange(db, mode, b.From, b.To)
	if err != nil {
		return err
	}
	filed, review := "Filed", "Sent to review"
	if mode == config.ModeDryRun {
		filed, review = "Would be filed", "Would need you"
	}
	resolved := count(db, `SELECT COUNT(*) FROM events WHERE seq > ? AND seq <= ? AND event = 'review_resolved' AND actor = 'user'`, b.From, b.To)
	const since = "/history?event="
	b.Summary = []tile{{filed, c.Filed(), since + "action_result", false}, {review, c.Review, "/review", c.Review > 0}, {"Decided by you", resolved, since + "review_resolved", false},
		{"Uploaded", c.Ingested, since + "ingest_result", false}, {"Duplicates", c.Duplicate, since + "action_result", false}, {"Errors", c.Errors, since + "error", c.Errors > 0}}

	row := func(rows *sql.Rows) (sinceRow, string, error) {
		e, err := scanEvent(rows, show, loc)
		if err != nil {
			return sinceRow{}, "", err
		}
		day, clock, _ := strings.Cut(e.When, " ")
		return sinceRow{Time: clock[:min(len(clock), 5)], FileID: e.FileID, Name: e.Name, Text: e.Text, By: e.By}, day, nil
	}
	if err := each(db, eventColumns+`FROM events e LEFT JOIN files f ON f.file_id = e.file_id WHERE `+sinceChanges+` ORDER BY e.seq DESC LIMIT 50`, func(rows *sql.Rows) error {
		c, day, err := row(rows)
		if t, perr := time.Parse(time.DateOnly, day); perr == nil {
			c.Time = t.Format("2 Jan") + ", " + c.Time
		}
		b.Changes = append(b.Changes, c)
		return err
	}, b.From, b.To); err != nil {
		return err
	}

	added := count(db, `SELECT COUNT(*) FROM events WHERE notable = 1 AND seq > ? AND seq <= ? AND event = 'archive_added'`, b.From, b.To)
	listAdded := added <= maxAddedListed
	if !listAdded {
		b.More = fmt.Sprintf("%d files were found in the archive for the first time", added)
	}
	size := max(v.Policy.UI.Since.MaxRows, 1)
	total := count(db, `SELECT COUNT(*) FROM events e WHERE `+sinceActivity, b.From, b.To, listAdded)
	b.Pages = max((total+size-1)/size, 1)
	b.Page = min(b.Page, b.Pages)
	today, yesterday := s.clk.Now().In(loc).Format(time.DateOnly), s.clk.Now().In(loc).AddDate(0, 0, -1).Format(time.DateOnly)
	last := ""
	if err := each(db, eventColumns+`FROM events e LEFT JOIN files f ON f.file_id = e.file_id WHERE `+sinceActivity+` ORDER BY e.seq DESC LIMIT ?4 OFFSET ?5`, func(rows *sql.Rows) error {
		a, day, err := row(rows)
		if err != nil {
			return err
		}
		if day != last {
			last = day
			name := map[string]string{today: "Today", yesterday: "Yesterday"}[day]
			if t, perr := time.Parse(time.DateOnly, day); name == "" && perr == nil {
				name = t.Format("Monday, 2 January 2006")
			}
			b.Days = append(b.Days, sinceDay{Name: name})
		}
		d := &b.Days[len(b.Days)-1]
		d.Rows = append(d.Rows, a)
		return nil
	}, b.From, b.To, listAdded, size, (b.Page-1)*size); err != nil {
		return err
	}
	b.Nothing = b.From >= b.To || len(b.Days)+len(b.Changes) == 0 && b.More == ""
	link := func(page int) string {
		return "/since?" + url.Values{"page": {strconv.Itoa(page)}, "to": {strconv.FormatInt(b.To, 10)}}.Encode()
	}
	if b.Page > 1 {
		b.Prev = link(b.Page - 1)
	}
	if b.Page < b.Pages {
		b.Next = link(b.Page + 1)
	}
	return nil
}

// markSeen moves the cursor to what the page showed, not to what came later (§19.1).
func (s *Server) markSeen(w http.ResponseWriter, r *http.Request, user string) {
	to, err := strconv.ParseInt(r.PostFormValue("to_seq"), 10, 64)
	if err == nil {
		err = s.b.MarkSeen(r.Context(), to, "ui:"+user)
	}
	if err != nil {
		s.redirectWith(w, r, "/since", flash{Error: true, Text: "That did not work. Please try again."})
		return
	}
	s.redirect(w, r, "/since", "Marked as seen.")
}

// loadAttention lists the active items (§19.3), the most important first, with their counts.
func loadAttention(db *sql.DB, v pipeline.View) ([]attentionRow, error) {
	var out []attentionRow
	err := each(db, `SELECT kind, severity, since, COALESCE(detail, '') FROM attention
		ORDER BY CASE severity WHEN 'critical' THEN 0 WHEN 'warning' THEN 1 ELSE 2 END, since`, func(rows *sql.Rows) error {
		var kind, severity, since, detail string
		if err := rows.Scan(&kind, &severity, &since, &detail); err != nil {
			return err
		}
		a := attentionItem(kind, severity, localTime(since, v.Policy.Location), detail)
		if n := v.Counts[kind]; n > 0 {
			a.Text += fmt.Sprintf(": %d", n)
		}
		out = append(out, a)
		return nil
	})
	return out, err
}
