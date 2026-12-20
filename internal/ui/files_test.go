package ui

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

func (f *fakeBackend) CorrectFile(_ context.Context, id string, version int64, actor string) (pipeline.UndoResult, error) {
	f.calls = append(f.calls, call{id: id, action: "correct", version: version, actor: actor})
	return pipeline.UndoResult{ReviewID: "rv-000001"}, f.err
}

func (f *fakeBackend) ConfirmFile(_ context.Context, id string, version int64, v pipeline.ConfirmValues, actor string) (pipeline.ConfirmResult, error) {
	f.calls = append(f.calls, call{id: id, action: "confirm", version: version, actor: actor, confirm: v})
	return f.confirmed, f.err
}

var fileE = strings.Repeat("e", 64) // added to the archive by the user, only tracked

// newFileUI adds a tracked file to the review fixtures. fileC is an archived reference.
func newFileUI(t *testing.T) *testUI {
	u := newReviewUI(t)
	u.exec(`INSERT INTO files(file_id, first_seen, original_name, type, status, root, rel_path, last_seq) VALUES (?, '', 'x.pdf', 'pdf', 'archived', 'archive_root', 'Rechnungen/2025/Strom 2025-11-03 LI78 9999 9000 0001 2345 6.pdf', 31)`, fileE)
	u.event(31, "2026-12-07T08:00:00.000Z", "archive_added", fileE, `{"to":{"root":"archive_root","path":"Rechnungen/2025/Strom <b>.pdf"},"ino":7,"trigger":"archive_sync"}`)
	return u
}

func TestFilePage(t *testing.T) {
	u := newFileUI(t)
	u.backend.texts[fileC] = "IBAN CH12 9999 9000 0006 5432 1"
	u.event(32, "2026-12-07T08:01:00.000Z", "review_resolved", fileC,
		`{"review_id":"rv-000003","action":"file","values":{"category":"steuern","issuer":"<i>Anna</i>","date":"2026-10-01"},"note":"an LI78 9999 9000 0001 2345 6","hash":"`+fileA+`"}`)
	w := u.page("/documents/" + fileC)
	body, plain := w.Body.String(), text(w)
	for _, want := range []string{"Documents › Document", "2026-10-01_Anna_Brief.pdf", "Original name alt.pdf", "Filed as /Volumes/Archiv/Privat/Briefe/2026/2026-10-01_Anna_Brief.pdf",
		"IBAN CH12 •••• 4321", "Recognized By you", "File ID " + fileC, "2026-12-07 09:01:00 review_resolved filed by you: steuern · &lt;i&gt;Anna&lt;/i&gt; · 2026-10-01 (rv-000003)",
		"an LI78 •••• 3456", fileA} {
		if w.Code != 200 || !strings.Contains(plain, want) {
			t.Errorf("file page lacks %q (%d)", want, w.Code)
		}
	}
	if strings.Contains(body, "<i>") || strings.Contains(body, "9000 0001") || strings.Contains(body, "style=") || strings.Contains(body, "/confirm") {
		t.Error("markup, IBAN, inline style, or Confirm for a reference")
	}
	if !strings.Contains(body, `action="/documents/`+fileC+`/correct"`) || !strings.Contains(body, `name="version" value="1"`) {
		t.Error("no Correct button")
	}
	if t.Failed() {
		t.Log(plain)
	}
	if !strings.Contains(u.page("/documents/"+fileC+"?reveal=1").Body.String(), "CH1299999000000654321") {
		t.Error("reveal=1 does not reveal")
	}

	// In review: the item, how it was classified, the pages; no actions here.
	body = u.page("/documents/" + fileB).Body.String()
	if !strings.Contains(body, `<a href="/waiting/rv-000002">`) || !strings.Contains(body, `Like an earlier document of this sender: <a href="/documents/`+fileC+`">2026-10-01_Anna_Brief.pdf</a>`) ||
		strings.Contains(body, "<form") {
		t.Error("file in review")
	}
	if b := u.page("/documents/" + fileA).Body.String(); !strings.Contains(b, "/preview/5.png") || strings.Contains(b, "/preview/6.png") || !strings.Contains(b, "First 5 of 7 pages") {
		t.Error("preview")
	}

	// Only tracked: the form with what folder and name say.
	body = u.page("/documents/" + fileE).Body.String()
	for _, want := range []string{`/confirm"`, `name="version" value="31"`, `<option value="rechnung" selected>`, `value="2025-11-03"`, "only knows that the file is there",
		"/preview/1.png", "you added Rechnungen/2025/Strom &lt;b&gt;.pdf"} {
		if !strings.Contains(body, want) {
			t.Errorf("tracked file lacks %s", want)
		}
	}
	if strings.Contains(body, "/preview/2.png") || strings.Contains(body, "9000 0001") {
		t.Error("tracked file: pages or IBAN")
	}

	for _, id := range []string{strings.Repeat("0", 64), "x", strings.ToUpper(fileA), fileA + "%27"} {
		if w := u.page("/documents/" + id); w.Code != 404 {
			t.Errorf("%s: %d", id, w.Code)
		}
	}
	if w := u.do("GET", "/documents/"+fileC, "", "", nil); w.Code != 401 {
		t.Errorf("without login: %d", w.Code)
	}

	// Dry run: nothing can be corrected, but a file can be confirmed. Stopped: neither.
	u.backend.view.Policy.Runtime.Mode = config.ModeDryRun
	if b := u.page("/documents/" + fileE).Body.String(); strings.Count(b, " disabled>") != 1 || !strings.Contains(b, "Dry run: nothing moves.") {
		t.Error("dry run")
	}
	u.backend.view.KillSwitch = true
	if b := u.page("/documents/" + fileE).Body.String(); strings.Count(b, "<button")-strings.Count(b, `class="copy"`) != strings.Count(b, " disabled>") { // Copy changes nothing
		t.Error("buttons enabled under the kill switch")
	}
	u.backend.db = nil
	if w := u.page("/documents/" + fileE); w.Code != 503 {
		t.Errorf("without an index: %d", w.Code)
	}
}

func TestFileActions(t *testing.T) {
	u := newFileUI(t)
	correct, confirm := "/documents/"+fileC+"/correct", "/documents/"+fileE+"/confirm"
	form := func() url.Values {
		return url.Values{"version": {"31"}, "category": {"rechnung"}, "issuer": {" Muster & Co "}, "date": {"2025-11-03"}, "learn_scheme": {"1"}}
	}
	last := func() call { return u.backend.calls[len(u.backend.calls)-1] }

	path, body := u.shownFlash(u.submit(correct, url.Values{"version": {"1"}}))
	if c := last(); path != "/waiting/rv-000001" || !strings.Contains(body, "back in review") || c.action != "correct" || c.id != fileC || c.version != 1 || c.actor != "ui:admin" {
		t.Errorf("correct: %s %+v", path, c)
	}
	u.backend.confirmed = pipeline.ConfirmResult{Recognizable: true}
	path, body = u.shownFlash(u.submit(confirm, form()))
	want := pipeline.ConfirmValues{Category: "rechnung", Issuer: "Muster & Co", Date: "2025-11-03", LearnScheme: true}
	if c := last(); path != "/documents/"+fileE || !strings.Contains(body, "now knows this sender") || c.confirm != want || c.version != 31 || c.actor != "ui:admin" {
		t.Errorf("confirm: %s %+v", path, c)
	}
	u.backend.confirmed = pipeline.ConfirmResult{NoDate: true}
	if _, body = u.shownFlash(u.submit(confirm, form())); !strings.Contains(body, "cannot recognize the sender") || !strings.Contains(body, "The learned name has no date") {
		t.Error("warnings missing")
	}

	for _, c := range []struct {
		err  error
		code int
		want string
	}{
		{control.Errorf(control.CodeConflict, "This file changed. Look at it again."), 409, "This file changed. Look at it again."},
		{pipeline.FieldErrors{"issuer": "letters <x>"}, 422, "letters &lt;x&gt;"},
		{control.Errorf(control.CodeKillSwitch, "kill switch present"), 423, "Resume TidySafe on the Mac first."},
		{context.DeadlineExceeded, 504, "still carried out"},
	} {
		u.backend.err = c.err
		w := u.submit(confirm, form())
		if b := w.Body.String(); w.Code != c.code || !strings.Contains(b, c.want) || !strings.Contains(b, `value="Muster &amp; Co"`) || !strings.Contains(b, `value="1" checked`) {
			t.Errorf("confirm, %v: %d", c.err, w.Code)
		}
		if w := u.submit(correct, url.Values{"version": {"1"}}); w.Code != c.code {
			t.Errorf("correct, %v: %d", c.err, w.Code)
		}
	}
	u.backend.err = nil

	n := len(u.backend.calls)
	good := form()
	good.Set("csrf", u.csrfToken("admin", confirm, u.clk.Now()))
	if w := u.do("POST", confirm, "", "", good); w.Code != 401 {
		t.Errorf("no login: %d", w.Code)
	}
	if w := u.do("POST", "/documents/"+fileE+"/correct", "admin", testPassword, good); w.Code != 403 {
		t.Errorf("token of another action: %d", w.Code)
	}
	if w := u.submit("/documents/"+strings.Repeat("0", 64)+"/correct", nil); w.Code != 404 {
		t.Errorf("unknown file: %d", w.Code)
	}
	u.backend.view.Halted = &pipeline.HaltState{Reason: "circuit_breaker"}
	for _, p := range []string{correct, confirm} {
		if w := u.submit(p, form()); w.Code != 423 {
			t.Errorf("%s while halted: %d", p, w.Code)
		}
	}
	if len(u.backend.calls) != n {
		t.Error("a refused request reached the daemon")
	}
}

// The summary of a document: its full path, or the one TidySafe would give it (§18.5, C46).
func TestFileOutcome(t *testing.T) {
	u := newFileUI(t)
	p := u.backend.view.Policy
	has := func(id, want string) {
		t.Helper()
		if w := u.page("/documents/" + id); w.Code != 200 || !strings.Contains(text(w), want) {
			t.Errorf("%.4s lacks %q: %d %s", id, want, w.Code, text(w))
		}
	}
	has(fileC, "Filed as /Volumes/Archiv/Privat/Briefe/2026/2026-10-01_Anna_Brief.pdf")
	p.UI.ArchiveShownAs = `M:\Archiv\`
	has(fileC, `Filed as M:\Archiv\Privat\Briefe\2026\2026-10-01_Anna_Brief.pdf`)

	// Still in the inbox (dry run): the target of the last decision.
	u.event(40, "2026-12-07T09:00:00.000Z", "decision", fileD, `{"decision":"file","reason":"rule_match","mode":"dry_run"}`)
	u.event(41, "2026-12-07T09:00:00.000Z", "action_intent", fileD, `{"op":"file","dst":{"root":"archive_root","path":"Bank/Anna 001/2026/2026-11_Kontoauszug.pdf"},"mode":"dry_run"}`)
	has(fileD, `Would be filed as M:\Archiv\Bank\Anna 001\2026\2026-11_Kontoauszug.pdf`)
	// In review: as far as it is known, with the way there.
	u.event(42, "2026-12-07T09:00:00.000Z", "decision", fileB, `{"decision":"review","reason":"no_date"}`)
	has(fileB, `Would be filed as M:\Archiv\Privat\Briefe\‹year›\‹date›_Anna_Steuerdokument.pdf Please add date Open it to decide`)
	// Nothing decided yet.
	if s := text(u.page("/documents/" + fileA)); strings.Contains(s, "Would be filed") {
		t.Errorf("outcome without a decision: %s", s)
	}
}
