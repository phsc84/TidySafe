package pipeline

import (
	"fmt"
	"testing"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// TestSyncPeriodStays: a day, month or year that the user writes into the name or the folder of a document
// belongs to that document, and the sender's next one does not get it (§11.1, C205).
func TestSyncPeriodStays(t *testing.T) {
	const inbox = "Rechnungen/2026/2026-10-01_Musterwerk-Energie-AG_Rechnung.pdf"
	const usual = "/2026-11-05_Musterwerk-Energie-AG_Rechnung"
	for _, c := range []struct{ name, to, next string }{
		{"the year before", "Rechnungen/2026/Jahresrechnung_2025", "Rechnungen/2026" + usual},
		{"beside the date", "Rechnungen/2026/2026-10-01_Jahresrechnung_2025", "Rechnungen/2026" + usual},
		{"a German date", "Rechnungen/2026/Strom 01.10.2026", "Rechnungen/2026" + usual},
		{"a date without separators", "Rechnungen/2026/20261001_Strom", "Rechnungen/2026" + usual},
		{"the name of a month", "Rechnungen/2026/Strom Oktober 2026", "Rechnungen/2026" + usual},
		{"a quarter", "Rechnungen/2026/Strom_Q3_2026", "Rechnungen/2026" + usual},
		{"a folder for the month", "Wohnen/Strom/2026/Oktober/2026-10-01_Musterwerk-Energie-AG_Rechnung", "Wohnen/Strom/2026" + usual},
		{"a folder for the month before", "Wohnen/Strom/2026/09/2026-10-01_Musterwerk-Energie-AG_Rechnung", "Wohnen/Strom/2026/11" + usual},
		{"own words", "Rechnungen/2026/2026-10-01_Strom Haus 2", "Rechnungen/2026/2026-11-05_Strom Haus 2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.setPolicy("mode: dry_run", "mode: live")
			d := e.startProcessing(t)
			e.fill(5)
			e.archive(inbox, docgen.TextPDF(fmt.Sprintf(musterLetter, 1, "01.10.2026")))
			d.mustIndex(t, control.IndexArchiveArgs{})
			e.userMove(inbox, c.to+".pdf")
			d.sync(t, e)
			if r := d.next(t, e, "b.pdf", docgen.TextPDF(fmt.Sprintf(musterLetter, 2, "05.11.2026"))); r.Counts.Filed != 1 {
				t.Fatalf("next: %+v", r.Counts)
			}
			if row(t, d, c.next+".pdf") == "not indexed" {
				t.Errorf("the next document is not %s: %v", c.next, e.files("archive"))
			}
		})
	}
}
