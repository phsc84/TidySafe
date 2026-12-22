package pipeline

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

const payslipRule = `version: 1
rules:
  - id: r-0001
    enabled: true
    priority: 100
    match: { all: [ { field: text_head, contains: "Musteramt" }, { field: text_head, contains: "Lohnabrechnung" } ] }
    set: { category: steuern, issuer: Musteramt }
    date: { regex: '(?i)abrechnungsmonat:\D{0,80}?(\p{L}+ \d{4})', format: "January 2006" }
    meta: { created_at: 2026-12-01T09:00:00Z, created_by: manual, origin: "" }
`

func payslip(month, course string) []byte {
	return docgen.TextPDF("Musteramt Personal\nAbrechnungsmonat: " + month + "\nLohnabrechnung\nKurs vom " + course + "\nAuszahlung 100.00")
}

// Payslips state only their month (C133): they are learned from the archive and filed as there,
// …_2026-09, never by the date of a course they mention.
func TestMonthOnlyDocuments(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	if err := os.WriteFile(filepath.Join(e.root, "rules", RulesFile), []byte(payslipRule), 0o640); err != nil {
		t.Fatal(err)
	}
	e.archive("Steuern/2025/11.1XX_Lohn_Anna_Musteramt_2025-11.pdf", payslip("November 2025", "03.10.2025"))
	d := e.startProcessing(t)
	d.syncAll(e)
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE method = 'imported' AND doc_date = '2025-11' AND name_pattern LIKE '%{year}-{month}'`); n != 1 {
		t.Fatalf("the archived payslip is not learned: %d", n)
	}

	if r := d.next(t, e, "scan1.pdf", payslip("September 2026", "15.10.2026")); r.Counts.Filed != 1 {
		t.Fatalf("not filed: %+v", r.Counts)
	}
	if r := d.next(t, e, "scan2.pdf", payslip("Januar 2026", "15.12.2025")); r.Counts.Filed != 1 { // the year of the month, not of the course
		t.Fatalf("not filed: %+v", r.Counts)
	}
	for _, want := range []string{"Steuern/2026/11.1XX_Lohn_Anna_Musteramt_2026-09.pdf", "Steuern/2026/11.1XX_Lohn_Anna_Musteramt_2026-01.pdf"} {
		if !slices.Contains(e.files("archive"), want) {
			t.Errorf("%s is missing: %v", want, e.files("archive"))
		}
	}

	// The month cannot be read: ask, without the date of the course.
	if r := d.next(t, e, "scan3.pdf", payslip("0ktober 2026", "15.11.2026")); r.Counts.Review != 1 {
		t.Fatalf("not in review: %+v", r.Counts)
	}
	it := d.items(t)[0]
	if it.reason != "no_date" {
		t.Errorf("reason %s", it.reason)
	}
	var fe FieldErrors
	for _, bad := range []string{"2026", "2026-13", "2029-01"} {
		if _, err := d.resolve(t, it.id, ActionFile, &ResolveValues{Category: "steuern", Issuer: "Musteramt", Date: bad}, it.version); !errors.As(err, &fe) || fe["date"] == "" {
			t.Errorf("date %s: %v", bad, err)
		}
	}
	if _, err := d.resolve(t, it.id, ActionFile, &ResolveValues{Category: "steuern", Issuer: "Musteramt", Date: "2026-10"}, it.version); err != nil {
		t.Fatal(err)
	}
	if want := "Steuern/2026/11.1XX_Lohn_Anna_Musteramt_2026-10.pdf"; !slices.Contains(e.files("archive"), want) {
		t.Errorf("%s is missing: %v", want, e.files("archive"))
	}
}
