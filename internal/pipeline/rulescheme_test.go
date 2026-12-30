package pipeline

import (
	"fmt"
	"path"
	"slices"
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

// A sender with two contracts, each with its own folder: the latest document does not tell where the next
// one belongs. TidySafe asks until it is clear again (C216).
func TestTwoFoldersOfOneSender(t *testing.T) {
	const power, gas = "Wohnen/Strom/2026/", "Wohnen/Gas/2026/"
	for _, c := range []struct {
		name  string
		dates [3]string
		dirs  [3]string
		other string // folder offered beside the latest one; "" = filed without a question
	}{
		{"to and fro", [3]string{"03.07.2026", "03.08.2026", "03.09.2026"}, [3]string{power, gas, power}, "Wohnen/Gas/{year}"},
		{"same day", [3]string{"03.08.2026", "03.09.2026", "03.09.2026"}, [3]string{power, power, gas}, "Wohnen/Strom/{year}"},
		{"moved once", [3]string{"03.07.2026", "03.08.2026", "03.09.2026"}, [3]string{power, power, gas}, ""},
	} {
		for _, method := range []string{"rule", "archive"} {
			t.Run(c.name+" by "+method, func(t *testing.T) {
				e := newEnv(t)
				e.setPolicy("mode: dry_run", "mode: live")
				d := e.startProcessing(t)
				doc := func(nr, date string) []byte {
					if method == "archive" {
						return letterOn(date, "Vertrag "+nr)
					}
					return docgen.TextPDF("Musterwerk Energie AG\nRechnung Nr. " + nr + "\nRechnungsdatum: " + date + "\nTotal CHF 10.00")
				}
				for i, date := range c.dates {
					before := e.files("archive")
					r := d.next(t, e, fmt.Sprintf("d%d.pdf", i), doc(fmt.Sprint(i), date))
					if r.Counts.Review == 1 { // the first letter; later ones if it is not clear
						it := d.lastItem(t)
						v := &ResolveValues{Category: "versicherung", Issuer: "Anna Beispiel", Date: "2026-07-03"}
						if i > 0 {
							t.Fatalf("document %d: %s", i, it.reason)
						}
						if c.name == "same day" {
							v.Date = "2026-08-03"
						}
						d.fileLast(t, v)
					}
					for _, f := range e.files("archive") {
						if !slices.Contains(before, f) && !strings.HasPrefix(f, c.dirs[i]) {
							d.moveInArchive(t, e, f, c.dirs[i]+path.Base(f))
						}
					}
				}
				r := d.next(t, e, "next.pdf", doc("9", "03.10.2026"))
				if c.other == "" {
					if r.Counts.Filed != 1 {
						t.Errorf("a new folder is the folder from now on: %+v", r.Counts)
					}
					return
				}
				if r.Counts.Review != 1 {
					t.Fatalf("filed without a question: %v", e.files("archive"))
				}
				it := d.lastItem(t)
				dir, others := d.queryStr(t, `SELECT proposal_json->>'dir_pattern' FROM review_items ORDER BY id DESC LIMIT 1`), d.queryStr(t, `SELECT proposal_json->>'dirs' FROM review_items ORDER BY id DESC LIMIT 1`)
				if it.reason != "folder_open" || others != `["`+c.other+`"]` || dir == "" || dir == c.other {
					t.Errorf("%s, folder %q, others %s", it.reason, dir, others)
				}
			})
		}
	}
}
