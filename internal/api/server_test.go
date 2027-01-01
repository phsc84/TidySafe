package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/secrets"
	"github.com/phsc84/tidysafe/internal/wire"
)

// The tests run on the PC, too: the daemon is replaced by a snapshot and a hand-filled index.

type fakeBackend struct {
	noUploads bool // ingest is switched off
	emptied   pipeline.EmptyResult
	view      pipeline.View
	db        *sql.DB

	// Review and documents (review_test.go).
	texts     map[string]string
	words     map[string][][]extract.Word
	document  string
	calls     []call
	bulk      pipeline.BulkResult
	confirmed pipeline.ConfirmResult
	rules     []ruleCall
	draft     pipeline.RuleDraft
	target    string // where FileItem files
	err       error
}

func (f *fakeBackend) View() pipeline.View { return f.view }
func (f *fakeBackend) Read(fn func(*sql.DB) error) error {
	if f.db == nil {
		return pipeline.ErrNoIndex
	}
	return fn(f.db)
}

type testUI struct {
	*Server
	t       testing.TB
	backend *fakeBackend
	clk     *clock.Fake
	stored  *secrets.File
	slept   int
}

// pcToken is an entry of secrets.yaml.
func pcToken(name, token string) secrets.PCToken {
	sum := sha256.Sum256([]byte(token))
	return secrets.PCToken{Name: name, SHA256: hex.EncodeToString(sum[:]), Created: "2026-12-01T08:00:00Z"}
}

func newTestUI(t *testing.T) *testUI { t.Helper(); return newUI(t) }

func newUI(t testing.TB) *testUI {
	t.Helper()
	ix, err := index.Open(filepath.Join(t.TempDir(), "tidysafe.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ix.Close() })
	loc, err := time.LoadLocation("Europe/Zurich")
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC))
	p := &config.Policy{Location: loc}
	p.UI = config.UI{MaskSensitive: true, Since: config.Since{RefreshSeconds: 60}}
	p.Runtime.Mode = config.ModeLive
	p.Extraction.DateWindow = config.DateWindow{PastYears: 20, FutureDays: 60}
	p.Classification.LLM.Model = "gemma4:12b"
	u := &testUI{t: t, clk: clk, stored: &secrets.File{PCTokens: []secrets.PCToken{pcToken("TEST-PC", testToken)}},
		backend: &fakeBackend{db: ix.DB(), view: pipeline.View{Policy: p, IndexOK: true, Started: clk.Now()}}}
	u.Server, err = New(Options{Backend: u.backend, Bind: "127.0.0.1:8484", Version: "v-test", Policy: "/usr/local/etc/tidysafe/policy.yaml", Clock: clk,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Secrets: func() (*secrets.File, error) { return u.stored, nil }})
	if err != nil {
		t.Fatal(err)
	}
	u.tokens.sleep = func(context.Context, time.Duration) error { u.slept++; return nil }
	return u
}

func (u *testUI) exec(q string, args ...any) {
	u.t.Helper()
	if _, err := u.backend.db.Exec(q, args...); err != nil {
		u.t.Fatal(err)
	}
}

// flat is the page at an address as one text: every string and number of the answer, in order.
func (u *testUI) flat(path string) string {
	u.t.Helper()
	w := u.v1("GET", path, nil)
	var e struct {
		Page json.RawMessage `json:"page"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &e); w.Code != 200 || err != nil {
		u.t.Fatalf("%s: %d %v %s", path, w.Code, err, w.Body)
	}
	var parts []string
	var walk func(d *json.Decoder)
	walk = func(d *json.Decoder) {
		switch v, _ := d.Token(); v := v.(type) {
		case json.Delim:
			for d.More() {
				if v == '{' {
					d.Token() // the name
				}
				walk(d)
			}
			d.Token()
		case string:
			if v != "" {
				parts = append(parts, v)
			}
		case json.Number:
			parts = append(parts, v.String())
		}
	}
	d := json.NewDecoder(bytes.NewReader(e.Page))
	d.UseNumber()
	walk(d)
	return strings.Join(parts, " ")
}

// get reads a page strictly.
func get[T any](u *testUI, path string) T {
	u.t.Helper()
	page, _ := pageOf[T](u.t, u.v1("GET", path, nil))
	return page
}

func (u *testUI) shellNow() wire.Shell {
	u.t.Helper()
	_, shell := pageOf[wire.Hello](u.t, u.v1("GET", "/v1/hello", nil))
	return shell
}

// Every paired PC has its own token; the name of the PC is the actor (I13). A removed one stops
// working at once.
func TestTokens(t *testing.T) {
	u := newReviewUI(t)
	const other = secrets.TokenPrefix + "other-token-0123456789"
	u.stored.PCTokens = append(u.stored.PCTokens, pcToken("LAPTOP", other))
	hello := func(token string) string {
		return func() string {
			p, _ := pageOf[wire.Hello](t, u.v1("GET", "/v1/hello", nil, "Authorization", "Bearer "+token))
			return p.PC
		}()
	}
	if a, b := hello(testToken), hello(other); a != "TEST-PC" || b != "LAPTOP" {
		t.Errorf("%q %q", a, b)
	}
	u.v1("POST", "/v1/seen", wire.Seen{ToSeq: 1}, "Authorization", "Bearer "+other)
	if c := u.backend.calls[0]; c.actor != "pc:LAPTOP" {
		t.Errorf("%+v", c)
	}
	u.stored = &secrets.File{PCTokens: u.stored.PCTokens[:1]}
	if w := u.v1("GET", "/v1/hello", nil, "Authorization", "Bearer "+other); w.Code != 401 || w.Body.Len() != 0 {
		t.Errorf("removed: %d %s", w.Code, w.Body)
	}
	u.stored = &secrets.File{}
	if w := u.v1("GET", "/v1/hello", nil); w.Code != 401 {
		t.Errorf("no PC paired: %d", w.Code)
	}
	u.tokens.load = func() (*secrets.File, error) { return nil, secrets.ErrInsecure }
	if w := u.v1("GET", "/v1/hello", nil); w.Code != 500 || w.Body.Len() != 0 {
		t.Errorf("unreadable secrets: %d %s", w.Code, w.Body)
	}
}

// Five wrong tokens in 5 minutes are answered at once, each further one waits; a right one never does.
func TestTokenDelay(t *testing.T) {
	u := newTestUI(t)
	try := func(token string) string {
		t.Helper()
		pc, err := u.tokens.check(context.Background(), token)
		if err != nil {
			t.Fatal(err)
		}
		return pc
	}
	for i := range 5 {
		if try("ts_wrong") != "" || u.slept != 0 {
			t.Fatalf("attempt %d: accepted or delayed (%d)", i+1, u.slept)
		}
	}
	if try("ts_wrong") != "" || u.slept != 1 {
		t.Errorf("sixth attempt: %d delays, want 1", u.slept)
	}
	if try(testToken) != "TEST-PC" || u.slept != 1 {
		t.Error("a right token was refused or delayed")
	}
	u.clk.Advance(5*time.Minute + time.Second)
	if try("ts_wrong") != "" || u.slept != 1 {
		t.Error("still delayed after 5 minutes")
	}
	u.tokens.load = func() (*secrets.File, error) { return nil, secrets.ErrInsecure }
	if pc, err := u.tokens.check(context.Background(), testToken); pc != "" || !errors.Is(err, secrets.ErrInsecure) {
		t.Errorf("unreadable secrets: %q %v", pc, err)
	}
}

// Nothing but /healthz answers without a token, and no address answers with a page for a browser.
func TestNoPages(t *testing.T) {
	u := newReviewUI(t)
	for _, path := range []string{"/", "/waiting/rv-000001", "/documents", "/documents/" + fileA, "/rules", "/settings", "/log", "/anchor", "/api/summary", "/static/app.css",
		"/manifest.webmanifest", "/v1/hello", "/v1/nothing"} {
		if w := u.v1("GET", path, nil, "Authorization", ""); w.Code != 401 || w.Body.Len() != 0 || w.Header().Get("WWW-Authenticate") != "" {
			t.Errorf("%s without a token: %d %s", path, w.Code, w.Body)
		}
		if w := u.v1("GET", path, nil); path != "/v1/hello" && w.Code != 404 || strings.Contains(w.Header().Get("Content-Type"), "html") {
			t.Errorf("%s: %d %v", path, w.Code, w.Header())
		}
	}
	if w := u.v1("GET", "/healthz", nil, "Authorization", ""); w.Code != 200 || w.Body.String() != "ok\n" {
		t.Errorf("healthz: %d %q", w.Code, w.Body)
	}
}

func TestShell(t *testing.T) {
	u := newTestUI(t)
	if s := u.shellNow(); s.Mode != "live" || !strings.HasPrefix(s.ModeText, "Clear documents") || s.Stopped != nil || s.Waiting != 0 || s.New != 0 || s.Version != "v-test" || s.Refresh != 60 {
		t.Errorf("%+v", s)
	}
	u.backend.view.Policy.Runtime.Mode = config.ModeDryRun
	u.backend.view.Halted = &pipeline.HaltState{Reason: "circuit_breaker", Since: "2026-12-07T09:52:00.000Z"}
	want := wire.Stop{Text: "Halted since 2026-12-07 10:52.", Code: "circuit_breaker",
		Why: "Several documents in a row could not be processed. Resume on the Mac with tidysafe resume."}
	if s := u.shellNow(); s.Mode != "dry_run" || s.Stopped == nil || *s.Stopped != want {
		t.Errorf("%+v %+v", s, s.Stopped)
	}
	u.backend.view.Halted, u.backend.view.KillSwitch = nil, true
	if s := u.shellNow(); s.Stopped == nil || s.Stopped.Text != "The kill switch is on." {
		t.Errorf("%+v", s)
	}
}

func (u *testUI) event(seq int, ts, event, fileID, data string) {
	u.exec(`INSERT INTO events(seq, ts, run_id, event, actor, file_id, data, notable) VALUES (?, ?, 'run-1', ?, 'daemon', ?, ?, 1)`, seq, ts, event, fileID, data)
}

// fillDashboard has one move per op, yesterday's and today's, in the timezone of the policy.
func (u *testUI) fillDashboard() {
	for id, name := range map[string]string{"a": "scan LI78 9999 9000 0001 2345 6.pdf", "b": "brief.pdf", "c": "<b>x</b>.pdf"} {
		u.exec(`INSERT INTO files(file_id, first_seen, original_name, status, method, last_seq) VALUES (?, '', ?, 'archived', 'rule', 1)`, id, name)
	}
	u.exec(`INSERT INTO files(file_id, first_seen, original_name, status, last_seq) VALUES ('d', '', 'kaputt.pdf', 'blocked', 1)`)
	const result = `{"op":"%","status":"ok","dst":{"root":"archive_root","path":"Rechnungen/2026/a.pdf"}}`
	op := func(o string) string { return strings.Replace(result, "%", o, 1) }
	u.event(1, "2026-12-06T22:59:00.000Z", "action_result", "a", op("file")) // 23:59 yesterday in Zurich
	u.event(2, "2026-12-06T23:01:00.000Z", "action_result", "a", op("file")) // 00:01 today
	u.event(3, "2026-12-07T08:00:00.000Z", "action_result", "b", op("to_review"))
	u.event(4, "2026-12-07T08:01:00.000Z", "action_result", "c", strings.Replace(op("to_duplicates"), "archive_root", "duplicates", 1))
	u.event(5, "2026-12-07T08:02:00.000Z", "action_result", "b", strings.Replace(op("file"), `"ok"`, `"dry_run"`, 1))
	u.event(6, "2026-12-07T08:03:00.000Z", "run_finished", "", `{"duration_ms":6400,"counts":{"filed":1,"review":1,"duplicate":1}}`)
	u.exec(`INSERT INTO meta(key, value) VALUES ('last_seen_seq', '4') ON CONFLICT(key) DO UPDATE SET value = excluded.value`)
	u.exec(`INSERT INTO review_items(id, file_id, created_seq, created_at, reason, status, virtual) VALUES
		('rv-000001', 'b', 3, '2026-12-04T08:00:00.000Z', 'no_rule', 'open', 0), ('rv-000002', 'c', 4, '2026-12-07T08:00:00.000Z', 'no_date', 'open', 1)`)
	u.exec(`INSERT INTO attention(kind, severity, since, detail, seq) VALUES
		('llm_unavailable', 'warning', '2026-12-07T07:00:00.000Z', 'timeout', 1), ('config_rejected', 'critical', '2026-12-07T09:00:00.000Z', 'policy', 2)`)
	v := &u.backend.view
	v.Waiting, v.ModelDigest, v.DiskFreeMB = 2, "sha256:0123456789abcdef0123", 812*1024
	v.Health = map[string]pipeline.ComponentHealth{"llm": {Known: true, Detail: "timeout"}, "disk": {Known: true, OK: true}}
}

func TestDashboard(t *testing.T) {
	u := newTestUI(t)
	u.fillDashboard()
	u.meta("last_seq", "6")
	b := get[wire.Dashboard](u, "/v1/dashboard")
	if len(b.Attention) != 2 || b.Attention[0].Severity != "critical" || b.Attention[0].Text != "The changed configuration is not valid; the previous one stays active (policy)" ||
		b.Attention[0].Since != "2026-12-07 10:00" || b.Attention[0].To == nil || b.Attention[0].To.Page != wire.PageSettings || b.Attention[1].Severity != "warning" {
		t.Errorf("attention, the most important first: %+v", b.Attention)
	}
	if len(b.Waiting) != 1 || b.Waiting[0].Name != "brief.pdf" || b.Waiting[0].Reason != "Unknown sender" || b.Waiting[0].Place.Folder != "‹category›" ||
		b.Waiting[0].Age != "3 days" || strings.Join(b.Waiting[0].Open, ",") != "category" {
		t.Errorf("waiting: %+v", b.Waiting)
	}
	if len(b.New) != 1 || b.New[0].Name != "brief.pdf" || b.New[0].Time != "2026-12-07 09:02" || b.New[0].Result != "Filed" || b.From != 4 || b.To != 6 {
		t.Errorf("new: %+v", b)
	}
	if s := u.shellNow(); s.Waiting != 1 || s.New != 1 {
		t.Errorf("counts: %+v", s)
	}
	// From the start of the journal: the filed document, its IBAN masked unless revealed.
	u.exec(`UPDATE meta SET value = '0' WHERE key = 'last_seen_seq'`)
	u.backend.view.Policy.UI.Since.MaxRows = 500
	if s := u.flat("/v1/dashboard"); !strings.Contains(s, "scan LI78 •••• 3456.pdf") || strings.Contains(s, "0001 2345 6") {
		t.Errorf("IBAN not masked: %s", s)
	}
	if !strings.Contains(u.flat("/v1/dashboard?reveal=1"), "LI78 9999 9000 0001 2345 6") {
		t.Error("reveal=1 does not reveal")
	}
}

func TestServe(t *testing.T) {
	u := newTestUI(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- u.Serve(ctx, ln) }()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "GET /healthz HTTP/1.1\r\nHost: 127.0.0.1:8484\r\nConnection: close\r\n\r\n")
	if b, _ := io.ReadAll(c); !strings.HasPrefix(string(b), "HTTP/1.1 200") {
		t.Errorf("healthz: %q", b)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("stopped with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("server does not stop")
	}
}
