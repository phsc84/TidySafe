package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

func (f *fakeBackend) MarkSeen(_ context.Context, to int64, actor string) error {
	f.calls = append(f.calls, call{action: "seen", version: to, actor: actor})
	return f.err
}

func (f *fakeBackend) MarkLogSeen(_ context.Context, to int64, actor string) error {
	f.calls = append(f.calls, call{action: "log_seen", version: to, actor: actor})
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

// "New since your last visit" on the Dashboard (§19.4, C103): one row per document.
func TestNewSinceLastVisit(t *testing.T) {
	u := newReviewUI(t)
	p := u.backend.view.Policy
	p.UI.Since.MaxRows, p.UI.ArchiveShownAs = 500, `M:\Archiv`
	u.meta("last_seen_seq", "100")
	u.meta("last_seen_at", "2026-12-06T18:40:00.000Z")
	u.event(90, "2026-12-06T10:00:00.000Z", "action_result", fileD, `{"op":"file","status":"ok"}`) // before the cursor
	u.event(101, "2026-12-06T22:30:00.000Z", "ingest_result", fileA, `{"status":"ok","dst_name":"scan.pdf"}`)
	u.event(102, "2026-12-07T08:00:00.000Z", "action_result", fileC, `{"op":"file","status":"ok","dst":{"root":"archive_root","path":"Privat/Briefe/2026/2026-10-01_Anna_Brief.pdf"}}`)
	u.event(103, "2026-12-07T08:01:00.000Z", "action_result", fileB, `{"op":"to_review","status":"ok","dst":{"root":"review","path":"x.pdf"}}`)
	u.event(104, "2026-12-07T08:01:00.000Z", "review_created", fileB, `{"review_id":"rv-000002","reason":"no_date"}`)
	u.event(105, "2026-12-07T08:02:00.000Z", "rule_created", "", `{"rule_id":"r-0009"}`)
	u.event(106, "2026-12-07T08:03:00.000Z", "attention_changed", "", `{"kind":"disk_low","active":true}`)
	u.meta("last_seq", "106")
	u.meta("last_hash", "abc123")
	u.exec(`INSERT INTO attention(kind, severity, since, seq) VALUES ('review_open', 'info', '2026-12-07T08:01:00.000Z', 1)`)
	u.backend.view.Counts = map[string]int{"review_open": 3}

	b := get[wire.Dashboard](u, "/v1/dashboard")
	if len(b.Attention) != 1 || b.Attention[0].Text != "Documents are waiting for your review: 3" || b.Attention[0].Since != "2026-12-07 09:01" {
		t.Errorf("attention: %+v", b.Attention)
	}
	if b.Since != "2026-12-06 19:40" || b.From != 100 || b.To != 106 || b.Hash != "abc123" || b.Changes != 1 {
		t.Errorf("range: %+v", b)
	}
	var rows []string
	for _, r := range b.New {
		rows = append(rows, r.Time+" "+r.Name+" "+r.Result+" "+r.To.Page)
	}
	if got := strings.Join(rows, "; "); got != "2026-12-07 09:01 <i>brief</i>.pdf Waiting for you waiting; 2026-12-07 09:00 alt.pdf Filed document; 2026-12-06 23:30 scan LI78 •••• 3456.pdf Waiting for you waiting" {
		t.Errorf("new: %s", got)
	}
	if pl := b.New[1].Place; pl == nil || !pl.Exists || pl.Folder != `Privat\Briefe\2026` || pl.Full != `M:\Archiv\Privat\Briefe\2026\2026-10-01_Anna_Brief.pdf` || b.New[0].To.ID != "rv-000002" || b.New[1].To.ID != fileC {
		t.Errorf("place and target: %+v %+v", pl, b.New)
	}
	if s := u.shellNow(); s.Waiting != 2 || s.New != 3 {
		t.Errorf("counts: %+v", s)
	}
	u.meta("last_seen_seq", "106")
	if b = get[wire.Dashboard](u, "/v1/dashboard"); len(b.New) != 0 || b.Changes != 0 || b.From != 106 || u.shellNow().New != 0 {
		t.Errorf("nothing new: %+v", b)
	}
}

// A look at the Log takes its changes from the Dashboard and leaves the documents there (C243).
func TestLogSeen(t *testing.T) {
	u := newReviewUI(t)
	u.meta("last_seen_seq", "100")
	u.event(99, "2026-12-07T07:00:00.000Z", "rule_created", "", `{"rule_id":"r-0008"}`)
	u.event(101, "2026-12-07T08:00:00.000Z", "action_result", fileC, `{"op":"file","status":"ok"}`)
	u.event(102, "2026-12-07T08:01:00.000Z", "rule_created", "", `{"rule_id":"r-0009"}`)
	u.event(103, "2026-12-07T08:02:00.000Z", "attention_changed", "", `{"kind":"disk_low","active":true}`) // in the Log, but not announced
	u.event(104, "2026-12-07T08:03:00.000Z", "mode_changed", "", `{"from":"dry_run","to":"supervised"}`)
	u.meta("last_seq", "104")
	check := func(when, log string, changes int) {
		t.Helper()
		for _, q := range []string{"", "?category=health"} { // a filter does not hide that there is something new
			if got := fmt.Sprint(get[wire.Log](u, "/v1/log"+q).New); got != log {
				t.Errorf("%s%s: new in the log %s, want %s", when, q, got, log)
			}
		}
		if b := get[wire.Dashboard](u, "/v1/dashboard"); b.Changes != changes || len(b.New) != 1 || b.From != 100 {
			t.Errorf("%s: %d changes, %d documents from %d", when, b.Changes, len(b.New), b.From)
		}
	}
	check("before", "[102 104]", 2)
	u.meta("last_seen_log_seq", "102")
	check("one seen", "[104]", 1)
	u.meta("last_seen_log_seq", "104")
	check("all seen", "[]", 0)
	u.meta("last_seen_log_seq", "50") // Mark as seen came later
	check("an older look", "[102 104]", 2)

	n := len(u.backend.calls)
	w := u.v1("POST", "/v1/seen", wire.Seen{ToSeq: 104, Log: true})
	if done, _ := pageOf[wire.Done](t, w); done.Message != "" || len(u.backend.calls) != n+1 || u.backend.calls[n].action != "log_seen" || u.backend.calls[n].version != 104 {
		t.Errorf("%+v %+v", done, u.backend.calls[n:])
	}
}

// An upload is logged before its document is known: the Dashboard still comes, without it.
func TestNewUploadNotDetected(t *testing.T) {
	u := newReviewUI(t)
	u.event(101, "2026-12-07T08:00:00.000Z", "action_result", fileC, `{"op":"file","status":"ok"}`)
	u.event(102, "2026-12-07T08:01:00.000Z", "ingest_result", strings.Repeat("9", 64), `{"status":"ok","dst_name":"scan.pdf"}`)
	u.meta("last_seq", "102")
	b := get[wire.Dashboard](u, "/v1/dashboard")
	if len(b.New) != 1 || b.New[0].FileID != fileC || b.NewAt.Total != 1 || b.To != 102 || u.shellNow().New != 1 {
		t.Errorf("%+v", b)
	}
}

// An upload appears with its result, not while it is read; without a result, when the run ends (C225).
func TestNewWhileReading(t *testing.T) {
	u := newReviewUI(t)
	n := func() int {
		b := get[wire.Dashboard](u, "/v1/dashboard")
		if s := u.shellNow(); s.New != len(b.New) {
			t.Errorf("count %d, rows %d", s.New, len(b.New))
		}
		return len(b.New)
	}
	u.event(100, "2026-12-07T08:00:00.000Z", "run_finished", "", `{}`) // an earlier run
	u.event(101, "2026-12-07T08:00:00.000Z", "ingest_result", fileD, `{"status":"ok","dst_name":"neu.pdf"}`)
	u.event(102, "2026-12-07T08:00:01.000Z", "file_detected", fileD, `{"original_name":"neu.pdf"}`)
	u.meta("last_seq", "200")
	if n() != 0 {
		t.Error("shown while it is read")
	}
	u.event(103, "2026-12-07T08:00:20.000Z", "run_finished", "", `{}`)
	if n() != 1 {
		t.Error("not shown although the run has ended")
	}
	u.event(104, "2026-12-07T08:01:00.000Z", "file_detected", fileD, `{"original_name":"neu.pdf"}`)
	if n() != 0 {
		t.Error("shown while it is read again")
	}
	u.exec(`UPDATE files SET status = 'review' WHERE file_id = ?`, fileD)
	if n() != 1 {
		t.Error("not shown with its result")
	}
}

// Many files found in the archive are only counted; a document decided again in dry run is one row.
func TestNewDryRun(t *testing.T) {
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
	b := get[wire.Dashboard](u, "/v1/dashboard")
	if b.FoundInArchive != 30 || len(b.New) != 2 || b.New[0].Name != "neu.pdf" || b.New[0].Result != "In the inbox" || b.New[1].Result != "Waiting for you" || b.NewAt != (wire.Pages{Page: 1, Pages: 2, Total: 3}) {
		t.Errorf("%+v", b)
	}
	// A later page shows the same range as the first one.
	u.event(304, "2026-12-07T08:05:00.000Z", "decision", fileD, `{"decision":"review","reason":"no_rule","mode":"dry_run"}`)
	u.meta("last_seq", "304")
	if b = get[wire.Dashboard](u, "/v1/dashboard?page=2&to=303"); b.To != 303 || len(b.New) != 1 || b.New[0].Name != "scan LI78 •••• 3456.pdf" {
		t.Errorf("second page: %+v", b)
	}
}

func TestAnchor(t *testing.T) {
	u := newTestUI(t)
	for path, want := range map[string]wire.Anchor{"/v1/anchor": {API: wire.API, Seq: 500, Hash: "hash500", TS: "2026-12-07T09:00:00.000Z"},
		"/v1/anchor?seq=7": {API: wire.API, Seq: 7, Hash: "hash7", TS: "2026-12-07T09:00:00.000Z"}} {
		var got wire.Anchor
		if w := u.v1("GET", path, nil); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got != want {
			t.Errorf("%s: %+v", path, got)
		}
	}
	if w := u.v1("GET", "/v1/anchor", nil, "Authorization", ""); w.Code != 401 { // closes "Journal anchor" of the review of 2026-12-22
		t.Errorf("without a token: %d", w.Code)
	}
}

func TestSummary(t *testing.T) {
	u := newReviewUI(t)
	u.backend.view.Policy.Runtime.Mode = config.ModeLive
	for i, d := range []string{`{"op":"file","status":"ok"}`, `{"op":"resolve","status":"ok"}`, `{"op":"to_duplicates","status":"recovered_ok"}`, `{"op":"file","status":"failed"}`, `{"op":"to_review","status":"ok"}`} {
		u.event(400+i, "2026-12-07T08:00:00.000Z", "action_result", []string{fileA, fileB, fileC, fileA, fileB}[i], d)
	}
	u.event(405, "2026-12-07T08:00:00.000Z", "review_created", fileB, `{}`)
	u.event(406, "2026-12-07T08:00:00.000Z", "action_result", fileB, `{"op":"file","status":"ok"}`) // archive match
	u.exec(`INSERT INTO attention(kind, severity, since, seq) VALUES ('review_open', 'info', '2026-12-07T08:01:00.000Z', 1)`)
	u.backend.view.Counts = map[string]int{"review_open": 2}
	summary := func(q string) (wire.Summary, string) {
		t.Helper()
		var m wire.Summary
		w := u.v1("GET", "/v1/summary"+q, nil)
		if err := json.Unmarshal(w.Body.Bytes(), &m); w.Code != 200 || err != nil {
			t.Fatalf("%d %v", w.Code, err)
		}
		return m, w.Body.String()
	}
	m, raw := summary("?after=399")
	if want := (wire.Counts{Duplicate: 1, Errors: 1, FiledArchive: 1, FiledRule: 1, FiledUser: 1, Review: 1}); m.Counts != want || m.Tail != 406 || m.Mode != "live" || m.Version != "v-test" {
		t.Errorf("%+v", m)
	}
	if len(m.Attention) != 1 || m.Attention[0] != (wire.SummaryAttention{Kind: "review_open", Severity: "info", Count: 2, Since: "2026-12-07T08:01:00.000Z"}) {
		t.Errorf("attention: %v", m.Attention)
	}
	for _, no := range []string{"brief", "scan", "Muster", "rechnung", "LI78", ".pdf"} { // nothing of a document
		if strings.Contains(raw, no) {
			t.Errorf("the summary contains %q", no)
		}
	}
	if m, _ := summary(""); m.After != 406 || m.Counts != (wire.Counts{}) {
		t.Errorf("first call: %+v", m)
	}
	for _, q := range []string{"?after=407", "?after=x", "?after=-1"} {
		if w := u.v1("GET", "/v1/summary"+q, nil); w.Code != 400 {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
	for range 100 { // no limit per hour any more
		summary("")
	}
}
