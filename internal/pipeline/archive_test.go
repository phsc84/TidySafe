package pipeline

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Archive match (M2.4, §10.8).

func letterOn(date string, extra ...string) []byte {
	return docgen.TextPDF(strings.Join(append([]string{strings.Replace(letterText, "01.11.2026", date, 1)}, extra...), "\n"))
}

// fileLast resolves the newest open review item with values.
func (r *running) fileLast(t *testing.T, v *ResolveValues) ResolveResult {
	t.Helper()
	it := r.items(t)
	last := it[len(it)-1]
	if last.status != "open" {
		t.Fatalf("last item %+v", last)
	}
	res, err := r.resolve(t, last.id, ActionFile, v, last.version)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (r *running) next(t *testing.T, e *env, name string, data []byte) RunResult {
	t.Helper()
	e.clk.Advance(time.Minute)
	e.inbox(name, data)
	return r.settle(t, e)
}

func TestArchiveMatch(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)

	// 1. The first letter has no rule: the user files it and teaches a scheme.
	if r := d.next(t, e, "brief1.pdf", letterOn("01.11.2026")); r.Counts.Review != 1 {
		t.Fatalf("first letter: %+v", r.Counts)
	}
	first := d.fileLast(t, &ResolveValues{Category: "versicherung", Issuer: "Anna Beispiel", Date: "2026-11-01",
		Dir: "Privat/Briefe/2026", Name: "2026-11-01_Anna-Beispiel_Brief", LearnScheme: true})

	// 2. The next letter of the sender is filed like the reference, with its scheme.
	if r := d.next(t, e, "brief2.pdf", letterOn("05.11.2026", "Zweiter Brief")); r.Counts.Filed != 1 {
		t.Fatalf("second letter: %+v %v", r.Counts, eventNames(e.events()))
	}
	want := "Privat/Briefe/2026/2026-11-05_Anna-Beispiel_Brief.pdf"
	if got := e.files("archive"); len(got) != 2 || got[1] != want {
		t.Errorf("archive: %v, want %s next to %s", got, want, first.Target)
	}
	cls := eventsNamed(e.events(), "classification")
	c := cls[len(cls)-1]
	if c.Data["method"] != "archive" || c.Data["key_kind"] != "issuer_text" || c.Data["category"] != "versicherung" ||
		fmt.Sprint(c.Data["group_size"]) != "1" || c.Data["archive_signal_conflict"] != false {
		t.Errorf("classification: %v", c.Data)
	}
	dec := eventsNamed(e.events(), "decision")
	if last := dec[len(dec)-1]; last.Data["reason"] != "archive_match" || last.Data["issuer_text"] != "anna beispiel" || last.Data["date_source"] != "generic" {
		t.Errorf("decision: %v", last.Data)
	}

	// 3. A signal term of another category (steuern) and none of versicherung: no match.
	if r := d.next(t, e, "brief3.pdf", letterOn("06.11.2026", "Steuerauszug 2025")); r.Counts.Review != 1 {
		t.Fatalf("signal term: %+v", r.Counts)
	}
	cls = eventsNamed(e.events(), "classification")
	if c := cls[len(cls)-1]; c.Data["archive_signal_conflict"] != true {
		t.Errorf("signal conflict not noted: %v", c.Data)
	}
	if dec := eventsNamed(e.events(), "decision"); dec[len(dec)-1].Data["reason"] != "no_rule" {
		t.Errorf("signal conflict continues with row 18: %v", dec[len(dec)-1].Data)
	}

	// 4. Filed as steuern by the user: the sender now has two categories → ambiguous, no match.
	d.fileLast(t, &ResolveValues{Category: "steuern", Issuer: "Anna Beispiel", Date: "2026-11-06"})
	n := len(eventsNamed(e.events(), "classification"))
	if r := d.next(t, e, "brief4.pdf", letterOn("07.11.2026", "Vierter Brief")); r.Counts.Review != 1 {
		t.Fatalf("ambiguous sender: %+v", r.Counts)
	}
	if got := len(eventsNamed(e.events(), "classification")); got != n {
		t.Errorf("an ambiguous sender is not matched (classification events %d → %d)", n, got)
	}
}

func TestArchiveMatchByIBAN(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	iban := "CH12 9999 9000 0006 5432 1"
	d.next(t, e, "h1.pdf", docgen.TextPDF("Beispiel Handwerk GmbH\nRechnung 1\nDatum: 02.11.2026\nIBAN "+iban))
	d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Handwerk", Date: "2026-11-02"})
	// No issuer words, only the same single foreign IBAN.
	if r := d.next(t, e, "h2.pdf", docgen.TextPDF("Zahlungserinnerung\nDatum: 09.11.2026\nBitte auf IBAN "+iban)); r.Counts.Filed != 1 {
		t.Fatalf("iban match: %+v", r.Counts)
	}
	cls := eventsNamed(e.events(), "classification")
	if c := cls[len(cls)-1]; c.Data["key_kind"] != "iban" || c.Data["issuer"] != "Handwerk" {
		t.Errorf("classification: %v", c.Data)
	}
	if got := e.files("archive"); len(got) != 2 || got[1] != "Rechnungen/2026/2026-11-09_Handwerk_Rechnung.pdf" {
		t.Errorf("archive: %v", got)
	}
}
