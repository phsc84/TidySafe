package pipeline

import (
	"fmt"
	"os"
	"path/filepath"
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

// The beginning of a text ends with a whole word (§9.4, C251): cut off at the limit, "Gartenbau Musterhausen" would
// be the known sender "Gartenbau Muster".
func TestCutNameIsNotTheSender(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	e.setPolicy("text_head_chars: 2000", "text_head_chars: 200")
	d := e.startProcessing(t)
	known := func(day int) []byte {
		return docgen.TextPDF(fmt.Sprintf("Gartenbau Muster\nBeleg %d\nDatum: %02d.11.2026", day, day))
	}
	d.next(t, e, "a1.pdf", known(1))
	d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Gartenbau Muster", Date: "2026-11-01"})
	if r := d.next(t, e, "a2.pdf", known(2)); r.Counts.Filed != 1 {
		t.Errorf("the known sender is not recognized: %+v", r.Counts)
	}
	text := "Zahnarztpraxis Beispiel\nDatum: 05.11.2026\n"
	for len(text) < 200-len("Gartenbau Muster") {
		if text += "x"; len(text)%40 == 0 && len(text) < 180 {
			text += "\n"
		}
	}
	text = text[:len(text)-1] + "\nGartenbau Musterhausen, Gartenstrasse 1"
	if r := d.next(t, e, "b.pdf", docgen.TextPDF(text)); r.Counts.Filed != 0 || r.Counts.Review != 1 {
		t.Errorf("filed as the known sender: %+v %v", r.Counts, e.files("archive"))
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

// The word a rule looks for is not the sender's name (§10.8, C210): a rule for the deposit statements of one
// bank does not make every deposit statement one of that bank.
func TestRuleWordIsNotTheSender(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	rule := `version: 1
rules:
  - id: r-0001
    enabled: true
    priority: 100
    match: { all: [ { field: text_head, contains: "Depotauszug" }, { field: text_head, contains: "Musterbank" } ] }
    set: { category: kontoauszug, issuer: Musterbank }
    meta: { created_at: 2026-12-03T09:12:44Z, created_by: manual, origin: "" }
`
	if err := os.WriteFile(filepath.Join(e.root, "rules", RulesFile), []byte(rule), 0o640); err != nil {
		t.Fatal(err)
	}
	d := e.startProcessing(t)
	doc := func(bank string, day int) []byte {
		return docgen.TextPDF(fmt.Sprintf("%s\nDepotauszug\nDatum: %02d.11.2026", bank, day))
	}
	for day := 1; day <= 2; day++ {
		if r := d.next(t, e, fmt.Sprintf("a%d.pdf", day), doc("Musterbank", day)); r.Counts.Filed != 1 {
			t.Fatalf("the rule does not file: %+v", r.Counts)
		}
	}
	if r := d.next(t, e, "b.pdf", doc("Sparkasse Beispiel", 5)); r.Counts.Filed != 0 || r.Counts.Review != 1 {
		t.Errorf("filed as the bank of the rule: %v", e.files("archive"))
	}
}

// An IBAN of another sender in a document does not make it one of that sender (§10.8, C211): the letter
// can speak of a payment to it.
func TestForeignIBANIsNotTheSender(t *testing.T) {
	const iban = "LI21 9999 9000 0007 7700 1"
	for _, c := range []struct{ name, known, other string }{
		{"another web address", "Gartenbau Muster GmbH www.gartenbau.example",
			"Sparkasse Beispiel www.sparkasse.example\nIhre Zahlung an Gartenbau Muster GmbH"},
		{"the sender is not named", "Gartenbau Muster GmbH", "Sparkasse Beispiel\nIhre Zahlung"},
	} {
		e := newEnv(t)
		e.setPolicy("mode: dry_run", "mode: live")
		d := e.startProcessing(t)
		doc := func(text string, day int) []byte {
			return docgen.TextPDF(fmt.Sprintf("%s\nBeleg %d\nIBAN %s\nDatum: %02d.11.2026", text, day, iban, day))
		}
		d.next(t, e, "a1.pdf", doc(c.known, 1))
		d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Gartenbau Muster", Date: "2026-11-01"})
		for i, day := range []int{5, 6} { // with one and with several documents of the sender
			if r := d.next(t, e, fmt.Sprintf("b%d.pdf", i), doc(c.other, day)); r.Counts.Filed != 0 || r.Counts.Review != 1 {
				t.Errorf("%s: filed as the owner of the IBAN: %v", c.name, e.files("archive"))
			}
			if r := d.next(t, e, fmt.Sprintf("a%d.pdf", i+2), doc(c.known, i+2)); r.Counts.Filed != 1 {
				t.Errorf("%s: the known sender is no longer recognized: %+v", c.name, r.Counts)
			}
		}
		d.stop()
	}
}

// A known sender's letter about a payment to another one is not one of the other (§10.8, C211).
func TestKnownSenderNamesForeignIBAN(t *testing.T) {
	const iban = "LI21 9999 9000 0007 7700 1"
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	doc := func(text string, day int) []byte {
		return docgen.TextPDF(fmt.Sprintf("%s\nBeleg %d\nDatum: %02d.11.2026", text, day, day))
	}
	d.next(t, e, "a1.pdf", doc("Gartenbau Muster GmbH\nIBAN "+iban, 1))
	d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Gartenbau Muster", Date: "2026-11-01"})
	d.next(t, e, "b1.pdf", doc("Telemuster AG", 2))
	d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Telemuster", Date: "2026-11-02"})
	d.next(t, e, "b2.pdf", doc("Telemuster AG\nZahlung an Gartenbau Muster GmbH\nIBAN "+iban, 5))
	if got := strings.Join(e.files("archive"), " "); strings.Contains(got, "2026-11-05_Gartenbau") {
		t.Errorf("filed as the owner of the IBAN: %s", got)
	}
}

// A corrected sender does not take over the name of the one that was proposed (§10.8, C210).
func TestCorrectedSenderKeepsItsOwnName(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	doc := func(text string, day int) []byte {
		return docgen.TextPDF(fmt.Sprintf("%s\nBeleg %d\nDatum: %02d.11.2026", text, day, day))
	}
	d.next(t, e, "a1.pdf", doc("Telemuster AG", 1))
	d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Telemuster", Date: "2026-11-01"})
	var id string
	if err := d.ix.DB().QueryRow(`SELECT file_id FROM files WHERE doc_date = '2026-11-01'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	var err error
	d.do(func() { _, err = d.Undo(id, "ui", "ui:admin") })
	if err != nil {
		t.Fatal(err)
	}
	d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Elektro Beispiel", Date: "2026-11-01"})
	if r := d.next(t, e, "a2.pdf", doc("Telemuster AG", 5)); r.Counts.Filed != 0 || r.Counts.Review != 1 {
		t.Errorf("filed as the corrected sender: %v", e.files("archive"))
	}
}

// The recorded name of a reference counts only if it names its sender; else the label as it stands in the
// document (C210).
func TestNamesIssuer(t *testing.T) {
	for _, c := range []struct {
		text, issuer string
		want         bool
	}{
		{"gartenbau muster gmbh", "Gartenbau Muster", true},
		{"muster & co. ag", "Muster-Co-AG", true},
		{"muster.ch", "Muster-ch", true},
		{"kontoauszug", "Musterbank", false},
		{"telemuster", "Elektro Beispiel", false},
	} {
		if got := namesIssuer(c.text, c.issuer); got != c.want {
			t.Errorf("%q for %q: %v", c.text, c.issuer, got)
		}
	}
}
