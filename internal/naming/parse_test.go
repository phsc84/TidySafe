package naming

import (
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
)

func TestDirMatches(t *testing.T) {
	tests := []struct {
		tpl, dir string
		want     bool
	}{
		{"Rechnungen/{year}", "Rechnungen/2025", true},
		{"Rechnungen/{year}", "rechnungen/2025", true}, // the same folder on APFS
		{"Rechnungen/{year}", "Rechnungen", false},
		{"Rechnungen/{year}", "Rechnungen/2025/Alt", false},
		{"Rechnungen/{year}", "Privat/Rechnungen/2025", false},
		{"Bank/{year}/{month}", "Bank/2025/07", true},
		{"Bank/{year}/{month}", "Bank/2025/13", false},
		{"A.B (x)/{year}", "AxB (x)/2025", false}, // literals are quoted
		{"Verträge", "Verträge", true},           // NFD name
		{"X/{issuer}", "X/a", false},
		{"Bank/{year}/{month}", "Bank/{year}/{month}", true}, // a pattern (C164)
		{"Bank/{year}/{month}", "Bank/{year}/07", true},
		{"Bank/{year}/{month}", "Bank/{month}/{year}", false},
		{"Bank/{year}", "Bank/{year}/Alt", false},
	}
	for _, tc := range tests {
		if got := DirMatches(tc.tpl, tc.dir); got != tc.want {
			t.Errorf("DirMatches(%q, %q) = %v", tc.tpl, tc.dir, got)
		}
	}
}

func TestParseName(t *testing.T) {
	const doc, stmt = "{date}_{issuer}_{label}", "{date}_{issuer}_{label}{account?}"
	tests := []struct {
		name, tpl, base, issuer, date string // issuer "" = does not parse
	}{
		{"document", doc, "2025-03-01_Musterwerk-Energie-AG_Rechnung", "Musterwerk-Energie-AG", "2025-03-01"},
		{"collision suffix", doc, "2025-03-01_Musterwerk_Rechnung_2", "Musterwerk", "2025-03-01"},
		{"suffix 99", doc, "2025-03-01_Musterwerk_Rechnung_99", "Musterwerk", "2025-03-01"},
		{"suffix 1 is never written", doc, "2025-03-01_Musterwerk_Rechnung_1", "", ""},
		{"own account", stmt, "2025-03-01_Bank_Rechnung_Privat", "Bank", "2025-03-01"},
		{"own account and suffix", stmt, "2025-03-01_Bank_Rechnung_Privat_3", "Bank", "2025-03-01"},
		{"no own account", stmt, "2025-03-01_Bank_Rechnung", "Bank", "2025-03-01"},
		{"unknown account", stmt, "2025-03-01_Bank_Rechnung_Fremd", "", ""},
		{"other label", doc, "2025-03-01_Musterwerk_Police", "", ""},
		{"no calendar date", doc, "2025-02-30_Musterwerk_Rechnung", "", ""},
		{"issuer with a space", doc, "2025-03-01_Muster Werk_Rechnung", "", ""},
		{"issuer not sanitized", doc, "2025-03-01_-Muster--Werk_Rechnung", "", ""},
		{"free name", doc, "Rechnung Strom 2025", "", ""},
		{"prefix text", doc, "Kopie 2025-03-01_Musterwerk_Rechnung", "", ""},
		{"NFD umlaut", doc, "2025-03-01_Müller_Rechnung", "Müller", "2025-03-01"},
		{"category and year", "{year}_{category}_{issuer}_{date}", "2025_rechnung_Musterwerk_2025-03-01", "Musterwerk", "2025-03-01"},
		{"year contradicts date", "{year}_{issuer}_{date}", "2024_Musterwerk_2025-03-01", "", ""},
		{"template without date", "{year}_{issuer}", "2025_Musterwerk", "", ""},
		{"template without issuer", "{date}_{label}", "2025-03-01_Rechnung", "", ""},
	}
	for _, tc := range tests {
		p, ok := ParseName(tc.tpl, "rechnung", "Rechnung", map[string]string{ownA: "Privat"}, tc.base)
		if ok != (tc.issuer != "") || (ok && (p.Issuer != tc.issuer || p.Date.String() != tc.date)) {
			t.Errorf("%s: %+v %v", tc.name, p, ok)
		}
	}
}

// Every name Target renders is read back with the same issuer label and date.
func TestParseNameInvertsTarget(t *testing.T) {
	for _, tpl := range []string{"{date}_{issuer}_{label}", "{date}_{issuer}_{label}{account?}", "{category}_{year}-{month}_{issuer}_{date}"} {
		for _, issuer := range []string{"Musterwerk Energie AG", "Müller & Co.", "4711", "Gemeinde St. Muster"} {
			for _, suffix := range []string{"", "_2", "_42"} {
				p := params()
				p.NameTemplate, p.Issuer, p.Suffix, p.Account = tpl, issuer, suffix, "Privat"
				dir, name, err := Target(p)
				if err != nil {
					t.Fatal(err)
				}
				got, ok := ParseName(tpl, p.Category, p.Label, map[string]string{ownA: "Privat"}, name[:len(name)-len(".pdf")])
				want, _ := Sanitize(issuer)
				if !ok || got.Issuer != want || got.Date != (dates.Date{Y: 2026, M: 11, D: 3}) || !DirMatches(p.DirTemplate, dir) {
					t.Errorf("%s/%s: %+v %v", dir, name, got, ok)
				}
			}
		}
	}
}
