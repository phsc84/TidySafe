package pipeline

import (
	"path"
	"testing"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// TestDateOfSomethingElse (C220): a letter of a known sender is not filed in live by the date of the letter
// it answers, of the payment or of something in its text, but by its own, or the user is asked.
func TestDateOfSomethingElse(t *testing.T) {
	for name, c := range map[string]struct{ text, reason string }{
		"another letter":  {"Musterdorf, 3. Februar 2026\nIhr Schreiben vom 12.01.2025", "no_date"},
		"payment":         {"03.02.2026\nzahlbar per 02.03.2026", "no_date"},
		"date in a table": {"Musterdorf, 3. Februar 2026\nLeistungen\nDatum 07.01.2026", "date_ambiguous"},
		"not readable":    {"Rechnungsdatum: 03/02/2026\nLeistungen vom 01.01.2026 bis 31.01.2026", "date_ambiguous"}, // C222
		"its own":         {"Musterdorf, 3. Februar 2026\nIhr Schreiben vom 12.01.2025\nRechnungsdatum: 03.02.2026", ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.setPolicy("mode: dry_run", "mode: live")
			d := e.startProcessing(t)
			if r := d.next(t, e, "a.pdf", letterOn("03.01.2026", "Vertrag 88.123")); r.Counts.Review == 1 {
				d.fileLast(t, &ResolveValues{Category: "versicherung", Issuer: "Anna Beispiel", Date: "2026-01-03"})
			}
			r := d.next(t, e, "b.pdf", docgen.TextPDF("Anna Beispiel\n"+c.text+"\nVertrag 88.123"))
			if c.reason == "" {
				if r.Counts.Filed != 1 {
					t.Fatalf("not filed: %+v", r.Counts)
				}
				for _, f := range e.files("archive") {
					if n := path.Base(f)[:10]; n != "2026-01-03" && n != "2026-02-03" {
						t.Errorf("filed as %s", f)
					}
				}
				return
			}
			if r.Counts.Review != 1 {
				t.Fatalf("not in review: %+v, %v", r.Counts, e.files("archive"))
			}
			var reason string
			d.do(func() {
				reason = one[string](d.Daemon, `SELECT reason FROM review_items ORDER BY id DESC LIMIT 1`)
			})
			if reason != c.reason {
				t.Errorf("reason %s, want %s", reason, c.reason)
			}
		})
	}
}
