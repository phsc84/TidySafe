package version

import (
	"testing"
	"time"
)

func TestText(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	for v, want := range map[string]string{
		"1.0.0":                                       "1.0.0",
		"0.12.0+dev.20261222T2023Z.d3f2b90":           "0.12.0, 22 December 2026, 21:23",
		"1.0.0+dev.20261231T2330Z.fe5b3a4":            "1.0.0, 1 January 2027, 00:30",
		"0.12.0+dev.20261222T2023Z.d3f2b90.modified":  "0.12.0, 22 December 2026, 21:23 (test build)",
		"20261222T2023Z.d3f2b90":                      "20261222T2023Z.d3f2b90", // before C192
		"0.12.0+dev.20261322T2023Z.d3f2b90":           "0.12.0+dev.20261322T2023Z.d3f2b90",
		"0.12.0+dev.20261222T2023Z.d3f2b90.modified2": "0.12.0+dev.20261222T2023Z.d3f2b90.modified2",
		"dev": "dev",
		"":    "",
	} {
		if got := Text(v, loc); got != want {
			t.Errorf("%s: %q", v, got)
		}
	}
}

func TestCompare(t *testing.T) {
	const old, now = "0.12.0+dev.20261222T2023Z.d3f2b90", "0.12.0+dev.20261222T2101Z.fe5b3a4"
	opposite := map[Order]Order{Same: Same, Older: Newer, Newer: Older, Unknown: Unknown}
	for _, c := range []struct {
		v, other string
		want     Order
	}{
		{old, old, Same},
		{"1.0.0", "1.0.0", Same},
		{old, now, Older},
		{old, "0.12.0+dev.20261222T2023Z.fe5b3a4", Unknown},
		// The number counts before the time, as a number.
		{now, "1.0.0", Older},
		{"1.9.0", "1.10.0", Older},
		{"1.0.9", "1.0.10", Older},
		{"1.0.0+dev.20270301T0000Z.fe5b3a4", "1.0.1", Older},
		{"0.12.0+dev.20270101T0000Z.fe5b3a4", "1.0.0+dev.20261222T2101Z.fe5b3a4", Older},
		{"1.0.0", "1.0.0+dev.20270101T0000Z.fe5b3a4", Older},
		// Before C192 and C134.
		{"20261222T2023Z.d3f2b90", old, Older},
		{"v1.0.0+20270101T0000Z.fe5b3a4", old, Older},
		{"d3f2b90", "1.0.0", Older},
		{"d3f2b90", "20261222T2023Z.d3f2b90", Unknown},
	} {
		if got := Compare(c.v, c.other); got != c.want {
			t.Errorf("%s, %s: %d, want %d", c.v, c.other, got, c.want)
		}
		if got := Compare(c.other, c.v); got != opposite[c.want] {
			t.Errorf("%s, %s: %d, want %d", c.other, c.v, got, opposite[c.want])
		}
	}
}
