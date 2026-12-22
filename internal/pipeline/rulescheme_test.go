package pipeline

import (
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// A document a rule decides goes where the sender's documents are, not into the category's default
// folder (§10.8, C116).
func TestRuleKeepsLearnedFolder(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	doc := func(nr, date string) []byte {
		return docgen.TextPDF("Musterwerk Energie AG\nRechnung Nr. " + nr + "\nRechnungsdatum: " + date + "\nTotal CHF 10.00")
	}
	d.next(t, e, "a.pdf", doc("1", "03.09.2026"))
	d.moveInArchive(t, e, e.files("archive")[0], "Wohnen/Strom/2026/2026-09-03_Musterwerk_Rechnung.pdf")
	d.next(t, e, "b.pdf", doc("2", "03.10.2026"))
	d.next(t, e, "c.pdf", doc("3", "03.11.2026")) // the scheme stays learned
	got := e.files("archive")
	for _, f := range got {
		if !strings.HasPrefix(f, "Wohnen/Strom/2026/") {
			t.Errorf("not beside the others: %v", got)
		}
	}
	cls := eventsNamed(e.events(), "classification")
	if c := cls[len(cls)-1]; len(got) != 3 || c.Data["method"] != "rule" || c.Data["dir_pattern"] != "Wohnen/Strom/{year}" || c.Data["scheme_ref"] == "" {
		t.Errorf("%d files, classification %v", len(got), c.Data)
	}
}
