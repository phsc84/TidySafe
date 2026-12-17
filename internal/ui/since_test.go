package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/secrets"
)

func (f *fakeBackend) MarkSeen(_ context.Context, to int64, actor string) error {
	f.calls = append(f.calls, call{action: "seen", version: to, actor: actor})
	return f.err
}

func (f *fakeBackend) AnchorAt(seq int64) (int64, string, string, error) {
	if seq > 500 {
		return 0, "", "", pipeline.ErrNoRecord
	}
	if seq == 0 {
		seq = 500
	}
	return seq, fmt.Sprintf("hash%d", seq), "2026-12-07T09:00:00.000Z", nil
}

func (u *testUI) meta(key, value string) {
	u.exec(`INSERT INTO meta(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
}

// "Since your last visit" (§19.4).
func TestSince(t *testing.T) {
	u := newReviewUI(t)
	u.backend.view.Policy.UI.Since.MaxRows = 500
	u.meta("last_seen_seq", "100")
	u.meta("last_seen_at", "2026-12-06T18:40:00.000Z")
	u.event(90, "2026-12-06T10:00:00.000Z", "action_result", fileC, `{"op":"file","status":"ok","dst":{"root":"archive_root","path":"alt.pdf"}}`)
	u.event(101, "2026-12-06T22:30:00.000Z", "ingest_result", fileA, `{"status":"ok","dst_name":"scan.pdf"}`)
	u.event(102, "2026-12-07T08:00:00.000Z", "action_result", fileA, `{"op":"file","status":"ok","dst":{"root":"archive_root","path":"Rechnungen/LI78 9999 9000 0001 2345 6.pdf"}}`)
	u.event(103, "2026-12-07T08:01:00.000Z", "action_result", fileB, `{"op":"to_review","status":"ok","dst":{"root":"review","path":"x.pdf"}}`)
	u.event(104, "2026-12-07T08:01:00.000Z", "review_created", fileB, `{"review_id":"rv-000002","reason":"no_date"}`)
	u.event(105, "2026-12-07T08:02:00.000Z", "rule_created", "", `{"rule_id":"r-0009"}`)
	u.event(106, "2026-12-07T08:03:00.000Z", "attention_changed", "", `{"kind":"disk_low","active":true}`)
	u.meta("last_seq", "106")
	u.meta("last_hash", "abc123")
	u.exec(`INSERT INTO attention(kind, severity, since, seq) VALUES ('review_open', 'info', '2026-12-07T08:01:00.000Z', 1)`)
	u.backend.view.Counts = map[string]int{"review_open": 3}

	w := u.page("/since")
	body, plain := w.Body.String(), text(w)
	for _, want := range []string{"What happened after Sun 6 Dec 19:40.", "info Documents are waiting for your review: 3 since Mon 7 Dec 09:01", "1 Filed 1 Sent to review 0 Decided by you 1 Uploaded 0 Duplicates 0 Errors",
		"7 Dec, 09:02 rule r-0009 created", "Today 09:01 &lt;i&gt;brief&lt;/i&gt;.pdf in review as rv-000002", "09:00 scan LI78 •••• 3456.pdf filed → Rechnungen/LI78 •••• 3456.pdf TidySafe",
		"Yesterday 23:30 scan LI78", "Events 100 to 106 · abc123", "Since 3 "} {
		if w.Code != 200 || !strings.Contains(plain, want) {
			t.Errorf("since lacks %q (%d)", want, w.Code)
		}
	}
	for _, no := range []string{"alt.pdf", "sent to review", "disk", "0001 2345"} {
		if strings.Contains(plain, no) {
			t.Errorf("since shows %q", no)
		}
	}
	if !strings.Contains(body, `name="to_seq" value="106"`) || strings.Contains(body, "style=") || !strings.Contains(body, `http-equiv="refresh"`) {
		t.Error("form, inline style or refresh")
	}
	if t.Failed() {
		t.Log(plain)
	}

	// Mark as seen: what the page showed; also while halted.
	u.backend.view.KillSwitch = true
	if path, body := u.shownFlash(u.submit("/since/seen", url.Values{"to_seq": {"106"}})); path != "/since" || !strings.Contains(body, "Marked as seen.") {
		t.Error("mark as seen")
	}
	if c := u.backend.calls[len(u.backend.calls)-1]; c.action != "seen" || c.version != 106 || c.actor != "ui:admin" {
		t.Errorf("%+v", c)
	}
	u.backend.view.KillSwitch = false
	u.meta("last_seen_seq", "106")
	if s := text(u.page("/since")); !strings.Contains(s, "Nothing new since then.") || strings.Contains(s, "Mark as seen") || strings.Contains(s, "Since 3") {
		t.Errorf("nothing new: %s", s)
	}
}

// Many files found in the archive are only counted; in dry run the last decision of a document counts.
func TestSinceDryRun(t *testing.T) {
	u := newReviewUI(t)
	p := u.backend.view.Policy
	p.Runtime.Mode, p.UI.Since.MaxRows = config.ModeDryRun, 2
	for i := range 30 {
		u.event(200+i, "2026-12-07T08:00:00.000Z", "archive_added", fileC, `{"trigger":"archive_sync","to":{"root":"archive_root","path":"x.pdf"}}`)
	}
	u.event(300, "2026-12-07T08:01:00.000Z", "decision", fileA, `{"decision":"review","reason":"no_date","mode":"dry_run"}`)
	u.event(301, "2026-12-07T08:02:00.000Z", "decision", fileA, `{"decision":"file","reason":"rule_match","mode":"dry_run"}`)
	u.event(302, "2026-12-07T08:03:00.000Z", "decision", fileB, `{"decision":"review","reason":"payment_open","mode":"dry_run"}`)
	u.event(303, "2026-12-07T08:04:00.000Z", "decision", fileD, `{"decision":"review","reason":"no_rule","mode":"dry_run"}`)
	u.meta("last_seq", "303")
	s := text(u.page("/since"))
	for _, want := range []string{"30 files were found in the archive for the first time", "1 Would be filed 2 Would need you", "neu.pdf would need you (Unknown sender)", "brief&lt;/i&gt;.pdf would need you (Payment open)", "Page 1/2", "Nothing is moved or renamed."} {
		if !strings.Contains(s, want) {
			t.Errorf("lacks %q: %s", want, s)
		}
	}
	w := u.page("/since?page=2&to=303")
	if s := text(w); !strings.Contains(s, "would be filed") || strings.Contains(s, "No date") || strings.Contains(w.Body.String(), "refresh") {
		t.Errorf("second page: %s", s)
	}
}

func TestAnchor(t *testing.T) {
	u := newTestUI(t)
	get := func(path string) (int, string) {
		w := u.do("GET", path, "", "", nil) // no login
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	if c, b := get("/anchor"); c != 200 || b != `{"hash":"hash500","seq":500,"ts":"2026-12-07T09:00:00.000Z"}` {
		t.Errorf("%d %s", c, b)
	}
	if c, b := get("/anchor?seq=7"); c != 200 || !strings.Contains(b, `"hash7"`) {
		t.Errorf("%d %s", c, b)
	}
	for path, want := range map[string]int{"/anchor?seq=501": 404, "/anchor?seq=0": 400, "/anchor?seq=x": 400} {
		if c, _ := get(path); c != want {
			t.Errorf("%s: %d", path, c)
		}
	}
	for range 5 {
		get("/anchor")
	}
	if c, _ := get("/anchor"); c != 429 {
		t.Errorf("limit: %d", c)
	}
	u.clk.Advance(time.Minute)
	if c, _ := get("/anchor"); c != 200 {
		t.Errorf("after a minute: %d", c)
	}
}

func TestSummary(t *testing.T) {
	u := newReviewUI(t)
	const token = secrets.TokenPrefix + "test-token-0123456789"
	p := u.backend.view.Policy
	p.UI.API = config.API{Enabled: true, RateLimitPerHour: 5}
	p.Runtime.Mode = config.ModeLive
	u.stored.APITokenBcrypt = hash(t, token)
	for i, d := range []string{`{"op":"file","status":"ok"}`, `{"op":"resolve","status":"ok"}`, `{"op":"to_duplicates","status":"recovered_ok"}`, `{"op":"file","status":"failed"}`, `{"op":"to_review","status":"ok"}`} {
		u.event(400+i, "2026-12-07T08:00:00.000Z", "action_result", []string{fileA, fileB, fileC, fileA, fileB}[i], d)
	}
	u.event(405, "2026-12-07T08:00:00.000Z", "review_created", fileB, `{}`)
	u.event(406, "2026-12-07T08:00:00.000Z", "action_result", fileB, `{"op":"file","status":"ok"}`) // archive match
	u.exec(`INSERT INTO attention(kind, severity, since, seq) VALUES ('review_open', 'info', '2026-12-07T08:01:00.000Z', 1)`)
	u.backend.view.Counts = map[string]int{"review_open": 2}
	get := func(q, auth string) (int, map[string]any, string) {
		w := u.do("GET", "/api/summary"+q, "", "", nil, "Authorization", auth)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m, w.Body.String()
	}
	c, m, raw := get("?after=399", "Bearer "+token)
	if want := "map[duplicate:1 errors:1 filed_archive:1 filed_llm:0 filed_rule:1 filed_user:1 ingested:0 review:1 rules_created:0]"; c != 200 || fmt.Sprint(m["counts"]) != want || m["tail_seq"] != 406.0 || m["mode"] != "live" || m["version"] != "v-test" {
		t.Errorf("%d %s", c, raw)
	}
	if fmt.Sprint(m["attention"]) != "[map[count:2 kind:review_open severity:info since:2026-12-07T08:01:00.000Z]]" {
		t.Errorf("attention: %v", m["attention"])
	}
	for _, no := range []string{"brief", "scan", "Muster", "rechnung", "LI78", ".pdf"} { // nothing of a document
		if strings.Contains(raw, no) {
			t.Errorf("the summary contains %q", no)
		}
	}
	if c, m, _ := get("", "Bearer "+token); c != 200 || m["after"] != 406.0 || strings.Contains(fmt.Sprint(m["counts"]), ":1") {
		t.Errorf("first call: %d %v", c, m)
	}
	for q, want := range map[string]int{"?after=407": 400, "?after=x": 400, "?after=-1": 400} {
		if c, _, _ := get(q, "Bearer "+token); c != want {
			t.Errorf("%s: %d", q, c)
		}
	}
	if c, _, _ := get("", "Bearer "+token); c != http.StatusTooManyRequests {
		t.Errorf("limit: %d", c)
	}
	// The token opens nothing else, and the UI password is no token.
	for _, auth := range []string{"", "Bearer ", "Bearer ts_wrong", "Basic YWRtaW46eA=="} {
		if c, _, b := get("", auth); c != 401 || b != "" {
			t.Errorf("%q: %d %q", auth, c, b)
		}
	}
	if w := u.page("/api/summary"); w.Code != 401 {
		t.Errorf("UI password: %d", w.Code)
	}
	if w := u.do("GET", "/", "", "", nil, "Authorization", "Bearer "+token); w.Code != 401 {
		t.Errorf("token on a page: %d", w.Code)
	}
	p.UI.API.Enabled = false
	if c, _, _ := get("", "Bearer "+token); c != 404 {
		t.Errorf("switched off: %d", c)
	}
}

func TestManifest(t *testing.T) {
	u := newTestUI(t)
	w := u.do("GET", "/manifest.webmanifest", "", "", nil)
	var m struct {
		Start string `json:"start_url"`
		Icons []struct{ Src string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil || w.Header().Get("Content-Type") != "application/manifest+json" || m.Start != "/since" || len(m.Icons) != 1 {
		t.Fatalf("%v %s", err, w.Body)
	}
	if w := u.do("GET", m.Icons[0].Src, "", "", nil); w.Code != 200 || w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("icon: %d %v", w.Code, w.Header())
	}
}
