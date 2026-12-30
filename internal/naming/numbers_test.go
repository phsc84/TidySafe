package naming

import "testing"

// TestForeignNumber: which numbers of a learned name belong to the document it was learned from (§11.1, C219).
func TestForeignNumber(t *testing.T) {
	for _, c := range []struct {
		pattern, learned, text string
		want                   bool
	}{
		{"{date}_{issuer}_Strom", "4711", "", false},
		{"{date} Rechnung 4711", "Rechnung Nr. 4711.", "Rechnung Nr. 4712", true},
		{"{date} Rechnung 4711", "4711", "Rechnung 14711 oder 47110", true},
		{"{date} Rechnung 4711", "4711", "Total 4711.50", true},
		{"{date} Rechnung 4711", "", "4712", true}, // nobody knows where it is from
		{"{date} Rechnung 4711", "4711", "Nr. 4711, Total", false},
		{"{date} RE4711", "RE4711", "RE4712", true},
		{"{date} Police 12.345-6", "Police 12 345 6", "Police 123456", false},
		{"{date} Police 123456", "Police 12.345-6", "Police 12.345-7", true},
		{"{date}_4711_815", "4711, 815", "4711, 816", true},
		{"11.1XX_Lohn_{year}-{month}", "Lohn vom 1.11.2025 oder 11.1.2026", "Lohn", false}, // of the user's own system
		{"{date} Teil 12", "Teil 12", "Teil 13", false},                                    // too short to say anything
		{"{date} CHF 99.00", "Total 99.00", "Total 99.50", true},
	} {
		if got := ForeignNumber(c.pattern, c.learned, c.text); got != c.want {
			t.Errorf("%q from %q for %q: %v", c.pattern, c.learned, c.text, got)
		}
	}
}
