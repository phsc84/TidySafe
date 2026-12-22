package dates

import "testing"

func TestLetterhead(t *testing.T) {
	w := Window{Today: Date{2026, 12, 4}, PastYears: 20, FutureDays: 31}
	for text, want := range map[string]string{
		"Muster AG Musterdorf, 3. November 2026 Sehr geehrte Damen":      "2026-11-03",
		"Muster AG St. Musterdorf, den 03.11.2026 Guten Tag":             "2026-11-03",
		"Anna Beispiel, 05.06.2013 Behandlung":                           "", // a date of birth
		"Muster AG Musterdorf, 20.12.2026":                               "", // not yet
		"Muster AG Musterdorf, 01.09.2025":                               "", // more than 400 days ago
		"Musterdorf, 3. November 2026 Datum: 05.11.2026":                 "", // a keyword says it better
		"Musterdorf, 3. November 2026 und Musterstadt, 4. November 2026": "",
		"geliefert 3. November 2026":                                     "",
		"in bar, 03.11.2026":                                             "", // no place
	} {
		got := ""
		if r := Letterhead(text, w); r.Found {
			got = r.Date.String()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}
