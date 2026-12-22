package ui

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// call is one command the UI gave to the daemon.
type call struct {
	id, action, actor string
	v                 *pipeline.ResolveValues
	version           int64
	ids               []string
	versions          []int64
	confirm           pipeline.ConfirmValues
}

func (f *fakeBackend) Text(fileID string) string { return f.texts[fileID] }

func (f *fakeBackend) Preview(_ context.Context, fileID string, n int) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	if fileID != fileA || n > 2 {
		return nil, pipeline.ErrNoDocument
	}
	return []byte(fmt.Sprintf("png %d", n)), nil
}

func (f *fakeBackend) OpenDocument(fileID string) (*os.File, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	if fileID != fileA {
		return nil, "", pipeline.ErrNoDocument
	}
	file, err := os.Open(f.document)
	return file, `Rechnung "März".pdf`, err
}

func (f *fakeBackend) ResolveItem(_ context.Context, id, action string, v *pipeline.ResolveValues, version int64, actor string) (pipeline.ResolveResult, error) {
	f.calls = append(f.calls, call{id: id, action: action, v: v, version: version, actor: actor})
	return pipeline.ResolveResult{ReviewID: id, Target: "Rechnungen/2026/x.pdf"}, f.err
}

func (f *fakeBackend) BulkApproveItems(_ context.Context, ids []string, versions []int64, actor string) (pipeline.BulkResult, error) {
	f.calls = append(f.calls, call{ids: ids, versions: versions, actor: actor})
	return f.bulk, f.err
}

var (
	fileA = strings.Repeat("a", 64) // a rule proposal, supervised
	fileB = strings.Repeat("b", 64) // no date
	fileC = strings.Repeat("c", 64) // archived reference of B
	fileD = strings.Repeat("d", 64) // virtual
)

// newReviewUI has an approvable item, an incomplete one, an unfiled one and a virtual one.
func newReviewUI(t *testing.T) *testUI {
	u := newTestUI(t)
	p := u.backend.view.Policy
	p.Runtime.Mode = config.ModeSupervised
	p.Paths.ArchiveRoot = "/Volumes/Archiv"
	p.Categories = map[string]config.Category{
		"steuern":  {Dir: "Steuern/{year}", Template: "document", Label: "Steuerdokument", Precedence: 10},
		"rechnung": {Dir: "Rechnungen/{year}", Template: "document", Label: "Rechnung", Precedence: 90},
		"konto":    {Dir: "Bank/{year}", Template: "statement", Label: "Kontoauszug", Precedence: 40},
	}
	p.NameTemplates = map[string]string{"document": "{date}_{issuer}_{label}", "statement": "{date}_{issuer}_{label}{account?}"}
	p.Accounts = map[string]string{"LI7899999000000123456": "Privat"}
	u.backend.texts = map[string]string{fileA: "Konto LI78 9999 9000 0001 2345 6 an CH12 9999 9000 0006 5432 1"}

	file := `INSERT INTO files(file_id, first_seen, original_name, type, status, root, rel_path, doc_date, method, last_seq) VALUES (?, '', ?, 'pdf', ?, ?, ?, ?, ?, 1)`
	u.exec(file, fileA, "scan LI78 9999 9000 0001 2345 6.pdf", "review", "review", "aaaaaaaaaaaa_scan.pdf", nil, "rule")
	u.exec(file, fileB, "<i>brief</i>.pdf", "review", "review", "bbbbbbbbbbbb_brief.pdf", nil, "archive")
	u.exec(file, fileC, "alt.pdf", "archived", "archive_root", "Privat/Briefe/2026/2026-10-01_Anna_Brief.pdf", "2026-10-01", "user")
	u.exec(file, fileD, "neu.pdf", "inbox", "inbox", "neu.pdf", nil, nil)
	u.event(1, "2026-12-07T07:00:00.000Z", "extraction_done", fileA, `{"page_count":7,"ocr_used":true}`)
	u.event(2, "2026-12-07T07:00:00.000Z", "classification", fileB, `{"method":"archive","ref_file_id":"`+fileC+`"}`)
	item := `INSERT INTO review_items(id, file_id, created_seq, created_at, reason, fields, proposal_json, status, virtual, version) VALUES (?, ?, ?, '2026-12-07T08:00:00.000Z', ?, ?, ?, ?, ?, ?)`
	u.exec(item, "rv-000001", fileA, 10, "supervised", `[]`, `{"method":"rule","rule_id":"r-0001","category":"rechnung","issuer":"Musterwerk","date":"2026-11-03"}`, "open", 0, 3)
	u.exec(item, "rv-000002", fileB, 11, "no_date", `["date"]`, `{"method":"archive","category":"steuern","issuer":"Anna","dir_pattern":"Privat/Briefe/{year}"}`, "open", 0, 1)
	u.exec(item, "rv-000003", fileC, 12, "no_rule", nil, nil, "unfiled", 0, 2)
	u.exec(item, "rv-000004", fileD, 13, "no_rule", nil, nil, "open", 1, 1)
	return u
}

func text(w *httptest.ResponseRecorder) string {
	s := strings.NewReplacer("<mark>", "", "</mark>", "").Replace(w.Body.String()) // inside names
	return strings.Join(strings.Fields(tags.ReplaceAllString(s, " ")), " ")
}

func (u *testUI) submit(path string, form url.Values) *httptest.ResponseRecorder {
	if form == nil {
		form = url.Values{}
	}
	form.Set("csrf", u.csrfToken("admin", path, u.clk.Now()))
	return u.do("POST", path, "admin", testPassword, form, "Sec-Fetch-Site", "same-origin", "Origin", u.browserOrigin())
}

// browserOrigin is what a browser sends with a form of our pages (Fetch standard, "append a request
// Origin header"): the origin, but "null" under the referrer policy no-referrer.
func (u *testUI) browserOrigin() string {
	if u.page("/rules").Header().Get("Referrer-Policy") == "no-referrer" {
		return "null"
	}
	return "http://127.0.0.1:8484"
}

// shownFlash follows a redirect and returns the page.
func (u *testUI) shownFlash(w *httptest.ResponseRecorder) (path, body string) {
	u.t.Helper()
	if w.Code != 303 {
		u.t.Fatalf("no redirect: %d %s", w.Code, text(w))
	}
	path = w.Header().Get("Location")
	c := w.Result().Cookies()[0]
	return path, u.do("GET", path, "admin", testPassword, nil, "Cookie", c.Name+"="+c.Value).Body.String()
}

// TestWaiting: the Dashboard lists every open review item, oldest first (C103); the old queue is gone (C110).
func TestWaiting(t *testing.T) {
	u := newReviewUI(t)
	w := u.page("/")
	body, plain := w.Body.String(), text(w)
	for _, want := range []string{"Waiting for you 2 ",
		"scan LI78 •••• 3456.pdf Your approval Rechnungen/2026 2026-11-03_Musterwerk_Rechnung.pdf — 2 h",
		"No date Privat/Briefe/‹year› ‹date›_Anna_Steuerdokument.pdf date 2 h", "Approve selected"} {
		if w.Code != 200 || !strings.Contains(plain, want) {
			t.Errorf("Dashboard lacks %q (%d)", want, w.Code)
		}
	}
	// Only complete proposals can be selected; nothing of a document is markup.
	if !strings.Contains(body, `name="ids[]" value="rv-000001"`) || strings.Contains(body, `name="ids[]" value="rv-000002"`) {
		t.Error("checkboxes")
	}
	if strings.Contains(body, "<i>") || strings.Contains(body, "9000 0001") || strings.Contains(body, `href="/waiting/rv-000004"`) {
		t.Error("markup, IBAN or virtual item in Waiting for you")
	}
	if strings.Index(body, `href="/waiting/rv-000001"`) > strings.Index(body, `href="/waiting/rv-000002"`) {
		t.Error("not oldest first")
	}
	if t.Failed() {
		t.Log(plain)
	}
	for _, old := range []string{"/review", "/review?status=unfiled", "/review/rv-000001", "/since", "/config", "/files/" + fileA} {
		if w := u.page(old); w.Code != 404 {
			t.Errorf("old address %s: %d, want 404 (C110)", old, w.Code)
		}
	}

	// Live: no bulk approve. Dry run: the virtual item, until a later decision replaces it.
	u.backend.view.Policy.Runtime.Mode = config.ModeLive
	if b := u.page("/").Body.String(); strings.Contains(b, "Approve selected") || strings.Contains(b, "ids[]") {
		t.Error("bulk approve in live mode")
	}
	u.backend.view.Policy.Runtime.Mode = config.ModeDryRun
	if b := u.page("/").Body.String(); !strings.Contains(b, `href="/waiting/rv-000004"`) {
		t.Error("virtual item missing in dry run")
	}
	u.event(20, "2026-12-07T09:00:00.000Z", "decision", fileD, `{}`)
	if b := u.page("/").Body.String(); strings.Contains(b, `href="/waiting/rv-000004"`) {
		t.Error("outdated virtual item")
	}
	u.exec(`UPDATE review_items SET status = 'resolved' WHERE status = 'open'`)
	if p := text(u.page("/")); !strings.Contains(p, "Nothing is waiting for you.") {
		t.Error("empty state")
	}
	u.backend.db = nil
	if w := u.page("/"); w.Code != 503 {
		t.Errorf("without an index: %d", w.Code)
	}
}

func TestWaitingPages(t *testing.T) {
	u := newReviewUI(t)
	for i := 100; i < 150; i++ {
		u.exec(`INSERT INTO review_items(id, file_id, created_seq, created_at, reason, status) VALUES (?, ?, ?, '', 'no_rule', 'open')`, fmt.Sprintf("rv-%06d", i), fileA, i)
	}
	rows := regexp.MustCompile(`<a href="/waiting/rv-`)
	first, second := u.page("/").Body.String(), u.page("/?wait=2").Body.String()
	if a, b := len(rows.FindAllString(first, -1)), len(rows.FindAllString(second, -1)); a != 50 || b != 2 {
		t.Errorf("rows: %d and %d", a, b)
	}
	if !strings.Contains(first, `href="/?wait=2"`) || !strings.Contains(second, `href="/">‹ Prev`) {
		t.Error("pager")
	}
}

func TestReviewItem(t *testing.T) {
	u := newReviewUI(t)
	w := u.page("/waiting/rv-000001")
	body, plain := w.Body.String(), text(w)
	for _, want := range []string{"Dashboard › rv-000001", "Supervised mode", "Pages 7", "read by OCR", "First 5 of 7 pages",
		"CH12 •••• 4321, LI78 •••• 3456 (Privat)", "Proposal Rule r-0001",
		"Folder Rechnungen/2026 File name 2026-11-03_Musterwerk_Rechnung.pdf Please add Nothing, this is complete. Full path /Volumes/Archiv/Rechnungen/2026/2026-11-03_Musterwerk_Rechnung.pdf"} {
		if w.Code != 200 || !strings.Contains(plain, want) {
			t.Errorf("item lacks %q (%d)", want, w.Code)
		}
	}
	for _, want := range []string{`src="/documents/` + fileA + `/preview/5.png"`, `name="version" value="3"`, `value="Musterwerk"`, `value="2026-11-03"`,
		`placeholder="Rechnungen/2026"`, `placeholder="2026-11-03_Musterwerk_Rechnung"`, `<option value="Privat/Briefe/2026">`,
		`<option value="rechnung" data-dir="Rechnungen/{year}" data-name="{date}_{issuer}_Rechnung" selected>`,
		`data-name="{date}_{issuer}_Kontoauszug_Privat"`} {
		if !strings.Contains(body, want) {
			t.Errorf("item lacks %s", want)
		}
	}
	if strings.Contains(body, "preview/6.png") || strings.Contains(body, "9000 0001") || strings.Contains(body, "LI7899999") || strings.Contains(body, "style=") {
		t.Error("too many pages, IBAN shown, or inline style")
	}
	if t.Failed() {
		t.Log(body)
	}
	if !strings.Contains(u.page("/waiting/rv-000001?reveal=1").Body.String(), "LI7899999000000123456") {
		t.Error("reveal=1 does not reveal")
	}

	// The archive match names its reference; the learned folder is the one of the live target.
	w = u.page("/waiting/rv-000002")
	body, plain = w.Body.String(), text(w)
	if !strings.Contains(plain, "Like an earlier document of this sender: 2026-10-01_Anna_Brief.pdf") ||
		!strings.Contains(body, `data-dir="Privat/Briefe/{year}" data-name="{date}_{issuer}_Steuerdokument" selected`) || !strings.Contains(plain, "File name ‹date›_Anna_Steuerdokument.pdf Please add date") {
		t.Errorf("archive match: %s", plain)
	}
	if b := u.page("/waiting/rv-000003").Body.String(); !strings.Contains(b, "/rv-000003/reopen") || strings.Contains(b, "/rv-000003/file") {
		t.Error("unfiled item")
	}
	if b := u.page("/waiting/rv-000004").Body.String(); !strings.Contains(b, "nothing is filed or stored") || strings.Contains(b, `method="post"`) || strings.Contains(b, "csrf") {
		t.Error("virtual item has actions")
	}
	for _, id := range []string{"rv-999999", "x", "rv-000001%27"} {
		if w := u.page("/waiting/" + id); w.Code != 404 {
			t.Errorf("%s: %d", id, w.Code)
		}
	}
	u.backend.view.KillSwitch = true
	if b := u.page("/waiting/rv-000001").Body.String(); strings.Count(b, "<button") != strings.Count(b, " disabled>") {
		t.Error("buttons enabled under the kill switch")
	}
}

func TestReviewActions(t *testing.T) {
	u := newReviewUI(t)
	const item = "/waiting/rv-000001"
	form := func(kv ...string) url.Values {
		f := url.Values{"version": {"3"}, "category": {"rechnung"}, "issuer": {"Musterwerk"}, "date": {"2026-11-03"}, "learn_scheme": {"1"}}
		for i := 0; i+1 < len(kv); i += 2 {
			f.Set(kv[i], kv[i+1])
		}
		return f
	}
	last := func() call {
		t.Helper()
		if len(u.backend.calls) == 0 {
			t.Fatal("no command")
		}
		return u.backend.calls[len(u.backend.calls)-1]
	}

	// Unchanged is an approval, changed a correction; the user is the actor (I13).
	path, body := u.shownFlash(u.submit(item+"/file", form()))
	if c := last(); c.action != "approve" || c.version != 3 || c.actor != "ui:admin" || c.id != "rv-000001" {
		t.Errorf("unchanged form: %+v", c)
	}
	if path != "/waiting/rv-000002" || !strings.Contains(body, "scan LI78 •••• 3456.pdf was filed as Rechnungen/2026/x.pdf.") { // the next waiting document
		t.Errorf("message after filing: %s", path)
	}
	_, body = u.shownFlash(u.submit(item+"/file", form("issuer", " Muster ", "dir", "A/B", "name", "Brief")))
	if c := last(); c.action != "file" || *c.v != (pipeline.ResolveValues{Category: "rechnung", Issuer: "Muster", Date: "2026-11-03", Dir: "A/B", Name: "Brief", LearnScheme: true}) {
		t.Errorf("corrected form: %+v %+v", c, c.v)
	}
	if !strings.Contains(body, "The learned name has no date") {
		t.Error("no warning for a learned name without a date")
	}
	if u.submit(item+"/approve", form()); last().action != "approve" {
		t.Error("approve")
	}
	if u.submit(item+"/unfile", form()); last().action != "unfile" {
		t.Error("unfile")
	}
	if path, _ := u.shownFlash(u.submit("/waiting/rv-000003/reopen", url.Values{"version": {"2"}})); path != "/waiting/rv-000003" || last().action != "reopen" {
		t.Error("reopen")
	}

	// Refusals: the status, the message, and the user's input is still there.
	for _, c := range []struct {
		err  error
		code int
		want string
	}{
		{control.Errorf(control.CodeConflict, "This item changed. Review again."), 409, "This item changed. Review again."},
		{control.Errorf(control.CodeConflict, "the file changed"), 409, "The file changed."},
		{pipeline.FieldErrors{"dir": "1–6 folders <x>"}, 422, "1–6 folders &lt;x&gt;"},
		{control.Errorf(control.CodeHalted, "daemon is halted"), 423, "Resume TidySafe on the Mac first."},
		{control.Errorf(control.CodeKillSwitch, "kill switch present"), 423, "Resume TidySafe on the Mac first."},
		{control.Errorf(control.CodeBusy, "full"), 503, "Nothing was changed"},
		{context.DeadlineExceeded, 504, "still carried out"},
		{errors.New("secret detail"), 500, "see the log"},
	} {
		u.backend.err = c.err
		w := u.submit(item+"/file", form("dir", "../entered"))
		if b := w.Body.String(); w.Code != c.code || !strings.Contains(b, c.want) || !strings.Contains(b, `value="../entered"`) || strings.Contains(b, "secret detail") {
			t.Errorf("%v: %d", c.err, w.Code)
		}
	}
	u.backend.err = nil

	// No command at all without login, CSRF token, the right Host, or while stopped.
	n := len(u.backend.calls)
	good := form("csrf", u.csrfToken("admin", item+"/file", u.clk.Now()))
	if w := u.do("POST", item+"/file", "", "", good); w.Code != 401 {
		t.Errorf("no login: %d", w.Code)
	}
	if w := u.do("POST", item+"/unfile", "admin", testPassword, good); w.Code != 403 {
		t.Errorf("token of another action: %d", w.Code)
	}
	if w := u.submit("/waiting/rv-999999/file", form()); w.Code != 404 {
		t.Errorf("unknown item: %d", w.Code)
	}
	u.backend.view.Halted = &pipeline.HaltState{Reason: "circuit_breaker"}
	for _, a := range []string{"approve", "file", "unfile", "reopen"} {
		if w := u.submit(item+"/"+a, form()); w.Code != 423 {
			t.Errorf("%s while halted: %d", a, w.Code)
		}
	}
	if len(u.backend.calls) != n {
		t.Error("a refused request reached the daemon")
	}
}

func TestBulkApprove(t *testing.T) {
	u := newReviewUI(t)
	const path = "/waiting/approve-selected"
	u.backend.bulk = pipeline.BulkResult{Done: []pipeline.ResolveResult{{}, {}}}
	form := func(ids ...string) url.Values {
		return url.Values{"ids[]": ids, "versions[]": {"rv-000001:3", "rv-000002:1"}}
	}
	_, body := u.shownFlash(u.submit(path, form("rv-000002", "rv-000001")))
	if c := u.backend.calls[0]; fmt.Sprintf("%v %v %s", c.ids, c.versions, c.actor) != "[rv-000002 rv-000001] [1 3] ui:admin" {
		t.Errorf("bulk: %+v", c)
	}
	if !strings.Contains(body, "2 documents were filed.") {
		t.Error("message")
	}
	u.backend.bulk = pipeline.BulkResult{Done: []pipeline.ResolveResult{{}}, Failed: "rv-000002", Err: control.Errorf(control.CodeConflict, "This item changed. Review again.")}
	if _, body = u.shownFlash(u.submit(path, form("rv-000001", "rv-000002"))); !strings.Contains(body, "1 document was filed. Stopped at rv-000002: This item changed. Review again.") ||
		!strings.Contains(body, `class="flash error"`) {
		t.Error("partial result not shown as an error")
	}
	n := len(u.backend.calls)
	for _, ids := range [][]string{nil, make([]string, 51), {"rv-1"}} {
		if w := u.submit(path, form(ids...)); w.Code != 422 {
			t.Errorf("%d ids: %d", len(ids), w.Code)
		}
	}
	u.backend.view.Policy.Runtime.Mode = config.ModeLive
	if w := u.submit(path, form("rv-000001")); w.Code != 409 {
		t.Errorf("live: %d", w.Code)
	}
	if len(u.backend.calls) != n {
		t.Error("a refused bulk approve reached the daemon")
	}
}

func TestDocuments(t *testing.T) {
	u := newReviewUI(t)
	u.backend.document = filepath.Join(t.TempDir(), "doc")
	if err := os.WriteFile(u.backend.document, []byte("%PDF-<script>"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := "/documents/" + fileA
	w := u.page(base + "/preview/2.png")
	if w.Code != 200 || w.Body.String() != "png 2" || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("preview: %d %v", w.Code, w.Header())
	}
	w = u.page(base + "/download")
	if cd := w.Header().Get("Content-Disposition"); w.Code != 200 || w.Body.String() != "%PDF-<script>" || !strings.HasPrefix(cd, "attachment;") ||
		!strings.Contains(cd, "M%C3%A4rz") || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Errorf("download: %d %v", w.Code, w.Header())
	}
	for _, p := range []string{base + "/preview/3.png", base + "/preview/1", base + "/preview/x.png", "/documents/" + fileB + "/download", "/documents/..%2f..%2fetc/download"} {
		if w := u.page(p); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	for _, p := range []string{base + "/preview/1.png", base + "/download"} {
		if w := u.do("GET", p, "", "", nil); w.Code != 401 {
			t.Errorf("%s without login: %d", p, w.Code)
		}
	}
	u.backend.err = control.Errorf(control.CodeBusy, "full")
	if w := u.page(base + "/preview/1.png"); w.Code != 503 {
		t.Errorf("busy: %d", w.Code)
	}
	u.backend.err = context.DeadlineExceeded
	if w := u.page(base + "/preview/1.png"); w.Code != 504 {
		t.Errorf("timeout: %d", w.Code)
	}
}

func TestScript(t *testing.T) {
	u := newReviewUI(t)
	js := regexp.MustCompile(`/static/app\.[0-9a-f]{8}\.js`).FindString(u.page("/").Body.String())
	w := u.do("GET", js, "", "", nil)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") || w.Body.Len() > 16<<10 {
		t.Errorf("%q: %d %v, %d bytes", js, w.Code, w.Header(), w.Body.Len())
	}
}

// Folders have the separator of the full path, and the form takes both (C130).
func TestFolderSeparator(t *testing.T) {
	u := newReviewUI(t)
	u.backend.view.Policy.UI.ArchiveShownAs = `M:\Archiv`
	const item = "/waiting/rv-000001"
	w := u.page(item)
	if s := text(w); !strings.Contains(s, `Folder Rechnungen\2026 File name`) || !strings.Contains(s, `Full path M:\Archiv\Rechnungen\2026\2026-11-03`) {
		t.Errorf("item: %s", s)
	}
	for _, want := range []string{`placeholder="Rechnungen\2026"`, `<option value="Privat\Briefe\2026">`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("item lacks %s", want)
		}
	}
	if s := text(u.page("/")); !strings.Contains(s, `Your approval Rechnungen\2026 2026-11-03`) {
		t.Error("Dashboard")
	}
	for _, dir := range []string{`A\B`, "A/B"} {
		_, body := u.shownFlash(u.submit(item+"/file", url.Values{"version": {"3"}, "category": {"rechnung"}, "issuer": {"Muster"}, "date": {"2026-11-03"}, "dir": {dir}}))
		if c := u.backend.calls[len(u.backend.calls)-1]; c.v == nil || c.v.Dir != "A/B" {
			t.Errorf("%s: filed under %+v", dir, c.v)
		}
		if !strings.Contains(body, `was filed as Rechnungen\2026\x.pdf.`) {
			t.Error("message after filing")
		}
	}
}

// Every reason to halt has words (C130).
func TestHaltTexts(t *testing.T) {
	for _, reason := range []string{pipeline.HaltCircuitBreaker, pipeline.HaltJournalFailure, pipeline.HaltIndexFailure, pipeline.HaltRecoveryConflict,
		pipeline.HaltRecoveryMissing, pipeline.HaltChainMismatch, pipeline.HaltConfigTamper} {
		if haltTexts[reason] == "" {
			t.Errorf("%s has no text", reason)
		}
	}
	if haltText("new") == "" {
		t.Error("no text for an unknown reason")
	}
}

// TestTables: every table has a name, under which app.js keeps its column widths (C128), and every page
// loads the script (Copy, column widths).
func TestTables(t *testing.T) {
	u := trailUI(t)
	u.event(90, "2026-12-13T20:59:00.000Z", "action_result", fileC, `{"op":"file","status":"ok"}`)
	u.meta("last_seq", "200")
	u.event(91, "2026-12-07T08:30:00.000Z", "health", "", `{"component":"archive","ok":false}`)
	for path, want := range map[string][]string{
		"/": {"waiting", "new"}, "/documents": {"documents"}, "/log": {"log"}, "/log?view=technical": {"technical"},
		"/settings": {"modes", "categories"}, "/documents/" + fileA: {"decided"}, "/waiting/rv-000001": nil, "/nothing": nil} {
		body := u.page(path).Body.String()
		var got []string
		for _, m := range regexp.MustCompile(`<table[^>]* data-columns="([a-z]+)"`).FindAllStringSubmatch(body, -1) {
			got = append(got, m[1])
		}
		if strings.Join(got, " ") != strings.Join(want, " ") || strings.Count(body, "<table") != len(want) {
			t.Errorf("%s: tables %v, want %v", path, got, want)
		}
		if !strings.Contains(body, `<script src="/static/app.`) {
			t.Errorf("%s without app.js", path)
		}
	}
}

// The Dashboard loads itself again (app.js; without script the meta element), but not after a
// refused form: its address answers only POST.
func TestRefresh(t *testing.T) {
	u := newReviewUI(t)
	if b := u.page("/").Body.String(); !strings.Contains(b, `<body data-refresh="60">`) || !strings.Contains(b, `<noscript><meta http-equiv="refresh" content="60"></noscript>`) {
		t.Error("no refresh")
	}
	w := u.submit("/waiting/approve-selected", nil) // nothing selected
	if w.Code == 303 || strings.Contains(w.Body.String(), "refresh") {
		t.Errorf("a refused form is loaded again (%d)", w.Code)
	}
}

// A category with one folder per account (C42): the known folder is the target; without one the
// item cannot be approved and asks for the folder.
func TestReviewFolderOfAccount(t *testing.T) {
	u := newReviewUI(t)
	p := u.backend.view.Policy
	c := p.Categories["rechnung"]
	c.SeparateBy = config.SeparateByAccount
	p.Categories["rechnung"] = c
	if w := u.do("GET", "/waiting/rv-000001", "admin", testPassword, nil); w.Code != 200 || !strings.Contains(text(w), "Folder ‹folder of this account› File name 2026-11-03_Musterwerk_Rechnung.pdf Please add folder of this account") || strings.Contains(w.Body.String(), "Rechnungen/") {
		t.Errorf("unknown account: %d %s", w.Code, text(w))
	}
	if w := u.do("GET", "/", "admin", testPassword, nil); strings.Contains(w.Body.String(), `value="rv-000001`) {
		t.Error("an item without a folder can be approved")
	}
	u.exec(`UPDATE files SET category = 'rechnung', dir_pattern = 'Bank/Anna 001/{year}' WHERE file_id = ?`, fileC)
	for _, id := range []string{fileA, fileC} {
		u.exec(`INSERT INTO sender_keys(file_id, kind, hash) VALUES (?, 'account', 'h')`, id)
	}
	if w := u.do("GET", "/waiting/rv-000001", "admin", testPassword, nil); !strings.Contains(text(w), "Folder Bank/Anna 001/2026 File name 2026-11-03_Musterwerk_Rechnung.pdf Please add Nothing") {
		t.Errorf("known account: %s", text(w))
	}
	if w := u.do("GET", "/", "admin", testPassword, nil); !strings.Contains(w.Body.String(), `value="rv-000001`) {
		t.Error("an item with a known folder cannot be approved")
	}
}

// Invoices named by payment (C44): what is known is filled in, the rest is asked for.
func TestReviewPayment(t *testing.T) {
	u := newReviewUI(t)
	p := u.backend.view.Policy
	p.Payments = map[string]string{"Hausbank": "bank", "Karte-Anna": "card"}
	p.NameTemplates["paid"] = "{sender}_{date}_{payment}"
	c := p.Categories["rechnung"]
	c.Template = "paid"
	p.Categories["rechnung"] = c
	u.exec(`UPDATE review_items SET reason = 'payment_open', fields = '["date"]', proposal_json = ? WHERE id = 'rv-000001'`,
		`{"method":"archive","category":"rechnung","issuer":"Muster & Co","payment":"Hausbank","due_date":"2026-12-05"}`)
	w := u.do("GET", "/waiting/rv-000001", "admin", testPassword, nil)
	body := w.Body.String()
	for _, want := range []string{`<option value="Hausbank" selected>`, `<option value="Karte-Anna">`, `data-paid`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if s := text(w); !strings.Contains(s, "Folder Rechnungen/‹year› File name Muster &amp; Co_‹paid on›_Hausbank.pdf Please add paid on") ||
		!strings.Contains(s, "Printed on the document: due or charged 2026-12-05.") {
		t.Errorf("facts: %s", s)
	}
	if s := text(u.do("GET", "/", "admin", testPassword, nil)); !strings.Contains(s, "Payment open Rechnungen/‹year› Muster &amp; Co_‹paid on›_Hausbank.pdf paid on") {
		t.Errorf("queue: %s", s)
	}
	form := url.Values{"version": {"3"}, "category": {"rechnung"}, "issuer": {"Muster & Co"}, "date": {"2026-12-04"}, "payment": {"Hausbank"}}
	u.submit("/waiting/rv-000001/file", form)
	if n := len(u.backend.calls); n != 1 || u.backend.calls[0].action != "file" || u.backend.calls[0].v.Payment != "Hausbank" || u.backend.calls[0].v.Date != "2026-12-04" {
		t.Errorf("calls: %+v", u.backend.calls)
	}
	// Other categories have no payment, whatever the form sends.
	form = url.Values{"version": {"3"}, "category": {"steuern"}, "issuer": {"Amt"}, "date": {"2026-12-04"}, "payment": {"Hausbank"}}
	u.submit("/waiting/rv-000001/file", form)
	if v := u.backend.calls[1].v; v.Payment != "" {
		t.Errorf("payment of another category: %+v", v)
	}

	u.exec(`UPDATE review_items SET reason = 'sender_open', proposal_json = ? WHERE id = 'rv-000001'`, `{"method":"archive","category":"rechnung","issuer":"","issuers":["Schule","Feuerwehr"]}`)
	if s := text(u.do("GET", "/waiting/rv-000001", "admin", testPassword, nil)); !strings.Contains(s, "Possible senders Schule, Feuerwehr") {
		t.Errorf("possible senders: %s", s)
	}
}

// Dry run: the user fills in what is missing and sees folder and file name; nothing is stored
// (§18.5, C45).
func TestTryInDryRun(t *testing.T) {
	u := newReviewUI(t)
	p := u.backend.view.Policy
	p.Runtime.Mode = config.ModeDryRun
	p.Location = time.UTC
	p.Extraction.DateWindow.PastYears = 20
	p.Payments = map[string]string{"Hausbank": "bank", "Karte-Anna": "card"}
	p.NameTemplates["paid"] = "{sender}_{date}_{payment}"
	c := p.Categories["rechnung"]
	c.Template = "paid"
	p.Categories["rechnung"] = c
	for i := range 3 { // three invoices of this sender, all paid the same way
		u.exec(`INSERT INTO files(file_id, first_seen, original_name, status, category, issuer, doc_date, payment, method, archived_seq, last_seq)
			VALUES (?, '', 'x', 'archived', 'rechnung', 'Muster & Co', ?, 'Hausbank', 'imported', ?, 1)`, fmt.Sprintf("%064d", i), fmt.Sprintf("2026-0%d-01", i+1), i)
	}
	get := func(q url.Values) string {
		w := u.page("/waiting/rv-000004?" + q.Encode())
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, text(w))
		}
		return text(w)
	}
	if s := text(u.page("/waiting/rv-000004")); !strings.Contains(s, "Folder ‹category› File name ‹category›.pdf Please add category") || !strings.Contains(s, "Show result") {
		t.Errorf("nothing known: %s", s)
	}
	if s := text(u.page("/")); !strings.Contains(s, "neu.pdf Unknown sender ‹category› ‹category›.pdf category") {
		t.Errorf("queue: %s", s)
	}
	// Step by step: the sender brings its payment method, the date completes the rest.
	if s := get(url.Values{"category": {"rechnung"}, "issuer": {"muster & co"}}); !strings.Contains(s, "Folder Rechnungen/‹year› File name muster &amp; co_‹paid on›_Hausbank.pdf Please add paid on") {
		t.Errorf("sender entered: %s", s)
	}
	full := url.Values{"category": {"rechnung"}, "issuer": {"Muster & Co"}, "date": {"2026-12-04"}, "payment": {"Karte-Anna"}}
	if s := get(full); !strings.Contains(s, "Folder Rechnungen/2026 File name Muster &amp; Co_2026-12-04_Karte-Anna.pdf Please add Nothing, this is complete.") {
		t.Errorf("complete: %s", s)
	}
	full.Set("suffix", "_bezahlt-CHF-99.00")
	if s := get(full); !strings.Contains(s, "File name Muster &amp; Co_2026-12-04_Karte-Anna_bezahlt-CHF-99.00.pdf Please add Nothing, this is complete.") || strings.Contains(s, "already a document") {
		t.Errorf("suffix: %s", s)
	}
	u.exec(`UPDATE files SET root = 'archive_root', rel_path = 'Rechnungen/2026/Muster & Co_2026-12-04_Karte-Anna.pdf' WHERE issuer = 'Muster & Co' AND archived_seq = 1`)
	full.Set("suffix", "")
	if s := get(full); !strings.Contains(s, "There is already a document with this name. Add a suffix") {
		t.Errorf("name taken: %s", s)
	}
	full.Set("suffix", "a/b")
	if s := get(full); !strings.Contains(s, "may contain letters") {
		t.Errorf("invalid suffix: %s", s)
	}
	full.Del("suffix")
	full.Set("dir", "Privat/../x")
	full.Set("name", "Eigener Name")
	if s := get(full); !strings.Contains(s, "Eigener Name.pdf") || !strings.Contains(s, "folder") {
		t.Errorf("own folder and name: %s", s)
	}
	if len(u.backend.calls) != 0 {
		t.Errorf("something was sent to the daemon: %+v", u.backend.calls)
	}
	// Live: the values in the address do nothing.
	p.Runtime.Mode = config.ModeLive
	if b := u.page("/waiting/rv-000001?category=steuern&issuer=Fremd").Body.String(); strings.Contains(b, "Fremd") {
		t.Error("values of the address are used outside dry run")
	}
}

// Working through Waiting for you (C52, C103): the documents around an item, and the next one after a decision.
func TestReviewNextDocument(t *testing.T) {
	u := newReviewUI(t) // oldest first: 1, 2; 3 is unfiled, 4 virtual
	if s := text(u.page("/waiting/rv-000002")); !strings.Contains(s, "‹ Previous 2 of 2 Next ›") {
		t.Errorf("position: %s", s)
	}
	if b := u.page("/waiting/rv-000002").Body.String(); !strings.Contains(b, `href="/waiting/rv-000001" rel="prev"`) || strings.Contains(b, `rel="next"`) {
		t.Error("neighbors of the first item")
	}
	if b := u.page("/waiting/rv-000003").Body.String(); strings.Contains(b, "Previous") {
		t.Error("a closed item has a place in the queue")
	}
	form := func() url.Values {
		return url.Values{"version": {"1"}, "category": {"steuern"}, "issuer": {"Anna"}, "date": {"2026-11-03"}}
	}
	if path, body := u.shownFlash(u.submit("/waiting/rv-000002/file", form())); path != "/" || !strings.Contains(body, "was filed as") {
		t.Errorf("after filing the last one: %s", path)
	}
	if path, _ := u.shownFlash(u.submit("/waiting/rv-000001/unfile", url.Values{"version": {"3"}})); path != "/waiting/rv-000002" {
		t.Errorf("after the first one: %s", path)
	}
	// In dry run the menu and the dashboard count what waits there, too.
	u.backend.view.Policy.Runtime.Mode = config.ModeDryRun
	if s := text(u.page("/")); !strings.Contains(s, "Dashboard 3 ") || !strings.Contains(s, "Waiting for you 3 ") || !strings.Contains(s, "Nothing is moved or renamed.") {
		t.Errorf("dry run: %s", s)
	}
	if s := text(u.page("/waiting/rv-000004")); !strings.Contains(s, "‹ Previous 3 of 3 Next ›") || !strings.Contains(s, "TidySafe would ask you") {
		t.Errorf("virtual item: %s", s)
	}
}

// The seldom used fields are folded away unless they are needed or hold something.
func TestReviewMoreFields(t *testing.T) {
	u := newReviewUI(t)
	const open = `id="more" open`
	if strings.Contains(u.page("/waiting/rv-000001").Body.String(), open) {
		t.Error("open without a reason")
	}
	u.backend.err = pipeline.FieldErrors{"suffix": "not allowed"}
	w := u.submit("/waiting/rv-000001/file", url.Values{"version": {"3"}, "category": {"rechnung"}, "issuer": {"M"}, "date": {"2026-11-03"}})
	if b := w.Body.String(); !strings.Contains(b, open) || !strings.Contains(b, "not allowed") {
		t.Error("an error in a folded field is not visible")
	}
	p := u.backend.view.Policy
	c := p.Categories["rechnung"]
	c.SeparateBy = config.SeparateByAccount
	p.Categories["rechnung"] = c
	if !strings.Contains(u.page("/waiting/rv-000001").Body.String(), open) {
		t.Error("the missing folder cannot be seen")
	}
	if got := fmt.Sprint(markedParts("a/‹year›_x‹")); got != "[{a/ false} {‹year› true} {_x‹ false}]" {
		t.Error(got)
	}
}
