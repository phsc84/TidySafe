package grounding

import (
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
)

func TestIssuer(t *testing.T) {
	const text = "../x/Anna ab/cd <b> {issuer} Muster & Co. AG, Dorfstrasse 1 Rechnung Nr. 5 an Frau Anna Beispiel, Musterwerke GmbH, ÄRZTEHAUS Süd"
	for issuer, want := range map[string]bool{
		"Muster & Co. AG": true, "muster & co.": true, "Ärztehaus Süd": true, "Muster  &  Co. AG": true, "Musterwerke": true,
		"Musterwerk": false, "uster": false, "Rechnung": false, "Frau": false, "AG": false, "Rechnung Nr. 5": true, "5": false, "": false,
		"../x/Anna": false, "ab/cd": false, "<b>": false, "{issuer}": false, "Andere AG": false, "Dorfstrasse": false, // given below as a label
	} {
		if got := Issuer(text, issuer, "steuern", "dorfstrasse"); got != want {
			t.Errorf("%q: %v", issuer, got)
		}
	}
}

func TestDate(t *testing.T) {
	w := dates.Window{Today: dates.Date{Y: 2026, M: 12, D: 14}, PastYears: 20, FutureDays: 31}
	const text = "am 3.11.2026, bis 04.11.26, 2026-11-05, 6. November 2026, 7 Nov 2026, Nr. 108.11.20261"
	for day := 3; day <= 7; day++ {
		if !Date(text, dates.Date{Y: 2026, M: 11, D: day}, w) {
			t.Errorf("day %d is printed", day)
		}
	}
	if Date(text, dates.Date{Y: 2026, M: 11, D: 8}, w) || Date(text, dates.Date{Y: 2026, M: 3, D: 11}, w) {
		t.Error("a date that is not printed")
	}
}

func TestAmount(t *testing.T) {
	for _, c := range []struct {
		text, value string
		want        bool
	}{
		{"Total CHF 1'234.50", "1234.50", true}, {"Total 1’234.50", "1234.5", true}, {"EUR 1.234,50", "1234.50", true}, {"1 234.50", "1234.50", true},
		{"1234.50 CHF", "1234.50", true}, {"CHF 40.–", "40.00", true}, {"CHF 40.-", "40", true}, {"CHF 40", "40.00", true}, {"GBP 40.00", "40", true},
		{"Fr.40.00", "40", true}, {"CHF 140.00", "40.00", false}, {"CHF 40.05", "40.00", false}, {"CHF 1'040.00", "40.00", false},
		{"12.40.00", "40.00", false}, {"CHF 1234.501", "1234.50", false}, {"", "1", false}, {"-12.30", "-12.30", true}, {"Total 40.", "40", true},
	} {
		if got := Amount(c.text, c.value); got != c.want {
			t.Errorf("%q in %q: %v", c.value, c.text, got)
		}
	}
}
