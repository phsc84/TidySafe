package ui

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

type saveCall struct{ text, version, actor string }

var testSaves []saveCall // reset by each test

// follow returns the page a redirect leads to, with its message.
func (u *testUI) follow(w *httptest.ResponseRecorder) string {
	u.t.Helper()
	_, body := u.shownFlash(w)
	return body
}

func (f *fakeBackend) SaveRules(_ context.Context, text []byte, version, actor string) (pipeline.RulesSaved, error) {
	testSaves = append(testSaves, saveCall{string(text), version, actor})
	if f.saveErr != nil {
		return pipeline.RulesSaved{Check: pipeline.CheckRulesText(f.view.Policy, text)}, f.saveErr
	}
	return f.saved, nil
}

const editRules = "version: 1\nrules:\n  - id: r-0007\n    enabled: true\n    priority: 100\n    match: { field: text_head, contains: \"Musterwerk\" }\n    set: { category: rechnung, issuer: Musterwerk }\n"

// The rules editor (§14.5, C107).
func TestRulesEditor(t *testing.T) {
	u := newReviewUI(t)
	testSaves = nil
	dir := t.TempDir()
	u.backend.view.Policy.Paths.RulesRepo = dir
	if err := os.WriteFile(filepath.Join(dir, pipeline.RulesFile), []byte(editRules), 0o600); err != nil {
		t.Fatal(err)
	}
	_, version, _ := pipeline.ReadRules(u.backend.view.Policy)

	if b := u.page("/rules").Body.String(); !strings.Contains(b, `href="/rules/edit"`) {
		t.Error("no way to the editor")
	}
	w := u.page("/rules/edit")
	body := w.Body.String()
	for _, want := range []string{`name="version" value="` + version + `"`, "Next free rule ID: <code>r-0008</code>", `contains: &#34;Musterwerk&#34;`,
		`name="action" value="check"`, `name="action" value="save"`, "Rules › Edit rules.yaml", "LANG=en_US.UTF-8 vim"} {
		if w.Code != 200 || !strings.Contains(text(w)+body, want) {
			t.Errorf("editor lacks %s (%d)", want, w.Code)
		}
	}

	form := func(action, rules string) url.Values {
		return url.Values{"action": {action}, "text": {rules}, "version": {version}}
	}
	// Check: the problems with their line, the text kept, nothing stored.
	bad := strings.Replace(editRules, "priority: 100", "priority: 100\n    prority: 1", 1)
	w = u.submit("/rules/edit", form("check", strings.ReplaceAll(bad, "\n", "\r\n")))
	if p := text(w); w.Code != 422 || !strings.Contains(p, "1 problem: line 6:") || !strings.Contains(p, "prority") || !strings.Contains(w.Body.String(), "prority: 1\n") {
		t.Errorf("check of a faulty text: %d %s", w.Code, p)
	}
	if w = u.submit("/rules/edit", form("check", editRules)); w.Code != 200 || !strings.Contains(text(w), "Valid: 1 rule. Nothing is saved") {
		t.Errorf("check: %d %s", w.Code, text(w))
	}
	if len(testSaves) != 0 {
		t.Error("Check saved")
	}

	// Save: as the daemon answers.
	next := strings.Replace(editRules, "priority: 100", "priority: 90", 1)
	u.backend.saved = pipeline.RulesSaved{Commit: "8e1f2a0123456789", Changed: []string{"r-0007"}}
	w = u.submit("/rules/edit", form("save", next))
	if w.Code != 303 || w.Header().Get("Location") != "/rules" || len(testSaves) != 1 || testSaves[0] != (saveCall{next, version, "ui:admin"}) {
		t.Fatalf("save: %d %v %+v", w.Code, w.Header(), testSaves)
	}
	if !strings.Contains(u.follow(w), "Saved, commit 8e1f2a0.") {
		t.Error("no message after saving")
	}
	u.backend.saved = pipeline.RulesSaved{Unchanged: true}
	if w = u.submit("/rules/edit", form("save", editRules)); w.Code != 303 || !strings.Contains(u.follow(w), "Nothing changed.") {
		t.Errorf("unchanged: %d", w.Code)
	}
	u.backend.saveErr = pipeline.ErrRulesInvalid
	if w = u.submit("/rules/edit", form("save", bad)); w.Code != 422 || !strings.Contains(text(w), "Nothing was saved") || !strings.Contains(w.Body.String(), "prority: 1") {
		t.Errorf("faulty save: %d", w.Code)
	}
	u.backend.saveErr = control.Errorf(control.CodeConflict, "rules.yaml changed meanwhile; reload the page")
	if w = u.submit("/rules/edit", form("save", next)); w.Code != 409 || !strings.Contains(text(w), "changed meanwhile") || !strings.Contains(w.Body.String(), "priority: 90") {
		t.Errorf("changed meanwhile: %d", w.Code)
	}
	u.backend.saveErr = errors.New("boom")
	if w = u.submit("/rules/edit", form("save", next)); w.Code != 500 || !strings.Contains(text(w), "Nothing was saved; see the log") {
		t.Errorf("failure: %d", w.Code)
	}

	// Stopped: Check still works, Save is refused before it reaches the daemon.
	u.backend.saveErr = nil
	n := len(testSaves)
	u.backend.view.KillSwitch = true
	if w = u.submit("/rules/edit", form("check", editRules)); w.Code != 200 {
		t.Errorf("check while stopped: %d", w.Code)
	}
	if w = u.submit("/rules/edit", form("save", next)); w.Code != 423 || len(testSaves) != n || !strings.Contains(w.Body.String(), `value="save" disabled`) {
		t.Errorf("save while stopped: %d", w.Code)
	}
	u.backend.view.KillSwitch = false

	// The form may be larger than elsewhere (256 KiB), and a foreign action is refused.
	big := editRules + "# " + strings.Repeat("x", 100<<10) + "\n"
	if w = u.submit("/rules/edit", form("check", big)); w.Code != 200 {
		t.Errorf("100 KiB: %d", w.Code)
	}
	if w = u.submit("/rules/edit", form("delete", next)); w.Code != 400 {
		t.Errorf("unknown action: %d", w.Code)
	}
}
