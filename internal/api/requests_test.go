package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/rules"
	"github.com/phsc84/tidysafe/internal/secrets"
	"github.com/phsc84/tidysafe/internal/wire"
	"github.com/phsc84/tidysafe/internal/wire/testdata"
)

// The API of the window (SPEC-gui §18.3).

const testToken = secrets.TokenPrefix + "test-token-0123456789"

// FileItem asks for the place like the worker does: it files as f.target.
func (f *fakeBackend) FileItem(ctx context.Context, id, action string, v *pipeline.ResolveValues, version int64, actor string, wanted func(string) bool) (pipeline.ResolveResult, error) {
	if !wanted(f.target) {
		return pipeline.ResolveResult{}, pipeline.ErrTargetChanged
	}
	res, err := f.ResolveItem(ctx, id, action, v, version, actor)
	res.Target = f.target
	return res, err
}

func (u *testUI) v1(method, path string, body any, hdr ...string) *httptest.ResponseRecorder {
	u.t.Helper()
	var b bytes.Buffer
	switch v := body.(type) {
	case nil:
	case string:
		b.WriteString(v)
	default:
		json.NewEncoder(&b).Encode(v)
	}
	r := httptest.NewRequest(method, path, &b)
	r.Host = "127.0.0.1:8484"
	r.Header.Set("Authorization", "Bearer "+testToken)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
		if hdr[i] == "Host" {
			r.Host = hdr[i+1]
		}
	}
	w := httptest.NewRecorder()
	u.handler.ServeHTTP(w, r)
	return w
}

// pageOf reads an answer strictly, so that a field the types do not know fails.
func pageOf[T any](t testing.TB, w *httptest.ResponseRecorder) (T, wire.Shell) {
	t.Helper()
	var e wire.Envelope[T]
	d := json.NewDecoder(w.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&e); w.Code != 200 || err != nil || e.API != wire.API || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %v %+v", w.Code, err, e)
	}
	return e.Page, e.Shell
}

func failureOf(t *testing.T, w *httptest.ResponseRecorder) wire.Error {
	t.Helper()
	var f wire.Failure
	if err := json.Unmarshal(w.Body.Bytes(), &f); err != nil || f.API != wire.API || f.Error.Message == "" {
		t.Fatalf("%d %v %s", w.Code, err, w.Body)
	}
	return f.Error
}

func TestV1Access(t *testing.T) {
	u := newReviewUI(t)
	if w := u.v1("GET", "/v1/hello", nil); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("hello: %d %v", w.Code, w.Header())
	}
	for _, tc := range []struct {
		name string
		hdr  []string
		code int
	}{
		{"no token", []string{"Authorization", ""}, 401},
		{"wrong token", []string{"Authorization", "Bearer ts_wrong"}, 401},
		{"password", []string{"Authorization", "Basic YWRtaW46eA=="}, 401},
		{"other host", []string{"Host", "localhost:8484"}, 421},
		{"own origin", []string{"Origin", "http://127.0.0.1:8484"}, 403},
		{"other origin", []string{"Origin", "https://example.org"}, 403},
		{"null origin", []string{"Origin", "null"}, 403},
		{"cookie", []string{"Cookie", "a=b"}, 403},
		{"fetch site", []string{"Sec-Fetch-Site", "none"}, 403},
		{"fetch mode", []string{"Sec-Fetch-Mode", "navigate"}, 403},
	} {
		for _, req := range [][2]string{{"GET", "/v1/dashboard"}, {"POST", "/v1/waiting/rv-000001/file"}, {"GET", "/v1/nothing"}} {
			w := u.v1(req[0], req[1], nil, tc.hdr...)
			if w.Code != tc.code || w.Body.Len() != 0 {
				t.Errorf("%s: %v: %d %q", tc.name, req, w.Code, w.Body)
			}
		}
	}
	if len(u.backend.calls) != 0 {
		t.Errorf("a refused request did something: %+v", u.backend.calls)
	}
	if e := failureOf(t, u.v1("GET", "/v1/nothing", nil)); e.Code != wire.CodeNotFound {
		t.Errorf("unknown address: %+v", e)
	}
	if e := failureOf(t, u.v1("DELETE", "/v1/documents/"+fileA, nil)); e.Code != wire.CodeNotFound {
		t.Errorf("unknown method: %+v", e)
	}
}

// At most 4 requests of a PC run at once; the others wait their turn. Another PC does not wait.
func TestV1Limit(t *testing.T) {
	u := newReviewUI(t)
	for range maxRequests {
		u.busy.pc("TEST-PC") <- struct{}{}
	}
	r := httptest.NewRequest("GET", "/v1/hello", nil)
	r.Host = "127.0.0.1:8484"
	r.Header.Set("Authorization", "Bearer "+testToken)
	u.v1("GET", "/healthz", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	w := httptest.NewRecorder()
	u.handler.ServeHTTP(w, r.WithContext(ctx))
	if w.Body.Len() != 0 {
		t.Errorf("a fifth request was answered: %s", w.Body)
	}
	<-u.busy.pc("TEST-PC")
	if w := u.v1("GET", "/v1/hello", nil); w.Code != 200 {
		t.Errorf("after one ended: %d", w.Code)
	}
}

func TestV1Body(t *testing.T) {
	u := newReviewUI(t)
	const path = "/v1/waiting/rv-000001/preview"
	for _, body := range []string{"", "x", `{"values":{"category":"rechnung"},"more":1}`, `{"values":{"issuer":"x"}}`, `{"values":{}} {}`,
		`{"values":{"sender":"` + strings.Repeat("x", maxBodyBytes) + `"}}`} {
		w := u.v1("POST", path, body)
		if e := failureOf(t, w); w.Code != 400 || e.Code != wire.CodeBadRequest {
			t.Errorf("%.40q: %d %+v", body, w.Code, e)
		}
	}
}

func TestV1Errors(t *testing.T) {
	u := newReviewUI(t)
	for path, code := range map[string]int{"/v1/waiting/rv-000099": 404, "/v1/waiting/x": 404, "/v1/documents/" + strings.Repeat("9", 64): 404, "/v1/rules/r-0099": 404,
		"/v1/documents/" + fileB + "/original": 404, "/v1/documents/" + fileA + "/pages/9": 404, "/v1/documents/" + fileA + "/pages/x": 400,
		"/v1/anchor?seq=501": 404, "/v1/anchor?seq=0": 400, "/v1/summary?after=x": 400} {
		w := u.v1("GET", path, nil)
		if failureOf(t, w); w.Code != code {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	req := wire.VersionRequest{Version: 3}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{control.Errorf(control.CodeConflict, "This item changed. Review again."), 409, wire.CodeConflict},
		{control.Errorf(control.CodeHalted, "x"), 423, wire.CodeStopped},
		{control.Errorf(control.CodeBusy, "x"), 503, wire.CodeBusy},
		{context.DeadlineExceeded, 504, wire.CodePending},
		{pipeline.FieldErrors{"issuer": "too long"}, 422, wire.CodeFields},
		{errors.New("secret path /Users/x"), 500, wire.CodeInternal},
	} {
		u.backend.err = tc.err
		w := u.v1("POST", "/v1/waiting/rv-000001/unfile", req)
		e := failureOf(t, w)
		if w.Code != tc.status || e.Code != tc.code || strings.Contains(w.Body.String(), "secret") {
			t.Errorf("%v: %d %+v", tc.err, w.Code, e)
		}
		if tc.status == 422 && e.Fields["sender"] != "too long" {
			t.Errorf("fields: %v", e.Fields)
		}
	}
	u.backend.err = nil
	n := len(u.backend.calls)
	u.backend.view.KillSwitch = true
	for _, path := range []string{"/v1/waiting/rv-000001/file", "/v1/waiting/rv-000001/unfile", "/v1/waiting/rv-000003/reopen", "/v1/waiting/approve",
		"/v1/bin/empty", "/v1/waiting/rv-000001/delete", "/v1/waiting/rv-000001/return", "/v1/documents/" + fileA + "/restore",
		"/v1/waiting/rv-000001/rule", "/v1/documents/" + fileC + "/correct", "/v1/documents/" + fileC + "/confirm"} {
		if w := u.v1("POST", path, "{}"); w.Code != 423 || failureOf(t, w).Code != wire.CodeStopped {
			t.Errorf("stopped: %s: %d", path, w.Code)
		}
	}
	if len(u.backend.calls) != n || len(u.backend.rules) != 0 {
		t.Error("something was done while stopped")
	}
	if w := u.v1("POST", "/v1/seen", wire.Seen{ToSeq: 13}); w.Code != 200 || u.backend.calls[n].version != 13 {
		t.Errorf("mark as seen while stopped: %d", w.Code)
	}
	u.backend.db = nil
	for _, path := range []string{"/v1/dashboard", "/v1/waiting/rv-000001", "/v1/documents", "/v1/documents.csv", "/v1/documents/" + fileA, "/v1/rules", "/v1/settings",
		"/v1/log", "/v1/log/technical", "/v1/summary"} {
		if w := u.v1("GET", path, nil); w.Code != 503 || failureOf(t, w).Code != wire.CodeUnavailable {
			t.Errorf("no index: %s: %d", path, w.Code)
		}
	}
}

// invoices makes the review fixtures' invoices named by payment.
func invoices(u *testUI) *config.Policy {
	p := u.backend.view.Policy
	p.Payments = map[string]string{"Hausbank": "bank", "Karte-Anna": "card"}
	p.NameTemplates["paid"] = "{sender}_{date}_{payment}"
	c := p.Categories["rechnung"]
	c.Template = "paid"
	p.Categories["rechnung"] = c
	return p
}

// The live result (§18.6.3): what is missing, the errors by field, the usual payment, a taken name.
func TestV1Preview(t *testing.T) {
	u := newReviewUI(t)
	p := invoices(u)
	for i := range 3 {
		u.exec(`INSERT INTO files(file_id, first_seen, original_name, status, category, issuer, doc_date, payment, method, archived_seq, last_seq, root, rel_path)
			VALUES (?, '', 'x', 'archived', 'rechnung', 'Muster & Co', ?, 'Hausbank', 'imported', ?, 1, 'archive_root', ?)`,
			fmt.Sprintf("%064d", i), fmt.Sprintf("2026-0%d-01", i+1), i, fmt.Sprintf("Rechnungen/2026/Muster & Co_2026-0%d-01_Hausbank.pdf", i+1))
	}
	get := func(id string, v wire.Values) wire.Preview {
		t.Helper()
		pr, _ := pageOf[wire.Preview](t, u.v1("POST", "/v1/waiting/"+id+"/preview", wire.PreviewRequest{Values: v}))
		return pr
	}
	if pr := get("rv-000004", wire.Values{}); !reflect.DeepEqual(pr.Open, []string{"category"}) || len(pr.Fields) != 0 || pr.Place.Folder != "‹category›" {
		t.Errorf("nothing entered: %+v", pr)
	}
	pr := get("rv-000004", wire.Values{Category: "rechnung", Sender: "muster & co"})
	if !pr.Paid || pr.Payment != "Hausbank" || !reflect.DeepEqual(pr.Open, []string{"paid on", "paid with"}) || len(pr.Fields) != 0 || pr.Place.File != "muster & co_‹paid on›_‹paid with›.pdf" {
		t.Errorf("sender entered: %+v", pr)
	}
	full := wire.Values{Category: "rechnung", Sender: "Muster & Co", Date: "3.12.2026", Payment: "Karte-Anna"}
	pr = get("rv-000004", full)
	if want := (wire.Place{Folder: "Rechnungen/2026", File: "Muster & Co_2026-12-03_Karte-Anna.pdf", Full: "/Volumes/Archiv/Rechnungen/2026/Muster & Co_2026-12-03_Karte-Anna.pdf"}); pr.Place != want ||
		pr.Date != "2026-12-03" || len(pr.Open)+len(pr.Fields) != 0 || pr.Taken || pr.Folder != "Rechnungen/2026" || pr.File != "Muster & Co_2026-12-03_Karte-Anna" {
		t.Errorf("complete: %+v", pr)
	}
	taken := full
	taken.Date, taken.Payment = "2026-02-01", "Hausbank"
	if pr = get("rv-000004", taken); !pr.Taken || pr.Place.File != "Muster & Co_2026-02-01_Hausbank_2.pdf" {
		t.Errorf("taken: %+v", pr)
	}
	taken.Suffix = "_Mahnung"
	if pr = get("rv-000004", taken); pr.Taken || pr.Place.File != "Muster & Co_2026-02-01_Hausbank_Mahnung.pdf" || pr.File != "Muster & Co_2026-02-01_Hausbank" {
		t.Errorf("suffix: %+v", pr)
	}
	for name, tc := range map[string]struct {
		change func(*wire.Values)
		field  string
	}{
		"date":              {func(v *wire.Values) { v.Date = "next week" }, "date"},
		"month of payment":  {func(v *wire.Values) { v.Date = "12.2026" }, "date"},
		"payment":           {func(v *wire.Values) { v.Payment = "Muscheln" }, "payment"},
		"folder":            {func(v *wire.Values) { v.Folder = "Privat/../x" }, "folder"},
		"file name":         {func(v *wire.Values) { v.File = "a/b" }, "file"},
		"sender":            {func(v *wire.Values) { v.Sender = "a/b" }, "sender"},
		"category":          {func(v *wire.Values) { v.Category = "x" }, "category"},
		"outside of window": {func(v *wire.Values) { v.Date = "1901-01-01" }, "date"},
	} {
		v := full
		tc.change(&v)
		if pr := get("rv-000004", v); len(pr.Fields) != 1 || pr.Fields[tc.field] == "" {
			t.Errorf("%s: %+v", name, pr)
		}
	}
	// A date without a day (C133), a folder of its own, the separator of the PC.
	p.UI.ArchiveShownAs = `M:\Archiv`
	pr = get("rv-000004", wire.Values{Category: "steuern", Sender: "Amt", Date: "2026-03-31", MonthOnly: true, Folder: `Privat\Amt`, File: "Brief"})
	if want := (wire.Place{Folder: `Privat\Amt`, File: "Brief.pdf", Full: `M:\Archiv\Privat\Amt\Brief.pdf`, Root: `M:\Archiv`}); pr.Place != want || pr.Folder != `Steuern\2026` || pr.File != "2026-03_Amt_Steuerdokument" {
		t.Errorf("own folder: %+v", pr)
	}
	if !pr.NoDay {
		t.Error("a name set by the user has no day")
	}
	// The box "Only month and year" changes nothing if the name has no day (C145).
	month := wire.Values{Category: "steuern", Sender: "Amt", Date: "2026-03-31"}
	if pr = get("rv-000004", month); pr.NoDay || pr.File != "2026-03-31_Amt_Steuerdokument" {
		t.Errorf("name with a day: %+v", pr)
	}
	old := p.NameTemplates
	p.NameTemplates = map[string]string{}
	for k := range old {
		p.NameTemplates[k] = "{year}-{month}_{label}"
	}
	for _, only := range []bool{false, true} {
		month.MonthOnly = only
		if pr = get("rv-000004", month); !pr.NoDay || pr.File != "2026-03_Steuerdokument" {
			t.Errorf("name without a day, %v: %+v", only, pr)
		}
	}
	month.Date = ""
	if pr = get("rv-000004", month); pr.NoDay {
		t.Errorf("no date yet: %+v", pr)
	}
	p.NameTemplates = old
	// One folder per account: only the user knows it.
	c := p.Categories["konto"]
	c.SeparateBy = config.SeparateByAccount
	p.Categories["konto"] = c
	if pr = get("rv-000004", wire.Values{Category: "konto", Sender: "Bank", Date: "2026-03-31"}); !pr.OnlyUserKnows || len(pr.Fields) != 0 || len(pr.Open) != 1 {
		t.Errorf("folder of an account: %+v", pr)
	}
	if len(u.backend.calls) != 0 {
		t.Errorf("a preview reached the daemon: %+v", u.backend.calls)
	}
}

func TestV1File(t *testing.T) {
	u := newReviewUI(t)
	page, _ := pageOf[wire.Waiting](t, u.v1("GET", "/v1/waiting/rv-000001", nil))
	u.backend.target = "Rechnungen/2026/2026-11-03_Musterwerk_Rechnung.pdf"
	req := wire.FileRequest{Version: page.Version, Values: page.Values, Expect: page.Preview.Place.Full}
	const path = "/v1/waiting/rv-000001/file"

	// As proposed: an approval, and the next document.
	done, _ := pageOf[wire.Done](t, u.v1("POST", path, req))
	if c := u.backend.calls[0]; c.action != pipeline.ActionApprove || c.version != 3 || c.actor != "pc:TEST-PC" {
		t.Errorf("as proposed: %+v", c)
	}
	if done.Message != "scan LI78 •••• 3456.pdf was filed as Rechnungen/2026/2026-11-03_Musterwerk_Rechnung.pdf." || done.Next == nil || done.Next.Page != wire.PageWaiting || done.Next.ID != "rv-000002" {
		t.Errorf("done: %+v", done)
	}
	// Changed by the user: filed with the values, a learned name without a date is mentioned.
	req.Values.File, req.Values.Date = "Strom", "3.11.2026"
	done, _ = pageOf[wire.Done](t, u.v1("POST", path, req))
	if c := u.backend.calls[1]; c.action != pipeline.ActionFile || c.v.Name != "Strom" || c.v.Date != "2026-11-03" || !c.v.LearnScheme || !strings.Contains(done.Message, "has no date") {
		t.Errorf("changed: %+v %+v", c, done)
	}
	// A name with a period of its own is not learned, and the answer says so (C205).
	// The number of this document is for others only if they show it (C219).
	u.backend.texts[fileA] += " Nr. 8123"
	for name, want := range map[string]string{"Strom Oktober 2026": "get the usual name", "2026-11-03_Strom": "", "Strom 2026": "", "Strom 2026 4711": "", "Strom 2026 8123": "only if they show the number"} {
		req.Values.File = name
		done, _ = pageOf[wire.Done](t, u.v1("POST", path, req))
		if note := strings.TrimSpace(done.Message[strings.LastIndex(done.Message, ".pdf.")+5:]); (note == "") != (want == "") || !strings.Contains(note, want) {
			t.Errorf("%s: %q, want %q", name, note, want)
		}
	}
	u.backend.calls = u.backend.calls[:2]
	// Another place than the one on the screen, e.g. because the name was taken meanwhile: nothing is filed.
	u.backend.target = "Rechnungen/2026/2026-11-03_Musterwerk_Rechnung_2.pdf"
	w := u.v1("POST", path, req)
	if e := failureOf(t, w); w.Code != 409 || e.Message != "The target has changed. Check it again." || len(u.backend.calls) != 2 {
		t.Errorf("other target: %d %+v", w.Code, e)
	}
	req.Expect = ""
	if w := u.v1("POST", path, req); w.Code != 400 {
		t.Errorf("without a target: %d", w.Code)
	}
	// The window shows a masked path; it stands for the same place.
	u.backend.target = "Bank/LI78 9999 9000 0001 2345 6/x.pdf"
	req.Expect = "/Volumes/Archiv/Bank/LI78 •••• 3456/x.pdf"
	if w := u.v1("POST", path, req); w.Code != 200 || strings.Contains(w.Body.String(), "9000 0001") {
		t.Errorf("masked: %d %s", w.Code, w.Body)
	}
}

func TestV1Actions(t *testing.T) {
	u := newFileUI(t)
	last := func() call { return u.backend.calls[len(u.backend.calls)-1] }
	done, _ := pageOf[wire.Done](t, u.v1("POST", "/v1/waiting/rv-000001/unfile", wire.VersionRequest{Version: 3}))
	if c := last(); c.action != pipeline.ActionUnfile || c.version != 3 || c.actor != "pc:TEST-PC" || done.Next.ID != "rv-000002" {
		t.Errorf("unfile: %+v %+v", c, done)
	}
	done, _ = pageOf[wire.Done](t, u.v1("POST", "/v1/waiting/rv-000003/reopen", wire.VersionRequest{Version: 2}))
	if c := last(); c.action != pipeline.ActionReopen || done.Next.ID != "rv-000003" {
		t.Errorf("reopen: %+v %+v", c, done)
	}

	u.backend.bulk = pipeline.BulkResult{Done: []pipeline.ResolveResult{{}}, Failed: "rv-000002", Err: control.Errorf(control.CodeConflict, "This item changed. Review again.")}
	items := wire.ApproveRequest{Items: []wire.ItemVersion{{ID: "rv-000001", Version: 3, Expect: "x"}, {ID: "rv-000002", Version: 1, Expect: "x"}}}
	done, _ = pageOf[wire.Done](t, u.v1("POST", "/v1/waiting/approve", items))
	if c := last(); !reflect.DeepEqual(c.ids, []string{"rv-000001", "rv-000002"}) || !reflect.DeepEqual(c.versions, []int64{3, 1}) ||
		done.Message != "1 document was filed. Stopped at rv-000002: This item changed. Review again." || done.Tone != wire.ToneWarning || done.Filed != 1 {
		t.Errorf("approve: %+v %+v", c, done)
	}
	n := len(u.backend.calls)
	if w := u.v1("POST", "/v1/waiting/approve", wire.ApproveRequest{}); w.Code != 422 {
		t.Errorf("nothing selected: %d", w.Code)
	}
	if w := u.v1("POST", "/v1/waiting/approve", wire.ApproveRequest{Items: make([]wire.ItemVersion, 51)}); w.Code != 422 {
		t.Errorf("too many: %d", w.Code)
	}
	if w := u.v1("POST", "/v1/waiting/approve", wire.ApproveRequest{Items: []wire.ItemVersion{{ID: "x"}}}); w.Code != 400 {
		t.Errorf("no ID: %d", w.Code)
	}
	u.backend.view.Policy.Runtime.Mode = config.ModeLive
	if w := u.v1("POST", "/v1/waiting/approve", items); w.Code != 409 || len(u.backend.calls) != n {
		t.Errorf("live: %d", w.Code)
	}

	done, _ = pageOf[wire.Done](t, u.v1("POST", "/v1/documents/"+fileC+"/correct", wire.VersionRequest{Version: 1}))
	if c := last(); c.id != fileC || c.action != "correct" || done.Next.ID != "rv-000001" {
		t.Errorf("correct: %+v %+v", c, done)
	}
	done, _ = pageOf[wire.Done](t, u.v1("POST", "/v1/documents/"+fileE+"/confirm", wire.ConfirmRequest{Version: 31, Values: wire.Values{Category: "steuern", Sender: " Amt ", Date: "2026-03-31", MonthOnly: true, Learn: true}}))
	if c := last(); c.confirm != (pipeline.ConfirmValues{Category: "steuern", Issuer: "Amt", Date: "2026-03", LearnScheme: true}) || c.version != 31 || !strings.HasPrefix(done.Message, "Confirmed") {
		t.Errorf("confirm: %+v %+v", c, done)
	}

	rule := wire.RuleRequest{Rule: wire.RuleValues{Category: "rechnung", Sender: "Musterwerk", Use: []string{"iban"}, Phrases: []string{"Strom"}, Order: 100}, Accept: true}
	u.backend.draft = pipeline.RuleDraft{ID: "r-0009"}
	done, _ = pageOf[wire.Done](t, u.v1("POST", "/v1/waiting/rv-000001/rule", rule))
	if c := u.backend.rules[0]; !c.accept || c.in.Proposed || c.in.Issuer != "Musterwerk" || c.in.Priority != 100 || c.actor != "pc:TEST-PC" || done.Next.ID != "r-0009" {
		t.Errorf("rule: %+v %+v", c, done)
	}
	u.backend.err = pipeline.FieldErrors{"issuer": "x", "priority": "y"}
	if e := failureOf(t, u.v1("POST", "/v1/waiting/rv-000001/rule", rule)); e.Fields["sender"] != "x" || e.Fields["order"] != "y" || !strings.Contains(e.Message, "rule was not created") {
		t.Errorf("refused rule: %+v", e)
	}
}

func TestV1Files(t *testing.T) {
	u := newDocumentsUI(t)
	if w := u.v1("GET", "/v1/documents/"+fileA+"/pages/1", nil); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Body.String() != "png 1" {
		t.Errorf("image: %d", w.Code)
	}
	u.backend.document = filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(u.backend.document, []byte("%PDF"), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(u.backend.document, time.Time{}, time.Date(2024, 3, 5, 9, 30, 0, 0, time.UTC))
	if w := u.v1("GET", "/v1/documents/"+fileA+"/original", nil); w.Header().Get("Last-Modified") != "Tue, 05 Mar 2024 09:30:00 GMT" { // C235
		t.Errorf("the time of the document: %v", w.Header())
	}
	if w := u.v1("GET", "/v1/documents/"+fileA+"/original", nil); w.Code != 200 || w.Body.String() != "%PDF" || w.Header().Get("Content-Type") != "application/octet-stream" || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("original: %d %v", w.Code, w.Header())
	}
	all, some := u.v1("GET", "/v1/documents.csv", nil), u.v1("GET", "/v1/documents.csv?category=rechnung", nil)
	if a, b := strings.Count(all.Body.String(), "\r\n"), strings.Count(some.Body.String(), "\r\n"); all.Code != 200 || a != 5 || b != 2 {
		t.Errorf("csv: %d, %d and %d lines", all.Code, a, b)
	}
	if w := u.v1("GET", "/v1/documents.csv?from=x", nil); w.Code != 422 || failureOf(t, w).Code != wire.CodeFields {
		t.Errorf("csv with a wrong filter: %d", w.Code)
	}
	// Sorting: the direction is a filter of its own.
	names := func(q string) (out []string) {
		b, _ := pageOf[wire.Documents](t, u.v1("GET", "/v1/documents"+q, nil))
		for _, r := range b.Rows {
			out = append(out, r.Name)
		}
		return out
	}
	up, down := names("?sort=name&desc=0"), names("?sort=name&desc=1")
	if len(up) != 4 || up[0] != down[3] || up[3] != down[0] {
		t.Errorf("sorted: %v and %v", up, down)
	}
	if def := names(""); def[0] != "neu.pdf" {
		t.Errorf("newest first: %v", def)
	}
}

// examples are one answer per page and state. They are compared with internal/wire/testdata, which
// the tests of the window show (C137 §6).
var examples = []struct {
	name, method, path string
	page               any
	ui                 func(t *testing.T) *testUI
	body               any
}{
	{"hello", "GET", "/v1/hello", new(wire.Envelope[wire.Hello]), newReviewUI, nil},
	{"dashboard", "GET", "/v1/dashboard", new(wire.Envelope[wire.Dashboard]), exampleDashboard, nil},
	{"dashboard_empty", "GET", "/v1/dashboard", new(wire.Envelope[wire.Dashboard]), newTestUI, nil},
	{"dashboard_stopped", "GET", "/v1/dashboard", new(wire.Envelope[wire.Dashboard]), func(t *testing.T) *testUI {
		u := exampleDashboard(t)
		u.backend.view.Halted = &pipeline.HaltState{Reason: pipeline.HaltCircuitBreaker, Since: "2026-12-07T08:30:00.000Z"}
		return u
	}, nil},
	{"waiting", "GET", "/v1/waiting/rv-000001", new(wire.Envelope[wire.Waiting]), newReviewUI, nil},
	{"waiting_no_date", "GET", "/v1/waiting/rv-000002", new(wire.Envelope[wire.Waiting]), newReviewUI, nil},
	{"waiting_unfiled", "GET", "/v1/waiting/rv-000003", new(wire.Envelope[wire.Waiting]), newReviewUI, nil},
	{"waiting_payment", "GET", "/v1/waiting/rv-000001", new(wire.Envelope[wire.Waiting]), func(t *testing.T) *testUI {
		u := newReviewUI(t)
		invoices(u).UI.ArchiveShownAs = `M:\Archiv`
		u.exec(`UPDATE review_items SET reason = 'payment_open', fields = '["date"]', proposal_json = ? WHERE id = 'rv-000001'`,
			`{"method":"archive","category":"rechnung","issuer":"Muster & Co","payment":"Hausbank","due_date":"2026-12-05"}`)
		return u
	}, nil},
	{"waiting_similar", "GET", "/v1/waiting/rv-000001", new(wire.Envelope[wire.Waiting]), similarUI, nil},
	{"waiting_dry_run", "GET", "/v1/waiting/rv-000004", new(wire.Envelope[wire.Waiting]), func(t *testing.T) *testUI {
		u := newReviewUI(t)
		u.backend.view.Policy.Runtime.Mode = config.ModeDryRun
		return u
	}, nil},
	{"places", "GET", "/v1/waiting/rv-000001/places", new(wire.Envelope[wire.Places]), placesUI, nil},
	{"preview", "POST", "/v1/waiting/rv-000002/preview", new(wire.Envelope[wire.Preview]), newReviewUI,
		wire.PreviewRequest{Values: wire.Values{Category: "steuern", Sender: "Anna", Date: "3.12.2026", File: "a/b"}}},
	{"documents", "GET", "/v1/documents?sort=name&desc=0", new(wire.Envelope[wire.Documents]), newDocumentsUI, nil},
	{"documents_problem", "GET", "/v1/documents?from=soon", new(wire.Envelope[wire.Documents]), newDocumentsUI, nil},
	{"document", "GET", "/v1/documents/" + fileA, new(wire.Envelope[wire.Document]), trailUI, nil},
	{"document_filed", "GET", "/v1/documents/" + fileC, new(wire.Envelope[wire.Document]), newDocumentsUI, nil},
	{"bin", "GET", "/v1/bin", new(wire.Envelope[wire.Bin]), trashUI, nil},
	{"document_trash", "GET", "/v1/documents/" + fileA, new(wire.Envelope[wire.Document]), trashUI, nil},
	{"document_confirm", "GET", "/v1/documents/" + fileE, new(wire.Envelope[wire.Document]), newFileUI, nil},
	{"rule_draft", "GET", "/v1/waiting/rv-000001/rule", new(wire.Envelope[wire.RuleDraft]), func(t *testing.T) *testUI {
		u := newReviewUI(t)
		u.backend.draft = pipeline.RuleDraft{RuleInput: pipeline.RuleInput{Category: "rechnung", Issuer: "Musterwerk", Priority: 100, Phrases: []string{"Strom"}},
			Suggested: true, Checked: true, ID: "r-0009", Matches: 4, Changed: 1, DateOpen: true,
			Changes: []pipeline.RuleChange{{FileID: fileC, Name: "alt.pdf", Category: "steuern", Issuer: "Anna"}},
			Conditions: []pipeline.RuleCondition{{Key: pipeline.CondIBAN, Value: "CH1299999000000654321", Used: true}, {Key: pipeline.CondSender, Value: "Musterwerk Energie AG"},
				{Key: pipeline.CondTerm + "Rechnung", Value: "Rechnung", Used: true}}}
		return u
	}, nil},
	{"rules", "GET", "/v1/rules", new(wire.Envelope[wire.Rules]), exampleRules, nil},
	{"rule", "GET", "/v1/rules/r-0002", new(wire.Envelope[wire.Rule]), exampleRules, nil},
	{"settings", "GET", "/v1/settings", new(wire.Envelope[wire.Settings]), func(t *testing.T) *testUI {
		u := newFileUI(t)
		l, err := config.Parse(configs.PolicyExample)
		if err != nil {
			t.Fatal(err)
		}
		v := &u.backend.view
		v.Policy, v.Fingerprint = l.Policy, strings.Repeat("f", 64)
		v.FingerprintOf = config.FingerprintInput{PolicySHA256: strings.Repeat("5", 64), Provider: "ollama", Model: "gemma4:12b", TidysafeVersion: "v-test"}
		return u
	}, nil},
	{"log", "GET", "/v1/log", new(wire.Envelope[wire.Log]), exampleLog, nil},
	{"technical", "GET", "/v1/log/technical?event=error", new(wire.Envelope[wire.Technical]), exampleLog, nil},
	{"error_fields", "POST", "/v1/waiting/rv-000001/unfile", new(wire.Failure), func(t *testing.T) *testUI {
		u := newReviewUI(t)
		u.backend.err = pipeline.FieldErrors{"issuer": "needs at least one letter or digit"}
		return u
	}, wire.VersionRequest{Version: 3}},
	{"summary", "GET", "/v1/summary?after=5", new(wire.Summary), exampleDashboard, nil},
	{"anchor", "GET", "/v1/anchor?seq=12", new(wire.Anchor), newReviewUI, nil},
}

func exampleDashboard(t *testing.T) *testUI {
	u := newDocumentsUI(t)
	u.backend.view.Policy.UI.Since.MaxRows = 20
	u.event(40, "2026-12-07T08:10:00.000Z", "review_created", fileA, `{"review_id":"rv-000001"}`)
	u.event(41, "2026-12-07T08:11:00.000Z", "action_result", fileC, `{"op":"file","status":"ok"}`)
	u.event(42, "2026-12-07T08:12:00.000Z", "mode_changed", "", `{"from":"dry_run","to":"supervised"}`)
	u.meta("last_seen_seq", "24")
	u.meta("last_seen_at", "2026-12-06T18:00:00.000Z")
	u.meta("last_seq", "42")
	u.meta("last_hash", strings.Repeat("7", 64))
	u.exec(`INSERT INTO attention(kind, severity, since, detail, seq) VALUES
		('llm_unavailable', 'warning', '2026-12-07T07:00:00.000Z', 'timeout', 1), ('file_blocked', 'critical', '2026-12-07T09:00:00.000Z', NULL, 2)`)
	u.backend.view.Counts = map[string]int{"file_blocked": 2}
	return u
}

func exampleRules(t *testing.T) *testUI {
	u := newFileUI(t)
	c, err := rules.Parse([]byte(testRules), map[string]bool{"rechnung": true, "steuern": true})
	if err != nil {
		t.Fatal(err)
	}
	u.backend.view.Rules = c.File.Rules
	u.exec(`INSERT INTO rule_hits(rule_id, hits, last_hit) VALUES ('r-0002', 12, '2026-12-07T08:00:00.000Z')`)
	u.event(50, "2026-12-07T08:00:00.000Z", "classification", fileA, `{"method":"rule","rule_id":"r-0002"}`)
	return u
}

func exampleLog(t *testing.T) *testUI {
	u := exampleDashboard(t)
	u.event(43, "2026-12-07T08:13:00.000Z", "run_finished", "", `{"duration_ms":6400,"counts":{"filed":1,"review":1,"duplicate":1}}`)
	u.event(44, "2026-12-07T08:14:00.000Z", "error", fileB, `{"code":"extraction_failed"}`)
	v := &u.backend.view
	v.ModelDigest, v.DiskFreeMB = "sha256:0123456789abcdef0123", 812*1024
	v.Health = map[string]pipeline.ComponentHealth{"llm": {Known: true, Detail: "timeout"}, "disk": {Known: true, OK: true}}
	return u
}

func TestExamples(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range examples {
		t.Run(e.name, func(t *testing.T) {
			u := e.ui(t)
			w := u.v1(e.method, e.path, e.body)
			d := json.NewDecoder(bytes.NewReader(w.Body.Bytes()))
			d.DisallowUnknownFields()
			if err := d.Decode(e.page); err != nil || w.Code != http.StatusOK && !strings.HasPrefix(e.name, "error") {
				t.Fatalf("%d %v: %s", w.Code, err, w.Body)
			}
			var got bytes.Buffer
			enc := json.NewEncoder(&got)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			if err := enc.Encode(e.page); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(got.String(), "9000 0001") || strings.Contains(got.String(), "LI7899999") || strings.Contains(got.String(), "CH1299999") {
				t.Error("an IBAN is shown")
			}
			name := e.name + ".json"
			if os.Getenv("TIDYSAFE_EXAMPLES") != "" {
				if err := os.WriteFile(filepath.Join("..", "wire", "testdata", name), got.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := testdata.Files.ReadFile(name)
			if err != nil || !bytes.Equal(want, got.Bytes()) {
				t.Errorf("the example differs (%v); if this is right: TIDYSAFE_EXAMPLES=1 go test ./internal/api -run TestExamples\n%s", err, got.Bytes())
			}
		})
		seen[e.name+".json"] = true
	}
	entries, err := testdata.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range entries {
		if !seen[f.Name()] {
			t.Errorf("%s belongs to no example", f.Name())
		}
	}
}

func TestTypedDate(t *testing.T) {
	for in, want := range map[string]string{"3.12.2026": "2026-12-03", " 03.12.2026 ": "2026-12-03", "3. 1. 2026": "2026-01-03", "12.2026": "2026-12", "7/2026": "2026-07",
		"2026-12-03": "2026-12-03", "3.12.26": "3.12.26", "": "", "x": "x"} {
		if got := typedDate(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
