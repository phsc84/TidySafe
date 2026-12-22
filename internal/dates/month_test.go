package dates

import "testing"

// Dates without a day (§10.4, C133).
func TestMonthOnly(t *testing.T) {
	d, err := Parse("2026-02")
	if err != nil || d != (Date{Y: 2026, M: 2}) || !d.MonthOnly() || !d.Valid() || d.String() != "2026-02" {
		t.Fatalf("%+v %v", d, err)
	}
	if d.First().String() != "2026-02-01" || d.Last().String() != "2026-02-28" || (Date{Y: 2026, M: 12}).Last().String() != "2026-12-31" {
		t.Errorf("first and last day: %s %s", d.First(), d.Last())
	}
	if full, err := Parse("2026-02-03"); err != nil || full.MonthOnly() || full.First() != full || full.Last() != full {
		t.Errorf("a full date: %+v %v", full, err)
	}
	for _, bad := range []string{"", "2026", "2026-13", "2026-00", "2026-2", "2026-02-30", "2026-02-", "02.2026"} {
		if d, err := Parse(bad); err == nil {
			t.Errorf("%q: %+v", bad, d)
		}
	}
	if (Date{}).Valid() || (Date{}).MonthOnly() || (Date{Y: 2026}).Valid() || (Date{Y: 2026, M: 13}).Valid() {
		t.Error("not a month")
	}
	// The window (9 December 2006 to 9 January 2027) counts a month if one of its days is in it.
	for s, want := range map[string]bool{"2006-11": false, "2006-12": true, "2026-12": true, "2027-01": true, "2027-02": false} {
		if d, _ := Parse(s); window.Contains(d) != want {
			t.Errorf("window, %s: want %v", s, want)
		}
	}
	if Month("März") != 3 || Month("DEZEMBER") != 12 || Month("oct") != 10 || Month("Montag") != 0 {
		t.Error("names of months")
	}
}
