package ui

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/secrets"
)

// The tests run on the PC, too: the daemon is replaced by a snapshot and a hand-filled index.

const testPassword = "correct horse battery"

type fakeBackend struct {
	view pipeline.View
	db   *sql.DB

	// Review and documents (review_test.go).
	texts     map[string]string
	document  string
	calls     []call
	bulk      pipeline.BulkResult
	confirmed pipeline.ConfirmResult
	rules     []ruleCall
	draft     pipeline.RuleDraft
	saved     pipeline.RulesSaved
	saveErr   error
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
	t       *testing.T
	backend *fakeBackend
	clk     *clock.Fake
	stored  *secrets.File
	slept   int
}

func hash(t *testing.T, pw string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost) // fast; the cost is checked by secrets.Load
	if err != nil {
		t.Fatal(err)
	}
	return string(h)
}

func newTestUI(t *testing.T) *testUI {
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
	p.UI = config.UI{Username: "admin", MaskSensitive: true, Since: config.Since{RefreshSeconds: 60}}
	p.Runtime.Mode = config.ModeLive
	p.Classification.LLM.Model = "gemma4:12b"
	u := &testUI{t: t, clk: clk, stored: &secrets.File{UIPasswordBcrypt: hash(t, testPassword)},
		backend: &fakeBackend{db: ix.DB(), view: pipeline.View{Policy: p, IndexOK: true, Started: clk.Now()}}}
	u.Server, err = New(Options{Backend: u.backend, Bind: "127.0.0.1:8484", Version: "v-test", Policy: "/usr/local/etc/tidysafe/policy.yaml", Clock: clk,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Secrets: func() (*secrets.File, error) { return u.stored, nil }})
	if err != nil {
		t.Fatal(err)
	}
	u.auth.sleep = func(context.Context, time.Duration) error { u.slept++; return nil }
	u.token.sleep = u.auth.sleep
	return u
}

func (u *testUI) exec(q string, args ...any) {
	u.t.Helper()
	if _, err := u.backend.db.Exec(q, args...); err != nil {
		u.t.Fatal(err)
	}
}

// do sends a request; user "" sends no credentials.
func (u *testUI) do(method, path, user, pw string, form url.Values, hdr ...string) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	r := httptest.NewRequest(method, path, body)
	r.Host = "127.0.0.1:8484"
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if user != "" {
		r.SetBasicAuth(user, pw)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	u.Handler().ServeHTTP(w, r)
	return w
}

func (u *testUI) page(path string) *httptest.ResponseRecorder {
	return u.do("GET", path, "admin", testPassword, nil)
}

func TestAuthRequired(t *testing.T) {
	u := newTestUI(t)
	for _, path := range []string{"/", "/since", "/review", "/history", "/rules", "/settings", "/nothing"} {
		w := u.do("GET", path, "", "", nil)
		if w.Code != 401 || !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "Basic ") || strings.Contains(w.Body.String(), "nav") {
			t.Errorf("%s without login: %d", path, w.Code)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: a refusal may be cached", path)
		}
	}
	for _, c := range [][2]string{{"admin", "wrong"}, {"other", testPassword}, {"admin", ""}} {
		if w := u.do("GET", "/", c[0], c[1], nil); w.Code != 401 {
			t.Errorf("%v: %d", c, w.Code)
		}
	}
	// The API token is no UI login (§18.3).
	if w := u.do("GET", "/", "", "", nil, "Authorization", "Bearer ts_x"); w.Code != 401 {
		t.Errorf("bearer token on a page: %d", w.Code)
	}
	if w := u.page("/"); w.Code != 200 {
		t.Errorf("login: %d", w.Code)
	}
	if w := u.page("/nothing"); w.Code != 404 {
		t.Errorf("unknown page: %d", w.Code)
	}
	if w := u.do("GET", "/healthz", "", "", nil); w.Code != 200 || w.Body.String() != "ok\n" {
		t.Errorf("healthz: %d %q", w.Code, w.Body)
	}
}

func TestAuthCacheAndDelay(t *testing.T) {
	u := newTestUI(t)
	ctx := context.Background()
	try := func(pw string) bool {
		t.Helper()
		ok, err := u.auth.check(ctx, "admin", "admin", pw)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !try(testPassword) || len(u.auth.known) != 1 {
		t.Fatal("correct password not remembered")
	}
	for i := range 5 {
		if try("wrong password") || u.slept != 0 {
			t.Fatalf("attempt %d: accepted or delayed (%d)", i+1, u.slept)
		}
	}
	if try("wrong password") || u.slept != 1 {
		t.Errorf("sixth attempt: %d delays, want 1", u.slept)
	}
	if !try(testPassword) || u.slept != 1 {
		t.Error("a remembered login must not be delayed by someone else's failures")
	}
	u.clk.Advance(5*time.Minute + time.Second)
	if try("wrong password") || u.slept != 1 {
		t.Error("still delayed after 5 minutes")
	}
	u.clk.Advance(5 * time.Minute)
	if !try(testPassword) || len(u.auth.known) != 1 {
		t.Error("login after the cache ended")
	}
	// A new password replaces the old one at once, also in the cache.
	u.stored = &secrets.File{UIPasswordBcrypt: hash(t, "another long password")}
	if try(testPassword) || !try("another long password") {
		t.Error("password change not effective")
	}
	// Nothing gets in when the password file cannot be read.
	u.auth.load = func() (*secrets.File, error) { return nil, secrets.ErrInsecure }
	if ok, err := u.auth.check(ctx, "admin", "admin", "another long password"); ok || !errors.Is(err, secrets.ErrInsecure) {
		t.Errorf("unreadable secrets: %v %v", ok, err)
	}
	if w := u.do("GET", "/", "admin", "another long password", nil); w.Code != 500 {
		t.Errorf("unreadable secrets: %d", w.Code)
	}
}

func TestPost(t *testing.T) {
	u := newTestUI(t)
	calls := 0
	act := func(w http.ResponseWriter, r *http.Request, user string) {
		calls++
		u.redirect(w, r, "/", "Done <b>now</b>.")
	}
	u.post("/test/move", false, act)
	u.post("/test/seen", true, act)
	token := func(path string, day time.Time) url.Values {
		return url.Values{"csrf": {u.csrfToken("admin", path, day)}}
	}
	now := u.clk.Now()
	good := token("/test/move", now)
	for _, c := range []struct {
		name, path, pw string
		form           url.Values
		hdr            []string
		want           int
	}{
		{"no login", "/test/move", "wrong", good, nil, 401},
		{"no token", "/test/move", testPassword, url.Values{}, nil, 403},
		{"token of another form", "/test/move", testPassword, token("/test/seen", now), nil, 403},
		{"token of another day", "/test/move", testPassword, token("/test/move", now.AddDate(0, 0, -2)), nil, 403},
		{"token in the address", "/test/move?csrf=" + good.Get("csrf"), testPassword, url.Values{}, nil, 403},
		{"foreign site", "/test/move", testPassword, good, []string{"Sec-Fetch-Site", "cross-site"}, 403},
		{"foreign origin", "/test/move", testPassword, good, []string{"Origin", "http://evil.example.com"}, 403},
		{"too large", "/test/move", testPassword, url.Values{"x": {strings.Repeat("x", maxFormBytes)}}, nil, 400},
	} {
		if w := u.do("POST", c.path, "admin", c.pw, c.form, c.hdr...); w.Code != c.want || calls != 0 {
			t.Errorf("%s: %d, want %d (%d calls)", c.name, w.Code, c.want, calls)
		}
	}
	if w := u.do("GET", "/test/move", "admin", testPassword, nil); w.Code == 200 || calls != 0 {
		t.Errorf("GET on a form action: %d", w.Code)
	}

	// Halted or kill switch: 423, except for actions that move nothing (§18.4).
	for _, stop := range []func(*pipeline.View){
		func(v *pipeline.View) { v.Halted = &pipeline.HaltState{Reason: "circuit_breaker"} },
		func(v *pipeline.View) { v.KillSwitch = true },
	} {
		running := u.backend.view
		stop(&u.backend.view)
		calls = 0
		if w := u.do("POST", "/test/move", "admin", testPassword, good); w.Code != 423 || calls != 0 {
			t.Errorf("stopped: %d", w.Code)
		}
		if w := u.do("POST", "/test/seen", "admin", testPassword, token("/test/seen", now)); w.Code != 303 || calls != 1 {
			t.Errorf("stopped, harmless action: %d", w.Code)
		}
		u.backend.view = running
	}

	// Post/Redirect/Get with the message shown once, escaped.
	w := u.do("POST", "/test/move", "admin", testPassword, token("/test/move", now.AddDate(0, 0, -1)), "Sec-Fetch-Site", "same-origin")
	if w.Code != 303 || w.Header().Get("Location") != "/" {
		t.Fatalf("post: %d %s", w.Code, w.Header().Get("Location"))
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Errorf("flash cookie: %+v", c)
	}
	w = u.do("GET", "/", "admin", testPassword, nil, "Cookie", c.Name+"="+c.Value)
	if !strings.Contains(w.Body.String(), "Done &lt;b&gt;now&lt;/b&gt;.") || w.Result().Cookies()[0].MaxAge >= 0 {
		t.Error("message not shown, not escaped or not removed")
	}
	forged := "x" + c.Value
	if w := u.do("GET", "/", "admin", testPassword, nil, "Cookie", c.Name+"="+forged); strings.Contains(w.Body.String(), `class="flash"`) {
		t.Error("forged message shown")
	}
	u.clk.Advance(2 * time.Minute)
	if w := u.do("GET", "/", "admin", testPassword, nil, "Cookie", c.Name+"="+c.Value); strings.Contains(w.Body.String(), `class="flash"`) {
		t.Error("old message shown")
	}
}

func TestShell(t *testing.T) {
	u := newTestUI(t)
	body := u.page("/").Body.String()
	for _, want := range []string{`<a class="nav-item" href="/" accesskey="1" title="Alt+1" aria-current="page">`, `accesskey="2"`, `accesskey="4"`,
		`class="badge live" href="/settings#mode" title="Clear documents`, ">LIVE<", "admin", "v-test", `http-equiv="refresh" content="60"`,
		`<html lang="en" translate="no">`, `<meta name="google" content="notranslate">`} { // C75
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	if strings.Contains(body, `class="banner"`) || strings.Contains(body, "nav-count") || strings.Contains(body, "<script>") || strings.Contains(body, "style=") {
		t.Error("banner or counters without a reason, or inline code the CSP blocks")
	}
	// The style sheet is served under its hashed name, cacheable, without login.
	css := regexp.MustCompile(`/static/app\.[0-9a-f]{8}\.css`).FindString(body)
	w := u.do("GET", css, "", "", nil)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("%s: %d %v", css, w.Code, w.Header())
	}
	for _, p := range []string{"/static/app.css", "/static/..%2fserver.go", "/static/"} {
		if w := u.do("GET", p, "", "", nil); w.Code == 200 || strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s: %d", p, w.Code)
		}
	}

	u.backend.view.Policy.Runtime.Mode = config.ModeDryRun
	u.backend.view.Halted = &pipeline.HaltState{Reason: "circuit_breaker", Since: "2026-12-07T09:52:00.000Z"}
	body = u.page("/").Body.String()
	for _, want := range []string{"Halted since 2026-12-07 10:52.", `title="circuit_breaker"`, "Several documents in a row could not be processed. Resume on the Mac", "tidysafe resume", "DRY RUN"} {
		if !strings.Contains(body, want) {
			t.Errorf("halted page lacks %q", want)
		}
	}
	u.backend.view.Halted, u.backend.view.KillSwitch = nil, true
	if body = u.page("/").Body.String(); !strings.Contains(body, "The kill switch is on.") {
		t.Error("no banner for the kill switch")
	}
	// While the index is rebuilt the page says so.
	u.backend.db = nil
	if w := u.page("/"); w.Code != 503 || !strings.Contains(w.Body.String(), "index is not available") {
		t.Errorf("without an index: %d", w.Code)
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

var tags = regexp.MustCompile(`<[^>]*>`)

func TestDashboard(t *testing.T) {
	u := newTestUI(t)
	u.fillDashboard()
	u.meta("last_seq", "6")
	w := u.page("/")
	if w.Code != 200 {
		t.Fatalf("dashboard: %d\n%s", w.Code, w.Body)
	}
	raw := w.Body.String()
	text := strings.Join(strings.Fields(tags.ReplaceAllString(raw, " ")), " ")
	for _, want := range []string{
		"critical The changed configuration is not valid; the previous one stays active (policy) since 2026-12-07 10:00 Open warning The language model",
		"Waiting for you 1 Original name To check Folder File name Please add Age brief.pdf Unknown sender ‹category› ‹category› . category 3 days",
		"New since your last visit Time Original name Result Sender Folder File name 2026-12-07 09:02 brief.pdf Filed", "Events 4 to 6",
		"Dashboard 1 1 ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("dashboard lacks %q", want)
		}
	}
	for _, gone := range []string{"Need your decision", "Filed today", "Recent documents", "Last check of the inbox", "Journal OK"} { // the tiles of before C103
		if strings.Contains(text, gone) {
			t.Errorf("dashboard still shows %q", gone)
		}
	}
	if strings.Count(text, "brief.pdf") != 2 { // waiting, and new: once in each
		t.Error("a document is listed more than once in a section")
	}
	if t.Failed() {
		t.Log(text)
	}
	// From the start of the journal: the filed document, its IBAN masked unless revealed.
	u.exec(`UPDATE meta SET value = '0' WHERE key = 'last_seen_seq'`)
	u.backend.view.Policy.UI.Since.MaxRows = 500
	if raw := u.page("/").Body.String(); !strings.Contains(raw, "scan LI78 •••• 3456.pdf") || strings.Contains(raw, "0001 2345 6") {
		t.Errorf("IBAN not masked: %s", tags.ReplaceAllString(raw, " "))
	}
	if !strings.Contains(u.page("/?reveal=1").Body.String(), "LI78 9999 9000 0001 2345 6") {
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
