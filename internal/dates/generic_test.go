package dates

import (
	"testing"
)

var window = Window{Today: Date{2026, 12, 9}, PastYears: 20, FutureDays: 31}

func TestGeneric(t *testing.T) {
	tests := []struct {
		name      string
		text      string
		statement bool
		want      string // "" = none, "ambiguous", or YYYY-MM-DD
	}{
		{"invoice date wins", "Musterwerk Energie AG Rechnung Nr. 4711 Rechnungsdatum: 03.11.2026 Zahlbar bis 03.12.2026", false, "2026-11-03"},
		{"no keyword, never chosen", "Zahlbar bis 03.12.2026 Lieferung 01.11.2026", false, ""},
		{"datum alone", "Datum 5.10.2026 Betrag 10.00", false, "2026-10-05"},
		{"closer keyword scores higher", "Datum: 01.10.2026 Belegdatum: 02.10.2026", false, "2026-10-02"},
		{"keyword too far away", "Rechnungsdatum folgt weiter unten im Dokument, siehe oben 03.11.2026", false, ""},
		{"datum is not matched inside a word", "Rechnungsdatumsangabe 03.11.2026", false, ""},
		{"per as a word only", "Super 03.11.2026", false, ""},
		{"per as a word", "Saldo per 31.12.2025", false, "2025-12-31"},
		{"english", "Invoice date: 2026-11-03", false, "2026-11-03"},
		{"month name de", "Datum: 3. November 2026", false, "2026-11-03"},
		{"month name umlaut", "Datum 1. März 2026", false, "2026-03-01"},
		{"month Jänner", "Datum 15. Jänner 2026", false, "2026-01-15"},
		{"month Maerz", "Datum 2 Maerz 2026", false, "2026-03-02"},
		{"month en short", "Statement date 7 Sept 2026", false, "2026-09-07"},
		{"two-digit year", "Datum 03.11.26", false, "2026-11-03"},
		{"two-digit year next century rule", "Datum 03.11.28", false, ""}, // 28 > 26+1 → 1928: outside the window
		{"outside the window (future)", "Rechnungsdatum 03.11.2027", false, ""},
		{"outside the window (past)", "Rechnungsdatum 03.11.2005", false, ""},
		{"invalid date", "Rechnungsdatum 31.02.2026", false, ""},
		{"ambiguous", "Datum 01.11.2026 und Datum 02.11.2026", false, "ambiguous"},
		{"same date twice is not ambiguous", "Datum 01.11.2026 Datum 01.11.2026", false, "2026-11-01"},
		{"period end for statements", "Kontoauszug vom 01.10.2026 bis 31.10.2026 Saldo", true, "2026-10-31"},
		{"period end for others", "Abrechnung vom 01.10.2026 bis 31.10.2026", false, "2026-10-31"},
		{"period with dash", "Leistungszeitraum from 01.10.2026 - 31.10.2026", true, "2026-10-31"},
		{"invoice date beats period end", "Rechnungsdatum: 03.11.2026 Zeitraum vom 01.10.2026 bis 31.10.2026", false, "2026-11-03"},
	}
	for _, tc := range tests {
		res := Generic(tc.text, window, tc.statement)
		got := ""
		switch {
		case res.Ambiguous:
			got = "ambiguous"
		case res.Found:
			got = res.Date.String()
		}
		if got != tc.want {
			t.Errorf("%s: %q, want %q (candidates %+v)", tc.name, got, tc.want, res.Candidates)
		}
	}
}

func TestWindowAndDate(t *testing.T) {
	if !window.Contains(Date{2006, 12, 9}) || window.Contains(Date{2006, 12, 8}) {
		t.Error("past edge (20 years)")
	}
	if !window.Contains(Date{2027, 1, 9}) || window.Contains(Date{2027, 1, 10}) {
		t.Error("future edge (31 days)")
	}
	if (Date{2026, 2, 29}).Valid() || !(Date{2028, 2, 29}).Valid() || (Date{2026, 13, 1}).Valid() {
		t.Error("Valid")
	}
	if (Date{2026, 1, 5}).String() != "2026-01-05" {
		t.Error("String")
	}
	if expandYear(27, 2026) != 2027 || expandYear(28, 2026) != 1928 || expandYear(0, 2026) != 2000 {
		t.Error("expandYear")
	}
}

func FuzzCandidates(f *testing.F) {
	for _, s := range []string{"Rechnungsdatum: 03.11.2026", "vom 1.1.2026 bis 31.1.2026", "Datum 3. März 2026", "per 31.12.25", "Datum ä 2026-02-30"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, c := range Candidates(s, window, true) {
			if !c.Date.Valid() || !window.Contains(c.Date) {
				t.Fatalf("candidate outside the window or invalid: %+v", c)
			}
			if c.Score < 0 || c.Score > 100 || (c.Score == 0) != (c.Keyword == "") {
				t.Fatalf("score/keyword inconsistent: %+v", c)
			}
		}
		res := Generic(s, window, false)
		if res.Found && res.Ambiguous {
			t.Fatal("found and ambiguous")
		}
	})
}

func TestPrinted(t *testing.T) {
	w := Window{Today: Date{2026, 12, 13}, PastYears: 20, FutureDays: 31}
	due, inv := Printed("Rechnungsdatum: 05.11.2026 Leistung vom 01.10.2026 bis 31.10.2026 Zahlbar bis 05.12.2026", w)
	if !due.Found || due.Date != (Date{2026, 12, 5}) || !inv.Found || inv.Date != (Date{2026, 11, 5}) {
		t.Errorf("due %+v, invoice %+v", due, inv)
	}
	if due, _ := Printed("Rechnungsdatum: 05.11.2026 vom 01.10.2026 bis 31.10.2026", w); due.Found || due.Ambiguous {
		t.Errorf("a period is not a due date: %+v", due)
	}
}

// The day from which a policy is valid may lie in the next year (§10.4, C266).
func TestStart(t *testing.T) {
	w := Window{Today: Date{2026, 11, 7}, PastYears: 20, FutureDays: 31}
	for text, want := range map[string]string{
		"Musterdorf, 7. November 2026 Police gültig ab: 01.01.2027":          "2027-01-01",
		"Antrag vom 03.10.2026 Vertragsbeginn: 01.01.2027 Ablauf 01.01.2030": "2027-01-01",
		"Prämienübersicht ab 01.01.2027 Abgaben (Stand: 01.01.2026)":         "2027-01-01",
		"Gültig ab 01.01.2027, Zusatz gültig ab 01.02.2027":                  "", // not clear which one
		"Gültig ab 01.01.2029": "", // further ahead than any policy
		"Datum: 07.11.2026":    "",
		"Inhaber 01.01.2027":   "", // only the whole word "ab"
	} {
		r := Start(text, w)
		got := ""
		if r.Found {
			got = r.Date.String()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// Dates with a space after the dots, as many letters and OCR write them (§10.4, C122).
func TestSpacedDates(t *testing.T) {
	w := Window{Today: Date{2026, 12, 7}, PastYears: 20, FutureDays: 31}
	for text, want := range map[string]string{
		"Rechnungsdatum: 03. 11. 2026": "2026-11-03", "Datum 3. 11.2026": "2026-11-03", "Datum 3.11. 2026 Nr. 5": "2026-11-03",
		"Datum 03.11.2026": "2026-11-03", "Datum 03.11.26": "2026-11-03", "Datum: 1. 2. 26 Stück": "", "Datum 32. 11. 2026": "",
	} {
		got := ""
		if r := Generic(text, w, false); r.Found {
			got = r.Date.String()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}
