package decide

import (
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/rules"
)

// TestRuleDateNotUsable (C222): if a rule finds a date it cannot read, or one outside the window, no other date
// of the document stands in for it. If it finds none, the generic extractor is asked.
func TestRuleDateNotUsable(t *testing.T) {
	w := dates.Window{Today: dates.Date{Y: 2026, M: 12, D: 4}, PastYears: 10, FutureDays: 60}
	rule := func(date string) *rules.Rule {
		c, err := rules.Parse([]byte("version: 1\nrules:\n  - id: r-0001\n    enabled: true\n    priority: 1\n    match: { field: text, contains: muster }\n"+
			"    set: { category: rechnung, issuer: Muster }\n"+date), map[string]bool{"rechnung": true})
		if err != nil {
			t.Fatal(err)
		}
		return c.Evaluate(rules.Doc{Text: "Muster"}).Winner
	}
	day := rule("    date: { regex: 'Ausgestellt: (\\S+)', format: 2.1.2006 }\n")
	month := rule("    date: { regex: 'Monat: (\\S+)', format: 01.2006 }\n")
	const other = " Leistungen vom 01.10.2026 bis 31.10.2026"
	for _, c := range []struct {
		name, text string
		rule       *rules.Rule
		want       string
	}{
		{"readable", "Ausgestellt: 03.11.2026" + other, day, "2026-10-31"}, // the date of the rule comes first
		{"other form", "Ausgestellt: 03/11/2026" + other, day, "ambiguous"},
		{"outside the window", "Ausgestellt: 03.11.2036" + other, day, "ambiguous"},
		{"a word", "Ausgestellt: online" + other, day, "2026-10-31"},
		{"not there", "Muster" + other, day, "2026-10-31"},
		{"month", "Monat: 13.2026" + other, month, ""},
		{"no rule", "Ausgestellt: 03/11/2026" + other, nil, "2026-10-31"},
	} {
		got := ""
		if r := GenericFor(c.rule, c.text, w, false); r.Ambiguous {
			got = "ambiguous"
		} else if r.Found {
			got = r.Date.String()
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
