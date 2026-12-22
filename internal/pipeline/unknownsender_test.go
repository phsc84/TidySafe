package pipeline

import (
	"fmt"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// A sender TidySafe does not know is not taken for a known one because of something both documents
// contain (§10.8, C117). In live mode it would be filed under the wrong name without a question.
func TestUnknownSenderIsNotAKnownOne(t *testing.T) {
	for _, c := range []struct{ name, known, label, unknown string }{
		{"the user's own address", "Gartenbau Muster GmbH\nKunde anna@example.net", "Gartenbau Muster",
			"Zahnarztpraxis Beispiel\nPatientin anna@example.net"},
		{"only mentioned", "Telemuster AG www.telemuster.example", "Telemuster",
			"Elektro Beispiel GmbH www.elektro-beispiel.example\nMontage Telemuster Router"},
	} {
		e := newEnv(t)
		e.setPolicy("mode: dry_run", "mode: live")
		d := e.startProcessing(t)
		doc := func(text string, day int) []byte {
			return docgen.TextPDF(fmt.Sprintf("%s\nBeleg %d\nDatum: %02d.11.2026", text, day, day))
		}
		d.next(t, e, "a1.pdf", doc(c.known, 1))
		d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: c.label, Date: "2026-11-01"})
		if r := d.next(t, e, "a2.pdf", doc(c.known, 2)); r.Counts.Filed != 1 {
			t.Errorf("%s: the known sender is no longer recognized: %+v", c.name, r.Counts)
		}
		if r := d.next(t, e, "b.pdf", doc(c.unknown, 5)); r.Counts.Filed != 0 || r.Counts.Review != 1 {
			t.Errorf("%s: filed as the known sender: %v", c.name, e.files("archive"))
		}
		d.stop()
	}
}

// A label corrected to another spelling is used for the next document (§10.8, C118).
func TestCorrectedLabelIsUsed(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	doc := func(day int) []byte {
		return docgen.TextPDF(fmt.Sprintf("Gartenbau Muster GmbH www.gartenbau.example\nBeleg %d\nDatum: %02d.11.2026", day, day))
	}
	d.next(t, e, "a1.pdf", doc(1))
	d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Gartenbau Muster", Date: "2026-11-01"})
	for day := 2; day <= 4; day++ {
		d.next(t, e, fmt.Sprintf("a%d.pdf", day), doc(day))
	}
	var id string
	if err := d.ix.DB().QueryRow(`SELECT file_id FROM files WHERE doc_date = '2026-11-04'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	var err error
	d.do(func() { _, err = d.Undo(id, "ui", "ui:admin") })
	if err != nil {
		t.Fatal(err)
	}
	d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Gartenbau Muster GmbH", Date: "2026-11-04"})
	d.next(t, e, "a5.pdf", doc(5))
	if got := strings.Join(e.files("archive"), " "); !strings.Contains(got, "2026-11-05_Gartenbau-Muster-GmbH_") {
		t.Errorf("the corrected label is not used: %s", got)
	}
}
