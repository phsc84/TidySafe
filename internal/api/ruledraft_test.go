package api

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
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

// The rule page (§14.2, §18.6.4): conditions by key, nothing stored by a check.
func TestRuleDraft(t *testing.T) {
	u := newReviewUI(t)
	const path = "/v1/waiting/rv-000001/rule"
	if !u.item("rv-000001").CanRule {
		t.Error("no way to the rule page")
	}
	u.backend.draft = pipeline.RuleDraft{RuleInput: pipeline.RuleInput{Category: "rechnung", Issuer: "Musterwerk <b>", Priority: 100, Phrases: []string{"Strom"}},
		Suggested: true, Checked: true, ID: "r-0009", Matches: 4, Changed: 1, DateOpen: true,
		Changes: []pipeline.RuleChange{{FileID: fileC, Name: "<i>alt</i>.pdf", Category: "steuern", Issuer: "Anna"}},
		Conditions: []pipeline.RuleCondition{{Key: pipeline.CondIBAN, Value: "CH1299999000000654321", Used: true}, {Key: pipeline.CondSender, Value: "Musterwerk Energie AG"},
			{Key: pipeline.CondTerm + "Rechnung", Value: "Rechnung", Used: true}}}
	b := get[wire.RuleDraft](u, path)
	if !b.Suggested || !b.Masked || !reflect.DeepEqual(b.Values.Use, []string{"iban", "term:Rechnung"}) || !reflect.DeepEqual(b.Values.Phrases, []string{"Strom"}) || b.Values.Order != 100 || len(b.Conditions) != 3 ||
		!strings.Contains(b.Conditions[0].Text, "CH12 •••• 4321") || !strings.Contains(b.Conditions[1].Text, "“Musterwerk Energie AG”") || !strings.Contains(b.Conditions[2].Text, "a word of the category Rechnung") {
		t.Errorf("%+v", b)
	}
	if c := b.Check; c == nil || !c.OK || !c.DateOpen || c.RuleID != "r-0009" || c.Matches != 4 || c.Changed != 1 ||
		!reflect.DeepEqual(c.Changes, []wire.RuleChange{{FileID: fileC, Name: "<i>alt</i>.pdf", Category: "Steuerdokument", Sender: "Anna"}}) {
		t.Errorf("check: %+v", c)
	}
	if c := u.backend.rules[0]; !c.in.Proposed || c.actor != "" {
		t.Errorf("first look: %+v", c)
	}
	get2, _ := pageOf[wire.RuleDraft](t, u.v1("POST", path+"/check", wire.RuleRequest{Rule: wire.RuleValues{Category: "steuern", Sender: " Amt ", Use: []string{"sender"}, Phrases: []string{"Bescheid", "", "x"}, Order: 50}}))
	if c := u.backend.rules[1]; get2.ID == "" || c.accept || c.actor != "" || c.in.Proposed || c.in.Category != "steuern" || c.in.Issuer != "Amt" || strings.Join(c.in.Use, ",") != "sender" || c.in.Priority != 50 {
		t.Errorf("check: %+v", c)
	}

	// A draft with errors or one that does not decide the document cannot be created.
	u.backend.draft.Checked, u.backend.draft.Errors = false, pipeline.FieldErrors{"conditions": "choose one", "phrase1": "too short", "issuer": "x"}
	if b = get[wire.RuleDraft](u, path); b.Check != nil || !reflect.DeepEqual(b.Fields, map[string]string{"conditions": "choose one", "phrase1": "too short", "sender": "x"}) {
		t.Errorf("draft with errors: %+v", b)
	}
	u.backend.draft.Checked, u.backend.draft.Errors, u.backend.draft.Origin = true, nil, "the rule r-0001 goes first"
	if b = get[wire.RuleDraft](u, path); b.Check == nil || b.Check.OK || !strings.Contains(b.Check.Problem, "r-0001 goes first") {
		t.Errorf("draft that does not decide: %+v", b.Check)
	}
	if w := u.v1("GET", "/v1/waiting/rv-999999/rule", nil); w.Code != 404 {
		t.Errorf("unknown item: %d", w.Code)
	}
	if w := u.v1("GET", path, nil, "Authorization", ""); w.Code != 401 {
		t.Errorf("without a token: %d", w.Code)
	}
}
