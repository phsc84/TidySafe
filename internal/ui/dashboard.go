package ui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// Dashboard (§18.5, Appendix J.2).

type dashboardBody struct {
	Tiles     []tile
	Recent    []recentRow
	Attention []attentionRow
	LastRun   *lastRun
	Health    []healthRow
	Oldest    []oldestRow
}

// tile is a number that leads to the documents it counts; Alert: it needs the user.
type tile struct {
	Name  string
	Value int
	Link  string
	Alert bool
}

type recentRow struct{ When, Kind, FileID, Name, Target, Method string }

type attentionRow struct{ Severity, Text, Since, Link string }

type lastRun struct{ When, Took, Counts string }

type healthRow struct{ Name, State, Label, Text string }

type oldestRow struct{ ID, Name, Reason, Age string }

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request, user string) {
	v := s.b.View()
	show := masker(v.Policy, r)
	b := dashboardBody{}
	desc := "What TidySafe did today and what is waiting for you."
	if v.Policy.Runtime.Mode == config.ModeDryRun {
		desc = "Dry run: " + modeBadges[config.ModeDryRun][2]
	}
	err := s.b.Read(func(db *sql.DB) error { return s.loadDashboard(db, v, show, &b) })
	if err != nil {
		s.unavailable(w, r, user, "Dashboard", err)
		return
	}
	s.render(w, r, http.StatusOK, "dashboard", "/", user, page{Title: "Dashboard", Crumb: "Dashboard",
		Desc: desc, Refresh: v.Policy.UI.Since.RefreshSeconds, Body: b})
}

func (s *Server) loadDashboard(db *sql.DB, v pipeline.View, show func(string) string, b *dashboardBody) error {
	loc, now := v.Policy.Location, s.clk.Now()
	n := now.In(loc)
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc).UTC().Format(journal.TimeLayout)
	dry := v.Policy.Runtime.Mode == config.ModeDryRun
	var filed, duplicates, review, blocked int
	const moved = `(SELECT COUNT(*) FROM events WHERE event = 'action_result' AND ts >= ?
		AND json_extract(data, '$.status') IN ('ok', 'recovered_ok') AND json_extract(data, '$.op') IN `
	if err := db.QueryRow(`SELECT `+moved+`('file', 'resolve')), `+moved+`('to_duplicates')), (`+openReview+`),
		(SELECT COUNT(*) FROM files WHERE status = 'blocked')`, today, today, dry).Scan(&filed, &duplicates, &review, &blocked); err != nil {
		return err
	}
	moves := "/history?event=action_result&from=" + n.Format(time.DateOnly)
	b.Tiles = []tile{{"Need your decision", review, "/review", review > 0}, {"Filed today", filed, moves, false}, {"Duplicates today", duplicates, moves, false},
		{"Postponed", v.Waiting, "/history?event=file_deferred", false}, {"Blocked after errors", blocked, "/history?event=action_result", blocked > 0}}
	if dry { // nothing is filed: what would be
		would := count(db, `SELECT COUNT(*) FROM files f WHERE f.status = 'inbox' AND
			(SELECT json_extract(e.data, '$.decision') FROM events e WHERE e.file_id = f.file_id AND e.event = 'decision' ORDER BY e.seq DESC LIMIT 1) = 'file'`)
		b.Tiles[1] = tile{"Would be filed", would, "#h-recent", false}
		b.Tiles[2] = tile{"In the archive", count(db, `SELECT COUNT(*) FROM files WHERE status = 'archived'`), "/history?event=archive_added", false}
	}

	// The last result of each document; in dry run the same document may have been decided often.
	if err := each(db, `SELECT e.ts, json_extract(e.data, '$.op'), json_extract(e.data, '$.status'), COALESCE(json_extract(e.data, '$.dst.root'), ''),
			COALESCE(json_extract(e.data, '$.dst.path'), ''), COALESCE(f.original_name, ''), COALESCE(f.method, ''), COALESCE(e.file_id, '')
		FROM events e LEFT JOIN files f ON f.file_id = e.file_id
		WHERE e.seq IN (SELECT MAX(seq) FROM events WHERE event = 'action_result' AND json_extract(data, '$.status') IN ('ok', 'recovered_ok', 'dry_run', 'failed')
			GROUP BY file_id)
		ORDER BY e.seq DESC LIMIT 10`, func(rows *sql.Rows) error {
		var ts, op, status, root, path, name, method, id string
		if err := rows.Scan(&ts, &op, &status, &root, &path, &name, &method, &id); err != nil {
			return err
		}
		row := recentRow{When: localTime(ts, loc), Kind: actionText(op, status), Name: show(name)}
		if fileIDRE.MatchString(id) {
			row.FileID = id
		}
		switch op {
		case "file", "resolve":
			row.Target, row.Method = show(path), methodNames[method]
		case "to_duplicates":
			row.Target = show(root + "/" + path)
		}
		b.Recent = append(b.Recent, row)
		return nil
	}); err != nil {
		return err
	}

	var err error
	if b.Attention, err = loadAttention(db, v); err != nil {
		return err
	}

	if err := each(db, `SELECT ts, data FROM events WHERE event = 'run_finished' ORDER BY seq DESC LIMIT 1`, func(rows *sql.Rows) error {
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
		b.LastRun = &lastRun{When: localTime(ts, loc), Took: fmt.Sprintf("%.1f s", float64(d.DurationMS)/1000), Counts: runText(d.Counts)}
		return nil
	}); err != nil {
		return err
	}

	if err := each(db, `SELECT r.id, f.original_name, r.reason, r.created_at FROM review_items r JOIN files f ON f.file_id = r.file_id
		WHERE r.status = 'open' AND `+listedItem+` ORDER BY r.created_seq LIMIT 5`, func(rows *sql.Rows) error {
		var id, name, reason, created string
		if err := rows.Scan(&id, &name, &reason, &created); err != nil {
			return err
		}
		b.Oldest = append(b.Oldest, oldestRow{ID: id, Name: show(name), Reason: shortReason(reason), Age: age(created, now)})
		return nil
	}, dry); err != nil {
		return err
	}

	var seq, hash string
	if err := db.QueryRow(`SELECT COALESCE((SELECT value FROM meta WHERE key = 'last_seq'), '0'), COALESCE((SELECT value FROM meta WHERE key = 'last_hash'), '')`).
		Scan(&seq, &hash); err != nil {
		return err
	}
	b.Health = healthRows(v, seq, hash)
	return nil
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

var methodNames = map[string]string{"rule": "rule", "archive": "like the last one", "user": "you", "llm": "language model", "llm_auto": "language model", "imported": "imported"}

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
	"config_rejected":       {"The changed configuration is not valid; the previous one stays active", "/config"},
	"config_tamper":         {"The policy file is writable for TidySafe", "/config"},
	"archive_unavailable":   {"The archive is not available", ""},
	"disk_low":              {"The disk is almost full", ""},
	"llm_unavailable":       {"The language model is not available", ""},
	"egress_open":           {"The firewall for TidySafe is not active; run the installer on the Mac again", ""},
	"file_blocked":          {"Files are blocked after repeated errors", "/history?event=action_result"},
	"review_open":           {"Documents are waiting for your review", "/review"},
	"deferred":              {"Documents have been waiting for more than an hour", "/history?event=file_deferred"},
	"ingest_stale":          {"The upload agent does not answer; is somebody logged in at the Mac?", ""},
	"icloud_not_downloaded": {"Uploads are not downloaded by iCloud yet", "/history?event=ingest_deferred"},
	"ingest_failed":         {"Uploads could not be taken over", "/history?event=ingest_result"},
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
			row.State, row.Label, row.Text = "unknown", "not checked yet", ""
		case !h.OK:
			row.State, row.Label, row.Text = "bad", "problem", h.Detail
		}
		out = append(out, row)
	}
	j := healthRow{Name: "Journal", State: "ok", Label: "OK",
		Text: fmt.Sprintf("seq %s · %s · checked at start, %s", seq, short(hash), v.Started.In(v.Policy.Location).Format(timeFormat))}
	if !v.IndexOK {
		j.State, j.Label, j.Text = "bad", "problem", "the index does not match the journal"
	}
	return append(out, j)
}

// short is the beginning of a hash or digest.
func short(h string) string {
	h = strings.TrimPrefix(h, "sha256:")
	return h[:min(len(h), 12)]
}

const timeFormat = "Mon 2 Jan 15:04"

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
