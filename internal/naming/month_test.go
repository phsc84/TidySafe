package naming

import (
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
)

// Names of documents without a day (§11, §11.1, C133).
func TestMonthNames(t *testing.T) {
	month := dates.Date{Y: 2026, M: 9}
	params := Params{DirTemplate: "Lohn/{year}/{month}", NameTemplate: "{date}_{issuer}_{label}", Label: "Lohn", Issuer: "Musteramt", Date: month, Ext: "pdf"}
	if dir, name, err := Target(params); err != nil || dir != "Lohn/2026/09" || name != "2026-09_Musteramt_Lohn.pdf" {
		t.Errorf("%s %s %v", dir, name, err)
	}
	for name, want := range map[string]string{
		"11.1XX_Lohn_Anna_Musteramt_2026-09": "11.1XX_{label}_Anna_{issuer}_{year}-{month}",
		"2026-09_Musteramt":                  "{year}-{month}_{issuer}",
		"2026-09-15_Musteramt":               "2026-09-15_{issuer}", // a day the document does not have
		"Musteramt_2026":                     "{issuer}_{year}",
	} {
		if got := NamePattern(name, SchemeParams{Date: month, Issuer: "Musteramt", Label: "Lohn"}); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
	for base, want := range map[string]string{"2026-09_Musteramt_Lohn": "2026-09", "2026-09_Musteramt_Lohn_2": "2026-09",
		"2026-09-15_Musteramt_Lohn": "2026-09-15", "2026-13_Musteramt_Lohn": "", "2026-09-31_Musteramt_Lohn": "", "2026_Musteramt_Lohn": ""} {
		p, ok := ParseName(params.NameTemplate, "lohn", "Lohn", nil, base)
		if ok != (want != "") || ok && (p.Date.String() != want || p.Issuer != "Musteramt") {
			t.Errorf("%s: %+v %v", base, p, ok)
		}
	}
}
