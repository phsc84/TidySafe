package version

import (
	"testing"
	"time"
)

func TestText(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	for v, want := range map[string][2]string{
		"20261222T2023Z.d3f2b90":        {"22 December 2026, 21:23", "2026-12-22 21:23"},
		"v1.0.0+20261231T2330Z.fe5b3a4": {"1.0.0, 1 January 2027, 00:30", "1.0.0, 2027-01-01 00:30"},
		"20261222T2023Z.d3f2b90-dirty":  {"22 December 2026, 21:23 (test build)", "2026-12-22 21:23 (test build)"},
		"d3f2b90":                       {"d3f2b90", "d3f2b90"},
		"dev":                           {"dev", "dev"},
		"20261322T2023Z.d3f2b90":        {"20261322T2023Z.d3f2b90", "20261322T2023Z.d3f2b90"},
		"":                              {"", ""},
	} {
		if a, b := Text(v, loc), Short(v, loc); a != want[0] || b != want[1] {
			t.Errorf("%s: %q %q", v, a, b)
		}
	}
	if Commit("v1.0.0+20261231T2330Z.fe5b3a4") != "fe5b3a4" || Commit("dev") != "" {
		t.Error("Commit")
	}
}

func TestCompare(t *testing.T) {
	const old, now = "20261222T2023Z.d3f2b90", "20261222T2101Z.fe5b3a4"
	for _, c := range []struct {
		v, other string
		want     Order
	}{{old, old, Same}, {old, now, Older}, {now, old, Newer}, {"d3f2b90", now, Older}, {now, "d3f2b90", Newer}, {"d3f2b90", "dev", Unknown},
		{old, "20261222T2023Z.fe5b3a4", Unknown}, {now, "v1.0.0+20270101T0000Z.fe5b3a4", Older}} {
		if got := Compare(c.v, c.other); got != c.want {
			t.Errorf("%s, %s: %d, want %d", c.v, c.other, got, c.want)
		}
	}
}
