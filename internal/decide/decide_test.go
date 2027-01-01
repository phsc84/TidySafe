package decide

import (
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/rules"
)

var nov3 = dates.Date{Y: 2026, M: 11, D: 3}

func winner(issuer string) *rules.Result {
	return &rules.Result{Matched: []string{"r-0001"}, Winner: &rules.Rule{ID: "r-0001",
		Set: rules.Set{Category: "rechnung", Issuer: issuer}}, ContainsHit: "musterwerk energie ag"}
}

// ok is a document that passes rows 1–8 and matches a rule with a generic date.
func ok() Input {
	return Input{Stable: true, TypeOK: true, Rules: winner("Musterwerk"),
		Generic: dates.Result{Date: nov3, Found: true}, Mode: "live"}
}

// model is a document that neither a rule nor the archive decides, with a good answer of the model.
func model(mut func(*Input)) func(*Input) {
	return func(i *Input) {
		i.Rules = &rules.Result{}
		i.LLM = &LLM{Proposal: Proposal{Category: "rechnung", Issuer: "Neue AG", ConfidencePM: 900}}
		mut(i)
	}
}

// The proposal keeps what is known, and the date comes from the model only if nothing else has one.
func TestModelProposal(t *testing.T) {
	in := ok()
	nov4 := dates.Date{Y: 2026, M: 11, D: 4}
	model(func(i *Input) { i.LLM.Date = &nov4 })(&in)
	if p := Decide(in).Proposal; p.Method != "llm" || p.Date != "2026-11-03" || p.DateSource != DateFromGeneric || p.ConfidencePM != 900 {
		t.Errorf("%+v", p)
	}
	in.Generic = dates.Result{}
	if p := Decide(in).Proposal; p.Date != "2026-11-04" || p.DateSource != DateFromLLM {
		t.Errorf("%+v", p)
	}
	in.Payment = &Payment{Method: "Hausbank"}
	if d := Decide(in); d.Proposal.Date != "" || d.Proposal.Payment != "Hausbank" || strings.Join(d.Fields, ",") != "date" {
		t.Errorf("payment: %+v %+v", d, d.Proposal)
	}
	in.LLM.Proposal.Category, in.LLM.Proposal.Issuer, in.Payment, in.LLM.Date = "", "", nil, nil
	if d := Decide(in); strings.Join(d.Fields, ",") != "category,issuer,date" {
		t.Errorf("nothing known: %v", d.Fields)
	}
}

func TestRows(t *testing.T) {
	tests := []struct {
		name         string
		mut          func(*Input)
		kind, reason string
	}{
		{"1 ignored", func(i *Input) { i.SkipReason = "ignored" }, Skip, "ignored"},
		{"1 symlink", func(i *Input) { i.SkipReason = "symlink" }, Skip, "symlink"},
		{"2 not stable", func(i *Input) { i.Stable = false }, Defer, ReasonNotStable},
		{"3 blocked", func(i *Input) { i.Blocked = true }, Skip, ReasonBlocked},
		{"4 memoized", func(i *Input) { i.Memoized = true }, Skip, ReasonMemoized},
		{"6 too large", func(i *Input) { i.TooLarge = true }, Review, ReasonTooLarge},
		{"7 type", func(i *Input) { i.TypeOK = false }, Review, ReasonUnsupportedType},
		{"5 archive", func(i *Input) { i.KnownIn = InArchive }, Duplicate, ReasonDuplicateArchive},
		{"5 review", func(i *Input) { i.KnownIn = InReview }, Duplicate, ReasonDuplicateReview},
		{"5 duplicates", func(i *Input) { i.KnownIn = InDuplicates }, Duplicate, ReasonDuplicateDups},
		{"8 extraction", func(i *Input) { i.ExtractionFail = "encrypted" }, Review, ReasonExtractionFailed},
		{"9 conflict", func(i *Input) { i.Rules = &rules.Result{Matched: []string{"r-0001", "r-0002"}, Conflict: true} }, Review, ReasonRuleConflict},
		{"10 rule dates ambiguous", func(i *Input) { i.RuleDates = []dates.Date{nov3, {Y: 2026, M: 11, D: 4}} }, Review, ReasonDateAmbiguous},
		{"10 generic ambiguous", func(i *Input) { i.Generic = dates.Result{Ambiguous: true} }, Review, ReasonDateAmbiguous},
		{"11 no date", func(i *Input) { i.Generic = dates.Result{} }, Review, ReasonNoDate},
		{"12 invalid issuer", func(i *Input) { i.Rules = winner("---") }, Review, ReasonInvalidIssuer},
		{"13 rule match", func(i *Input) {}, File, ReasonRuleMatch},
		{"13 rule match in dry_run", func(i *Input) { i.Mode = "dry_run" }, File, ReasonRuleMatch},
		{"13 supervised", func(i *Input) { i.Mode = "supervised" }, Review, ReasonSupervised},
		{"18 no rule", func(i *Input) { i.Rules = &rules.Result{} }, Review, ReasonNoRule},
		{"18 rules not evaluated", func(i *Input) { i.Rules = nil }, Review, ReasonNoRule},
		{"19 model away", model(func(i *Input) { i.LLM.Fail = ReasonLLMUnavailable }), Defer, ReasonLLMUnavailable},
		{"20 overflow", model(func(i *Input) { i.LLM.Fail = ReasonLLMContextOverflow }), Review, ReasonLLMContextOverflow},
		{"21 invalid", model(func(i *Input) { i.LLM.Fail = ReasonLLMInvalidOutput }), Review, ReasonLLMInvalidOutput},
		{"22 unknown", model(func(i *Input) { i.LLM.Proposal.Category = "" }), Review, ReasonUnknownCategory},
		{"23 issuer not in the document", model(func(i *Input) { i.LLM.Proposal.Issuer = "" }), Review, ReasonLLMUngrounded},
		{"24 no date", model(func(i *Input) { i.Generic = dates.Result{} }), Review, ReasonNoDate},
		{"25 ambiguous", model(func(i *Input) { i.Generic, i.LLM.Date = dates.Result{Ambiguous: true}, &nov3 }), Review, ReasonDateAmbiguous},
		{"new account", model(func(i *Input) { i.NewAccount = true }), Review, ReasonNewAccount},
		{"26 auto", model(func(i *Input) { i.LLM.Auto = true }), File, ReasonLLMAuto},
		{"26 same date", model(func(i *Input) { i.LLM.Auto, i.LLM.Date = true, &nov3 }), File, ReasonLLMAuto},
		{"26 another date", model(func(i *Input) { i.LLM.Auto, i.LLM.Date = true, &dates.Date{Y: 2026, M: 11, D: 4} }), Review, ReasonLLMProposal},
		{"26 not in supervised", model(func(i *Input) { i.LLM.Auto, i.Mode = true, "supervised" }), Review, ReasonLLMProposal},
		{"26 not in dry run", model(func(i *Input) { i.LLM.Auto, i.Mode = true, "dry_run" }), Review, ReasonLLMProposal},
		{"26 payment open", model(func(i *Input) { i.LLM.Auto, i.Payment = true, &Payment{} }), Review, ReasonLLMProposal},
		{"27 proposal", model(func(i *Input) {}), Review, ReasonLLMProposal},
		{"rules go first", func(i *Input) { i.LLM = &LLM{Fail: ReasonLLMInvalidOutput} }, File, ReasonRuleMatch},
	}
	for _, tc := range tests {
		in := ok()
		tc.mut(&in)
		d := Decide(in)
		if d.Kind != tc.kind || d.Reason != tc.reason {
			t.Errorf("%s: %s/%s, want %s/%s", tc.name, d.Kind, d.Reason, tc.kind, tc.reason)
		}
	}
}

// TestFirstRowWins combines conditions: the earlier row decides (§10.6).
func TestFirstRowWins(t *testing.T) {
	in := ok()
	in.Blocked, in.TooLarge, in.KnownIn, in.ExtractionFail = true, true, InArchive, "x"
	if d := Decide(in); d.Reason != ReasonBlocked {
		t.Errorf("blocked must win: %s", d.Reason)
	}
	in = ok()
	in.TooLarge, in.TypeOK = true, false
	if d := Decide(in); d.Reason != ReasonTooLarge {
		t.Errorf("too_large before unsupported_type: %s", d.Reason)
	}
	in.KnownIn = InArchive
	if d := Decide(in); d.Reason != ReasonDuplicateArchive {
		t.Errorf("a known file is a duplicate whatever its size and name (C174): %s", d.Reason)
	}
	in = ok()
	in.KnownIn, in.ExtractionFail = InReview, "tool"
	if d := Decide(in); d.Reason != ReasonDuplicateReview {
		t.Errorf("a known file is a duplicate before extraction: %s", d.Reason)
	}
	in = ok()
	in.Generic, in.Mode = dates.Result{}, "supervised"
	if d := Decide(in); d.Reason != ReasonNoDate {
		t.Errorf("no_date before supervised: %s", d.Reason)
	}
}

func TestProposalAndDates(t *testing.T) {
	in := ok()
	in.RuleDates = []dates.Date{{Y: 2026, M: 10, D: 31}}
	d := Decide(in)
	p := d.Proposal
	if p == nil || p.Method != "rule" || p.RuleID != "r-0001" || p.Category != "rechnung" || p.Issuer != "Musterwerk" ||
		p.Date != "2026-10-31" || p.DateSource != DateFromRule || p.IssuerText != "musterwerk energie ag" {
		t.Errorf("rule date beats the generic date: %+v", p)
	}
	in = ok()
	if d := Decide(in); d.Proposal.Date != "2026-11-03" || d.Proposal.DateSource != DateFromGeneric {
		t.Errorf("generic date: %+v", d.Proposal)
	}
	in = ok()
	in.Generic = dates.Result{}
	if d := Decide(in); d.Proposal == nil || strings.Join(d.Fields, ",") != "date" {
		t.Errorf("review keeps the proposal and names the field: %+v", d)
	}
	w := dates.Window{Today: dates.Date{Y: 2026, M: 12, D: 9}, PastYears: 20, FutureDays: 31}
	if got := InWindow([]dates.Date{nov3, {Y: 2030, M: 1, D: 1}, {Y: 2026, M: 2, D: 30}}, w); len(got) != 1 || got[0] != nov3 {
		t.Errorf("InWindow = %v", got)
	}
}

func TestArchiveRows(t *testing.T) {
	arch := &Proposal{Category: "versicherung", Issuer: "Anna Beispiel", IssuerText: "anna beispiel", DirPattern: "Privat/{year}"}
	base := func() Input {
		return Input{Stable: true, TypeOK: true, Rules: &rules.Result{}, Archive: arch,
			Generic: dates.Result{Date: nov3, Found: true}, Mode: "live"}
	}
	tests := []struct {
		name         string
		mut          func(*Input)
		kind, reason string
	}{
		{"17 archive match", func(*Input) {}, File, ReasonArchiveMatch},
		{"15 ambiguous", func(i *Input) { i.Generic = dates.Result{Ambiguous: true} }, Review, ReasonDateAmbiguous},
		{"16 no date", func(i *Input) { i.Generic = dates.Result{} }, Review, ReasonNoDate},
		{"supervised", func(i *Input) { i.Mode = "supervised" }, Review, ReasonSupervised},
		{"15a payment open", func(i *Input) { i.Payment = &Payment{Method: "Hausbank", Invoice: i.Generic} }, Review, ReasonPaymentOpen},
		{"15a card", func(i *Input) {
			i.Payment = &Payment{Method: "Karte", DateFrom: PrintedInvoice, Invoice: i.Generic}
		}, File, ReasonArchiveMatch},
		{"15a card, no date printed", func(i *Input) { i.Payment = &Payment{Method: "Karte", DateFrom: PrintedInvoice} }, Review, ReasonPaymentOpen},
		{"15a card, the usual date is missing", func(i *Input) {
			i.Payment = &Payment{Method: "Karte", DateFrom: PrintedDue, Invoice: i.Generic}
		}, Review, ReasonPaymentOpen},
		{"9a payment open by rule", func(i *Input) { i.Payment = &Payment{Invoice: i.Generic}; i.Rules = winner("Musterwerk") }, Review, ReasonPaymentOpen},
		{"9a card by rule", func(i *Input) {
			i.Payment = &Payment{Method: "Karte", DateFrom: PrintedInvoice, Invoice: i.Generic}
			i.Rules = winner("Musterwerk")
		}, File, ReasonRuleMatch},
		{"16a new account", func(i *Input) { i.NewAccount = true; i.Mode = "supervised" }, Review, ReasonNewAccount},
		{"16a new account, paid", func(i *Input) { // C179
			i.NewAccount = true
			i.Payment = &Payment{Method: "Karte", DateFrom: PrintedInvoice, Invoice: i.Generic}
		}, Review, ReasonNewAccount},
		{"12a new account by rule", func(i *Input) { i.NewAccount = true; i.Rules = winner("Musterwerk") }, Review, ReasonNewAccount},
		{"16b folder open", func(i *Input) { a := *i.Archive; a.Dirs = []string{"B"}; i.Archive = &a }, Review, ReasonFolderOpen},
		{"16b in supervised", func(i *Input) { a := *i.Archive; a.Dirs = []string{"B"}; i.Archive, i.Mode = &a, "supervised" }, Review, ReasonFolderOpen},
		{"12b folder open by rule", func(i *Input) { i.Dirs = []string{"B"}; i.Rules = winner("Musterwerk") }, Review, ReasonFolderOpen},
		{"16 before 16a", func(i *Input) { i.NewAccount = true; i.Generic = dates.Result{} }, Review, ReasonNoDate},
		{"18 without match", func(i *Input) { i.Archive = nil }, Review, ReasonNoRule},
		{"rule wins over archive", func(i *Input) { i.Rules = winner("Musterwerk") }, File, ReasonRuleMatch},
		{"conflict before archive", func(i *Input) { i.Rules = &rules.Result{Conflict: true} }, Review, ReasonRuleConflict},
	}
	for _, tc := range tests {
		in := base()
		tc.mut(&in)
		d := Decide(in)
		if d.Kind != tc.kind || d.Reason != tc.reason {
			t.Errorf("%s: %s/%s, want %s/%s", tc.name, d.Kind, d.Reason, tc.kind, tc.reason)
		}
	}
	d := Decide(base())
	if p := d.Proposal; p.Method != "archive" || p.Date != "2026-11-03" || p.DateSource != DateFromGeneric || p.DirPattern != "Privat/{year}" || p.IssuerText != "anna beispiel" {
		t.Errorf("proposal: %+v", p)
	}
	if arch.Method != "" || arch.Date != "" {
		t.Error("Decide changed the caller's proposal")
	}
}

// Row 14a: the category is known from the archive, the sender is not. The user is asked for it, with what
// does not depend on the sender.
func TestSenderOpen(t *testing.T) {
	found := dates.Result{Date: nov3, Found: true}
	for _, c := range []struct {
		name           string
		generic        dates.Result
		payment        *Payment
		date, due, inv string
		fields         string
	}{
		{"with a date", found, nil, "2026-11-03", "", "", "issuer"},
		{"without a date", dates.Result{}, nil, "", "", "", "issuer date"},
		{"invoice", found, &Payment{Method: "Karte", DateFrom: PrintedInvoice, Due: found, Invoice: found}, "", "2026-11-03", "2026-11-03", "issuer date payment"},
		{"invoice without dates", found, &Payment{Method: "Karte"}, "", "", "", "issuer date payment"},
	} {
		for _, mode := range []string{"live", "supervised", "dry_run"} {
			d := Decide(Input{Stable: true, TypeOK: true, Rules: &rules.Result{}, Archive: &Proposal{Category: "rechnung"}, Generic: c.generic, Payment: c.payment, Mode: mode})
			p := d.Proposal
			if d.Kind != Review || d.Reason != ReasonSenderOpen || strings.Join(d.Fields, " ") != c.fields || p.Method != "archive" || p.Category != "rechnung" ||
				p.Date != c.date || p.DueDate != c.due || p.InvoiceDate != c.inv || p.Payment != "" {
				t.Errorf("%s, %s: %s/%s %v %+v", c.name, mode, d.Kind, d.Reason, d.Fields, p)
			}
		}
	}
}
