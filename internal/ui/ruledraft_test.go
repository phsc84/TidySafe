package ui

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

type ruleCall struct {
	id, actor string
	in        pipeline.RuleInput
	accept    bool
}

func (f *fakeBackend) DraftRule(_ context.Context, id string, in pipeline.RuleInput) (pipeline.RuleDraft, error) {
	f.rules = append(f.rules, ruleCall{id: id, in: in})
	return f.draft, f.err
}

func (f *fakeBackend) CreateRule(_ context.Context, id string, in pipeline.RuleInput, accept bool, actor string) (pipeline.RuleDraft, error) {
	f.rules = append(f.rules, ruleCall{id: id, in: in, accept: accept, actor: actor})
	return f.draft, f.err
}

// The rule page (§14.2, §18.5): conditions by key, nothing stored by a check, created as checked.
func TestRuleDraft(t *testing.T) {
	u := newReviewUI(t)
	const path = "/waiting/rv-000001/rule"
	if b := u.page("/waiting/rv-000001").Body.String(); !strings.Contains(b, `href="`+path+`"`) {
		t.Error("no way to the rule page")
	}
	u.backend.draft = pipeline.RuleDraft{RuleInput: pipeline.RuleInput{Category: "rechnung", Issuer: "Musterwerk <b>", Priority: 100, Phrases: []string{"Strom"}},
		Suggested: true, Checked: true, ID: "r-0009", Matches: 4, Changed: 1, DateOpen: true,
		Changes: []pipeline.RuleChange{{FileID: fileC, Name: "<i>alt</i>.pdf", Category: "steuern", Issuer: "Anna"}},
		Conditions: []pipeline.RuleCondition{{Key: pipeline.CondIBAN, Value: "CH1299999000000654321", Used: true}, {Key: pipeline.CondSender, Value: "Musterwerk Energie AG"},
			{Key: pipeline.CondTerm + "Rechnung", Value: "Rechnung", Used: true}}}
	w := u.page(path)
	body, plain := w.Body.String(), text(w)
	for _, want := range []string{"documents of several kinds", "the sender&#39;s IBAN CH12 •••• 4321", "“Musterwerk Energie AG”", "a word of the category Rechnung",
		"It decides this document.", "no clear date", "It also applies to 4 documents", "1 of your archived documents would be treated differently", "&lt;i&gt;alt&lt;/i&gt;.pdf Steuerdokument Anna", "Create rule r-0009"} {
		if w.Code != 200 || !strings.Contains(plain, want) {
			t.Errorf("page lacks %q (%d): %s", want, w.Code, plain)
		}
	}
	if strings.Contains(body, "654321") || strings.Contains(body, "style=") || strings.Contains(body, "<i>") {
		t.Error("IBAN, inline style or markup")
	}
	for _, want := range []string{`name="use" value="iban" checked`, `name="use" value="sender">`, `<input type="hidden" name="use" value="term:Rechnung">`, `name="accept" value="1" required`, `<input type="hidden" name="p" value="Strom">`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	if c := u.backend.rules[0]; !c.in.Proposed || c.actor != "" {
		t.Errorf("first look: %+v", c)
	}
	u.page(path + "?category=steuern&issuer=+Amt+&use=sender&p=Bescheid&p=&p=x&p=zuviel&priority=50")
	if c := u.backend.rules[1].in; c.Proposed || c.Category != "steuern" || c.Issuer != "Amt" || strings.Join(c.Use, ",") != "sender" || len(c.Phrases) != 3 || c.Priority != 50 {
		t.Errorf("check: %+v", c)
	}

	// Creating: only by POST with the token; then the rule's page.
	form := url.Values{"category": {"rechnung"}, "issuer": {"Musterwerk"}, "use": {"iban"}, "priority": {"100"}, "accept": {"1"}}
	if path, body := u.shownFlash(u.submit(path, form)); path != "/rules/r-0009" || !strings.Contains(body, "The rule r-0009 is in force") {
		t.Errorf("after creating: %s", path)
	}
	if c := u.backend.rules[len(u.backend.rules)-1]; !c.accept || c.actor != "ui:admin" || c.in.Proposed || c.id != "rv-000001" {
		t.Errorf("create: %+v", c)
	}
	n := len(u.backend.rules)
	if w := u.do("POST", path, "admin", testPassword, url.Values{"category": {"rechnung"}}); w.Code != 403 || len(u.backend.rules) != n {
		t.Errorf("without a token: %d", w.Code)
	}
	u.backend.err = control.Errorf(control.CodeConflict, "please accept <x>")
	if w := u.submit(path, form); w.Code != 409 || !strings.Contains(w.Body.String(), "Please accept &lt;x&gt;.") {
		t.Errorf("refused: %d", w.Code)
	}
	u.backend.err = nil

	// A draft with errors or one that does not decide the document cannot be created.
	u.backend.draft.Checked, u.backend.draft.Errors = false, pipeline.FieldErrors{"conditions": "choose one", "phrase1": "too short"}
	if b := u.page(path).Body.String(); strings.Contains(b, `method="post"`) || !strings.Contains(b, "choose one") || !strings.Contains(b, "too short") {
		t.Error("draft with errors")
	}
	u.backend.draft.Checked, u.backend.draft.Errors, u.backend.draft.Origin = true, nil, "the rule r-0001 goes first"
	if b := u.page(path).Body.String(); strings.Contains(b, `method="post"`) || !strings.Contains(b, "r-0001 goes first") {
		t.Error("draft that does not decide")
	}
	if w := u.page("/waiting/rv-999999/rule"); w.Code != 404 {
		t.Errorf("unknown item: %d", w.Code)
	}
	u.backend.view.KillSwitch = true
	if w := u.submit(path, form); w.Code != 423 {
		t.Errorf("stopped: %d", w.Code)
	}
}
