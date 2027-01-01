package pipeline

import (
	"fmt"
	"path"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// A document can come long after newer ones, e.g. when the user scans old paper. The latest documents tell where
// the next one belongs, but those of its own time can have been elsewhere: then TidySafe asks (§10.8, C256).
func TestOldDocumentFolder(t *testing.T) {
	for _, method := range []string{"rule", "archive"} {
		t.Run(method, func(t *testing.T) {
			e := newEnv(t)
			e.setPolicy("mode: dry_run", "mode: live")
			d := e.startProcessing(t)
			doc := func(date string) []byte {
				if method == "archive" {
					return letterOn(date, "Brief vom "+date)
				}
				return docgen.TextPDF("Musterwerk Energie AG\nRechnung\nRechnungsdatum: " + date + "\nTotal CHF 10.00")
			}
			for i, dir := range []string{"Wohnen/Strom/2026/", "Wohnen/Gas/2026/"} {
				before := strings.Join(e.files("archive"), "|")
				if r := d.next(t, e, fmt.Sprintf("d%d.pdf", i), doc([]string{"03.03.2026", "03.08.2026"}[i])); r.Counts.Review == 1 {
					d.fileLast(t, &ResolveValues{Category: "versicherung", Issuer: "Anna Beispiel", Date: "2026-03-03"})
				}
				for _, f := range e.files("archive") {
					if !strings.Contains(before, f) {
						d.moveInArchive(t, e, f, dir+path.Base(f))
					}
				}
			}
			for date, why := range map[string]string{"03.05.2026": "the one before it is in the old folder", "03.01.2026": "the first one is in the old folder"} {
				if r := d.next(t, e, date+".pdf", doc(date)); r.Counts.Review != 1 {
					t.Errorf("%s filed without a question, but %s: %v", date, why, e.files("archive"))
					continue
				}
				others := d.queryStr(t, `SELECT proposal_json->>'dirs' FROM review_items ORDER BY id DESC LIMIT 1`)
				if it := d.lastItem(t); it.reason != "folder_open" || others != `["Wohnen/Strom/{year}"]` {
					t.Errorf("%s: %s, others %s", date, it.reason, others)
				}
			}
			for _, date := range []string{"03.09.2026", "04.08.2026"} { // the second is older than the first, but not than the move
				if r := d.next(t, e, date+".pdf", doc(date)); r.Counts.Filed != 1 {
					t.Errorf("%s: %+v", date, r.Counts)
				}
			}
		})
	}
}

// Where the documents of its time really are counts, also if the user filed one there without teaching the folder.
func TestOldDocumentNotLearned(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	d.next(t, e, "a.pdf", letterOn("03.08.2026", "Brief 1"))
	d.fileLast(t, &ResolveValues{Category: "versicherung", Issuer: "Anna Beispiel", Date: "2026-08-03", Dir: "Wohnen/Neu", LearnScheme: true})
	d.next(t, e, "b.pdf", letterOn("03.03.2026", "Brief 2"))
	if r := d.lastItem(t); r.status == "open" {
		t.Fatalf("the only other document is in the same folder: %+v", r)
	}
	d.moveInArchive(t, e, "Wohnen/Neu/2026-03-03_Anna-Beispiel_Versicherung.pdf", "Wohnen/Alt/2026-03-03_Anna-Beispiel_Versicherung.pdf")
	d.next(t, e, "c.pdf", letterOn("03.04.2026", "Brief 3"))
	d.fileLast(t, &ResolveValues{Category: "versicherung", Issuer: "Anna Beispiel", Date: "2026-04-03", Dir: "Wohnen/Anderes"})
	if r := d.next(t, e, "d.pdf", letterOn("03.05.2026", "Brief 4")); r.Counts.Review != 1 {
		t.Errorf("filed without a question: %v", e.files("archive"))
	}
}

// The same for the folder of an account or client (C42).
func TestOldDocumentOfAClient(t *testing.T) {
	e, d := bankEnv(t)
	of := func(date string) []byte {
		return docgen.TextPDF("Musterbank\nSteuerauszug\nKundennummer 0012345\nDatum: " + date)
	}
	d.next(t, e, "a.pdf", of("31.03.2026"))
	d.fileLast(t, &ResolveValues{Category: "bankausweis", Issuer: "Musterbank", Date: "2026-03-31", Dir: "Bank/Alt", LearnScheme: true})
	d.next(t, e, "b.pdf", of("31.08.2026"))
	d.moveInArchive(t, e, "Bank/Alt/2026-08-31_Musterbank_Steuerausweis.pdf", "Bank/Neu/2026-08-31_Musterbank_Steuerausweis.pdf")
	if r := d.next(t, e, "c.pdf", of("30.04.2026")); r.Counts.Review != 1 {
		t.Errorf("%+v, %v", r.Counts, e.files("archive"))
	}
	if r := d.next(t, e, "d.pdf", of("30.09.2026")); r.Counts.Filed != 1 {
		t.Errorf("a new one: %+v", r.Counts)
	}
}

// The sender sent documents of another kind years ago, longer than the lookback. An old one can be of that kind.
func TestOldDocumentCategory(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	d.next(t, e, "a.pdf", letterOn("01.02.2022", "Brief 1"))
	d.fileLast(t, &ResolveValues{Category: "steuern", Issuer: "Anna Beispiel", Date: "2022-02-01"})
	d.knows(t, archived{rel: "Versicherungen/2026/a.pdf", method: "user", category: "versicherung", issuer: "Anna Beispiel", date: "2026-10-01", text: strings.Replace(letterText, "01.11.2026", "01.10.2026", 1)})
	if r := d.next(t, e, "b.pdf", letterOn("01.03.2022", "Brief 2")); r.Counts.Review != 1 {
		t.Errorf("filed without a question: %v", e.files("archive"))
	}
	if r := d.next(t, e, "c.pdf", letterOn("01.11.2026", "Brief 3")); r.Counts.Filed != 1 {
		t.Errorf("a new letter: %+v", r.Counts)
	}
}

// How a sender was paid at the time of an old invoice can be different from today.
func TestOldInvoicePayment(t *testing.T) {
	d := paymentsEnv(t)
	for i, m := range []string{"Zweitkarte", "Karte", "Karte", "Karte"} { // from January on
		day := fmt.Sprintf("2026-%02d-10", 1+3*i)
		d.knows(t, archived{rel: fmt.Sprintf("Rechnungen/2026/%d.pdf", i), method: "user", category: "rechnung", issuer: "Laden", date: day, payment: m,
			text: fmt.Sprintf("Rechnungsdatum: 10.%02d.2026", 1+3*i)})
	}
	w := dates.Window{Today: dates.Date{Y: 2026, M: 12, D: 7}, PastYears: 20, FutureDays: 31}
	for date, want := range map[string]string{"10.11.2026": "Karte", "10.05.2026": "Karte", "10.02.2026": "", "01.01.2026": ""} {
		var got *decide.Payment
		d.do(func() { got = d.payment("rechnung", "Laden", "Rechnungsdatum: "+date, w) })
		if got == nil || got.Method != want || (got.DateFrom != "") != (want != "") {
			t.Errorf("%s: %+v, want %q", date, got, want)
		}
	}
}
