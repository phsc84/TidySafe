package dates

import "testing"

// TestForeignDates (C220): the date of another letter, of a payment or a birth is not the date of the
// document, and a letterhead that says something else than a general keyword makes the date unclear.
func TestForeignDates(t *testing.T) {
	w := Window{Today: Date{2026, 12, 4}, PastYears: 20, FutureDays: 60}
	for text, want := range map[string]string{
		"Muster AG 3. November 2026 Ihr Schreiben vom 01.11.2025 Guten Tag": "",
		"Muster AG 03.11.2026 zahlbar per 30.12.2026":                       "",
		"Muster AG 03.11.2026 Zahlbar netto per: 30.12.2026":                "",
		"Muster AG 03.11.2026 Mietvertrag vom 01.02.2020":                   "",
		"Muster Ltd 2026-11-03 Due date: 2026-12-03":                        "",
		"Muster Ltd 2026-11-03 Date of birth: 2008-06-05":                   "",
		"Muster AG Datum der Lieferung: 01.11.2026":                         "",
		"Rechnung vom 03.11.2026 Ihre Bestellung vom 28.10.2026":            "2026-11-03",
		"Invoice date: 2026-11-03 Due date: 2026-12-03":                     "2026-11-03",
		"Datum: 03.11.2026 zahlbar per 03.12.2026":                          "2026-11-03",

		"Muster AG Musterdorf, 3. November 2026 Preise per 01.01.2027":                  "ambiguous",
		"Muster AG Musterdorf, 3. November 2026 Leistungen Datum 01.10.2026":            "ambiguous",
		"Muster AG Musterdorf, den 03.11.2026 Rechnung vom 03.11.2026":                  "2026-11-03",
		"Muster AG Musterdorf, 03.11.2026 Rechnungsdatum: 02.11.2026":                   "2026-11-02",
		"Anna Beispiel, 05.06.2013 Rechnung vom 03.11.2026":                             "2026-11-03", // a date of birth
		"Rechnung vom 03.11.2026 Kurs am Montag, 9. November 2026":                      "2026-11-03",
		"Muster AG Musterdorf, 03.11.2026 Abrechnung vom 01.10.2026 bis 31.10.2026 EUR": "2026-10-31",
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
	// The date a payment is due is still found for the invoices named by their payment (C44).
	if due, inv := Printed("Rechnung vom 03.11.2026 Due date 03.12.2026", w); due.Date.String() != "2026-12-03" || inv.Date.String() != "2026-11-03" {
		t.Errorf("due %+v, invoice %+v", due, inv)
	}
	// The letterhead is a hint again if the only other date belongs to something else.
	if r := Letterhead("Muster AG Musterdorf, 3. November 2026 Ihr Schreiben vom 01.11.2025", w); r.Date.String() != "2026-11-03" {
		t.Errorf("letterhead %+v", r)
	}
}
