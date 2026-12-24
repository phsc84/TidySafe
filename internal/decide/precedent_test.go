package decide

import (
	"reflect"
	"slices"
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
)

// Row 17b (§10.9, C125): similar documents only propose, in every mode.
func TestPrecedentRow(t *testing.T) {
	day := dates.Date{Y: 2026, M: 4, D: 15}
	found := dates.Result{Found: true, Date: day}
	whole := Proposal{Method: "precedent", Category: "rechnung", Issuer: "Muster", DirPattern: "Wohnen/{year}"}
	folder := Proposal{Method: "precedent", DirPattern: "Wohnen/{year}"}
	for _, c := range []struct {
		name   string
		in     Input
		kind   string
		reason string
		open   []string
	}{
		{"complete", Input{Precedent: &whole, Generic: found}, Review, ReasonLikeArchived, nil},
		{"folder only", Input{Precedent: &folder, Generic: found}, Review, ReasonLikeArchived, []string{"category", "issuer"}},
		{"no date", Input{Precedent: &whole}, Review, ReasonLikeArchived, []string{"date"}},
		{"new account", Input{Precedent: &whole, Generic: found, NewAccount: true}, Review, ReasonLikeArchived, []string{"dir"}},
		{"model away, open", Input{Precedent: &folder, Generic: found, LLM: &LLM{Fail: ReasonLLMUnavailable}}, Defer, ReasonLLMUnavailable, nil},
		{"model without an answer", Input{Precedent: &folder, Generic: found, LLM: &LLM{Fail: ReasonLLMInvalidOutput}}, Review, ReasonLikeArchived, []string{"category", "issuer"}},
		{"date of the model", Input{Precedent: &whole, LLM: &LLM{Date: &day}}, Review, ReasonLikeArchived, nil},
		{"payment open", Input{Precedent: &whole, Payment: &Payment{}}, Review, ReasonLikeArchived, []string{"date", "payment"}},
	} {
		for _, mode := range []string{"live", "supervised", "dry_run"} {
			c.in.Stable, c.in.TypeOK, c.in.Mode = true, true, mode
			got := Decide(c.in)
			slices.Sort(got.Fields)
			if got.Kind != c.kind || got.Reason != c.reason || !slices.Equal(got.Fields, c.open) {
				t.Errorf("%s, %s: %s %s %v", c.name, mode, got.Kind, got.Reason, got.Fields)
			}
		}
	}
}

// A date hint is pre-filled in review and never files (§10.4, C126).
func TestDateHint(t *testing.T) {
	day := dates.Date{Y: 2026, M: 11, D: 3}
	p := Proposal{Category: "rechnung", Issuer: "Muster"}
	for name, in := range map[string]Input{
		"archive match": {Archive: &p},
		"precedent":     {Precedent: &p},
		"model":         {LLM: &LLM{Proposal: p, Auto: true}},
	} {
		in.Stable, in.TypeOK, in.Mode, in.DateHint, in.DateHintSource = true, true, "live", &day, DateFromLetterhead
		got := Decide(in)
		if got.Kind != Review || got.Proposal.Date != "2026-11-03" || got.Proposal.DateSource != DateFromLetterhead || !slices.Contains(got.Fields, "date") {
			t.Errorf("%s: %s %s %+v %v", name, got.Kind, got.Reason, got.Proposal, got.Fields)
		}
	}
	in := Input{Stable: true, TypeOK: true, Mode: "live", Archive: &p, Generic: dates.Result{Ambiguous: true}, DateHint: &day, DateHintSource: DateFromLLM}
	if got := Decide(in); got.Reason != ReasonDateAmbiguous || got.Proposal.Date != "" {
		t.Errorf("ambiguous: %s %q", got.Reason, got.Proposal.Date)
	}
}

// Complete fills in only what the precedent does not know.
func TestComplete(t *testing.T) {
	model := Proposal{Category: "steuern", Issuer: "Model AG", IssuerText: "model ag", Issuers: []string{"Model AG", "Other"}, DirPattern: "X"}
	whole := Proposal{Method: "precedent", Category: "rechnung", Issuer: "Muster", IssuerText: "muster", DirPattern: "Wohnen"}
	folder := Proposal{Method: "precedent", DirPattern: "Wohnen"}
	category := Proposal{Method: "precedent", Category: "rechnung", DirPattern: "Wohnen"}
	fromModel := Proposal{Method: "precedent", Category: "steuern", Issuer: "Model AG", IssuerText: "model ag", Issuers: []string{"Model AG", "Other"}, DirPattern: "Wohnen"}
	sender := fromModel
	sender.Category = "rechnung"
	for _, c := range []struct {
		name string
		p    Proposal
		l    *LLM
		want Proposal
	}{
		{"not asked", folder, nil, folder},
		{"no answer", folder, &LLM{Fail: ReasonLLMInvalidOutput, Proposal: model}, folder},
		{"everything is known", whole, &LLM{Proposal: model}, whole},
		{"only the folder is known", folder, &LLM{Proposal: model}, fromModel},
		{"the sender is not known", category, &LLM{Proposal: model}, sender},
	} {
		if got := Complete(c.p, c.l); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
