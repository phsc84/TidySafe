package dates

import "testing"

// TestUnreadDates (C222): a date that cannot be read, or is outside the window, behind a stronger keyword
// makes a date with a weaker one unclear; without a stronger keyword it changes nothing.
func TestUnreadDates(t *testing.T) {
	w := Window{Today: Date{2026, 12, 4}, PastYears: 20, FutureDays: 60}
	const period = " Leistungen vom 01.10.2026 bis 31.10.2026"
	for text, want := range map[string]string{
		"Rechnungsdatum: 03/11/2026" + period:                                        "ambiguous",
		"Rechnungsdatum: 03-11-2026" + period:                                        "ambiguous",
		"Rechnungsdatum: 03/11/26" + period:                                          "ambiguous",
		"Rechnungsdatum: 03. 11. 26" + period:                                        "ambiguous",
		"Rechnungsdatum: 3 . 11 . 2026" + period:                                     "ambiguous",
		"Rechnungsdatum: 3. Nov. 26" + period:                                        "ambiguous",
		"Rechnungsdatum: 3.Nov.2026" + period:                                        "ambiguous",
		"Rechnungsdatum: 3 novembre 2026" + period:                                   "ambiguous",
		"Rechnungsdatum: 12 août 2026" + period:                                      "ambiguous",
		"Rechnungsdatum: 03.11.2036" + period:                                        "ambiguous", // outside the window
		"Rechnungsdatum: 33.11.2026" + period:                                        "ambiguous", // misread
		"Datum: 03/11/2026 Preise per 31.12.2026":                                    "ambiguous",
		"Datum: 03.11.2036 Preise per 31.12.2026":                                    "2026-12-31",
		"Invoice date: 2026/11/03 from 2026-10-01 to 2026-10-31":                     "ambiguous",
		"Invoice date: November 3, 2026 Services from 1 October 2026 to 31 Oct 2026": "ambiguous",
		"Invoice date: 3rd November 2026 Services from 2026-10-01 to 2026-10-31":     "ambiguous",

		"Rechnungsdatum: 03/11/2026":                                         "",           // nothing else to choose
		"Rechnungsdatum: 03/11/2026 Rechnung vom 03.11.2026":                 "2026-11-03", // the same date
		"Rechnungsdatum: 03.11.2026 Bestellt 28/10/2026" + period:            "2026-11-03",
		"Rechnungsdatum: 03.11.2026 Datum: 28/10/2026":                       "2026-11-03",
		"Rechnung vom 03.11.2026 Seite 1/2 Konto 80-12-3 Verhältnis 1/10/50": "2026-11-03",
		"Rechnung vom 03.11.2026 Due date: 12/03/2026":                       "2026-11-03", // of the payment
		"Rechnungsdatum Rechnungsnummer 2026-11-4711 vom 03.11.2026":         "2026-11-03",
	} {
		got := ""
		switch r := Generic(text, w, false); {
		case r.Ambiguous:
			got = "ambiguous"
		case r.Found:
			got = r.Date.String()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	if due, _ := Printed("Belastet am 11/03/2026 Lastschrift 01.10.2026", w); !due.Ambiguous {
		t.Errorf("due %+v", due)
	}
}
