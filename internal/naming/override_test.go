package naming

import (
	"errors"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
)

func TestCheckDirOverride(t *testing.T) {
	ok := map[string]string{
		"Wohnen/Strom/2026":     "Wohnen/Strom/2026",
		"Steuern (privat)/2025": "Steuern (privat)/2025",
		"Ärzte & Spital":        "Ärzte & Spital",
		"M+W/L'Exemple/L’Autre": "M+W/L'Exemple/L’Autre", // C268
		"Ärzte":                "Ärzte",                 // NFC
		"a/b/c/d/e/f":           "a/b/c/d/e/f",
		"Bank_Konto-1.alt":      "Bank_Konto-1.alt",
		strings.Repeat("x", 64): strings.Repeat("x", 64),
	}
	for in, want := range ok {
		if got, err := CheckDirOverride(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "..", "../etc", "a/../b", ".hidden", "a/.b", "-x", "/abs", "a/", "a//b",
		"a/b/c/d/e/f/g", strings.Repeat("x", 65), "a:b", "a\\b", "a\x00b", "a*b", "C:"} {
		if _, err := CheckDirOverride(bad); !errors.Is(err, ErrBadOverride) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCheckNameOverride(t *testing.T) {
	for _, good := range []string{"2026-11-03_Musterwerk_Strom", "Vertrag (Kopie)", "L'Exemple_M+W", "a", strings.Repeat("b", 110)} {
		if _, err := CheckNameOverride(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
	for _, bad := range []string{"", ".x", "a/b", "a.pdf/x", strings.Repeat("b", 111), "a:b", "ä" + strings.Repeat("b", 109)} {
		if _, err := CheckNameOverride(bad); !errors.Is(err, ErrBadOverride) {
			t.Errorf("%q accepted", bad)
		}
	}
	if n := OverrideNames("abc", "pdf"); len(n) != 99 || n[0] != "abc.pdf" || n[1] != "abc_2.pdf" || n[98] != "abc_99.pdf" {
		t.Errorf("names: %v", n)
	}
	if n := OverrideNames(strings.Repeat("b", 108), "pdf"); len(n) != 9 { // "", _2 … _9 fit; _10 does not
		t.Errorf("long base: %d candidates", len(n))
	}
}

func TestSchemePatterns(t *testing.T) {
	d := dates.Date{Y: 2026, M: 11, D: 3}
	for in, want := range map[string]string{
		"Wohnen/Strom/2026": "Wohnen/Strom/{year}",
		"Bank/2026/11":      "Bank/{year}/{month}",
		"Bank/11/2026":      "Bank/11/{year}",
		"2026/2026":         "{year}/{year}",
		"Wohnen/Strom":      "Wohnen/Strom",
		"Bank/2026/12":      "Bank/{year}/{month}", // filed under the next month (C205)
		"Wohnen/Strom 2026": "Wohnen/Strom {year}",
		"2026_Bank/Konto":   "{year}_Bank/Konto",
		"Nr 120261/A":       "Nr 120261/A",
		"Wohnen/Strom/2025": "Wohnen/Strom/{year}", // filed under the year before
		"Wohnen/Haus 2025":  "Wohnen/Haus 2025",    // part of a name: only the document year
		"Alt/2019":          "Alt/2019",
		"2025/Reise 2026":   "2025/Reise {year}",
		"Strom {year}":      "Strom {year}",   // a pattern stays as it is
		"{year}/11":         "{year}/{month}", // learned by an earlier version
	} {
		if got := DirPattern(in, d); got != want {
			t.Errorf("DirPattern(%q) = %q, want %q", in, got, want)
		}
	}
	p := SchemeParams{Date: d, Issuer: "Musterwerk Energie", Label: "Rechnung", AccountLabel: "Privat"}
	for in, want := range map[string]string{
		"2026-11-03_Musterwerk_Strom":                   "{date}_Musterwerk_Strom",
		"2026-11-03_Musterwerk-Energie_Strom":           "{date}_{issuer}_Strom",
		"Rechnung_2026-11-03_Musterwerk-Energie_Privat": "{label}_{date}_{issuer}{account?}",
		"Vertrag":               "Vertrag",
		"2026-11-03_2026-11-03": "{date}_2026-11-03",
		"2026-11_Kontoauszug":   "{year}-{month}_Kontoauszug",
		"2026_Steuerausweis":    "{year}_Steuerausweis",
		"Auszug 2026-11":        "Auszug {year}-{month}",
		"2026-12_Kontoauszug":   "2026-12_Kontoauszug", // another month: not the document date
		"2026-11-04_Brief":      "2026-11-04_Brief",
		"12026_Parz.-2026":      "12026_Parz.-{year}",
		"1-2026_x":              "1-2026_x",
	} {
		if got := NamePattern(in, p); got != want {
			t.Errorf("NamePattern(%q) = %q, want %q", in, got, want)
		}
	}
	for issuer, want := range map[string]string{"a": "{date}_Str{issuer}sse", "date": "{date}_Strasse", "e": "{date}_Strass{issuer}"} { // never in a placeholder (C167)
		if got := NamePattern("2026-11-03_Strasse", SchemeParams{Date: d, Issuer: issuer}); got != want {
			t.Errorf("sender %q: %q, want %q", issuer, got, want)
		}
	}
}

// A fixed date in a scheme belongs to the document it was learned from (C204).
func TestFreeDate(t *testing.T) {
	for in, want := range map[string]string{
		"2026-11-30_{issuer}":       "{date}_{issuer}",
		"{issuer}_2026-11":          "{issuer}_{year}-{month}",
		"{date}_{issuer}":           "{date}_{issuer}",
		"Vertrag":                   "Vertrag",
		"Modell 2025":               "",
		"{date}_bis_2027-01-01":     "",
		"{year}_Auszug_2026-11":     "",
		"2026-11-30_bis_2026-12-31": "",
		"2026-13_{issuer}":          "", // no month, but a year
		"2026-11-31_{issuer}":       "",
		"Nr-2026-11_{issuer}":       "",
		"12026-11_x":                "12026-11_x",
		"2026-11-305_x":             "",
		"1234-10_x":                 "1234-10_x",
		"":                          "",
	} {
		if got := FreeDate(in); got != want {
			t.Errorf("FreeDate(%q) = %q, want %q", in, got, want)
		}
	}
	if d, ok := DateIn("a_2026-11-30"); !ok || d != (dates.Date{Y: 2026, M: 11, D: 30}) {
		t.Errorf("DateIn: %v %v", d, ok)
	}
	for _, s := range []string{"Vertrag", "2026-11-30_2026-12-31"} {
		if d, ok := DateIn(s); ok {
			t.Errorf("DateIn(%q) = %v", s, d)
		}
	}
}
