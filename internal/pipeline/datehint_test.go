package pipeline

import (
	"testing"

	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// An archive match without a date gets one from the letterhead or the model to check, and goes to
// review also in live; a model that is away does not hold it up (§10.4, C126).
func TestDateHint(t *testing.T) {
	e := newEnv(t)
	m, opt := e.withModel(t, "live")
	d := e.startProcessing(t, opt)
	letter := func(rest string) []byte { return docgen.TextPDF("Muster Beratung AG\n" + rest) }
	m.set(says("versicherung", "Muster Beratung AG", ""))
	d.next(t, e, "a.pdf", letter("Datum: 01.11.2026"))
	d.fileLast(t, &ResolveValues{Category: "versicherung", Issuer: "Muster Beratung", Date: "2026-11-01"})
	check := func(step, want string) {
		t.Helper()
		if got := d.proposal(t, d.lastItem(t).id); got != want {
			t.Errorf("%s: %s, want %s", step, got, want)
		}
	}
	calls := m.calls()
	d.next(t, e, "b.pdf", letter("Musterdorf, 3. November 2026\nzweiter Brief"))
	check("letterhead", `no_date versicherung/Muster Beratung/2026-11-03/letterhead ["date"]`)
	if m.calls() != calls {
		t.Error("the model was asked although the letterhead has the date")
	}
	m.set(says("rechnung", "Someone Else", "2026-11-04"))
	d.next(t, e, "c.pdf", letter("Wir schreiben den 04.11.2026\ndritter Brief"))
	check("model", `no_date versicherung/Muster Beratung/2026-11-04/llm ["date"]`) // only its date counts
	m.set(func(llm.Input) (llm.Output, error) { return llm.Output{}, llm.ErrUnavailable })
	if r := d.next(t, e, "d.pdf", letter("vierter Brief ohne Tag")); r.Counts.Review != 1 {
		t.Errorf("model away: %+v", r.Counts)
	}
	check("model away", `no_date versicherung/Muster Beratung// ["date"]`)
}
