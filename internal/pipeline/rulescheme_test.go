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

// A sender with two contracts in one folder, told apart by a word in the name: the word of the latest
// document must not stand in the name of the next one, which can be of the other contract (C217).
func TestTwoNamesOfOneSender(t *testing.T) {
	for _, method := range []string{"rule", "archive"} {
		for name, c := range map[string]struct {
			words []string // in the names the user gave
			want  string
		}{
			"to and fro":   {[]string{"Auto", "Haushalt", "Auto"}, ""},
			"renamed once": {[]string{"Auto", "Haushalt"}, "Haushalt"},
			"settled":      {[]string{"Haushalt", "Auto", "Haushalt", "Haushalt", "Haushalt"}, "Haushalt"},
		} {
			t.Run(name+" by "+method, func(t *testing.T) {
				e := newEnv(t)
				e.setPolicy("mode: dry_run", "mode: live")
				d := e.startProcessing(t)
				doc := func(month int) []byte {
					date := fmt.Sprintf("03.%02d.2026", month)
					if method == "archive" {
						return letterOn(date, fmt.Sprint("Brief ", month))
					}
					return docgen.TextPDF(fmt.Sprintf("Musterwerk Energie AG\nRechnung Nr. %d\nRechnungsdatum: %s\nTotal CHF 10.00", month, date))
				}
				for i, word := range c.words {
					before := e.files("archive")
					if r := d.next(t, e, fmt.Sprintf("d%d.pdf", i), doc(i+1)); r.Counts.Review == 1 {
						d.fileLast(t, &ResolveValues{Category: "versicherung", Issuer: "Anna Beispiel", Date: fmt.Sprintf("2026-%02d-03", i+1)})
					}
					for _, f := range e.files("archive") {
						to := path.Dir(f) + fmt.Sprintf("/2026-%02d-03 Police %s.pdf", i+1, word)
						if !slices.Contains(before, f) && f != to {
							d.moveInArchive(t, e, f, to)
						}
					}
				}
				before := e.files("archive")
				if r := d.next(t, e, "next.pdf", doc(9)); r.Counts.Filed != 1 {
					t.Fatalf("not filed: %+v", r.Counts)
				}
				for _, f := range e.files("archive") {
					if !slices.Contains(before, f) && (strings.Contains(f, "Police") != (c.want != "") || !strings.Contains(f, c.want)) {
						t.Errorf("name %s", path.Base(f))
					}
				}
			})
		}
	}
}

// The user adds the number of an invoice to its name. The next invoice has another number and must not get that
// one. A number that stands in the next document, too, is that of a contract, and one that stands in neither is of
// the user's own filing system: both stay (C219).
func TestNumberInLearnedName(t *testing.T) {
	for name, number := range map[string]string{"Rechnung 4711": "4711", "Vertrag 88123": "", "Ablage 555": ""} {
		for _, method := range []string{"rule", "archive"} {
			t.Run(name+" by "+method, func(t *testing.T) {
				e := newEnv(t)
				e.setPolicy("mode: dry_run", "mode: live")
				d := e.startProcessing(t)
				doc := func(nr int, date string) []byte {
					if method == "archive" {
						return letterOn(date, fmt.Sprintf("Vertrag 88.123\nRechnung %d", nr))
					}
					return docgen.TextPDF(fmt.Sprintf("Musterwerk Energie AG\nRechnung Nr. %d\nVertrag 88.123\nRechnungsdatum: %s\nTotal CHF 10.00", nr, date))
				}
				if r := d.next(t, e, "a.pdf", doc(4711, "03.01.2026")); r.Counts.Review == 1 {
					d.fileLast(t, &ResolveValues{Category: "versicherung", Issuer: "Anna Beispiel", Date: "2026-01-03"})
				}
				first := e.files("archive")[0]
				renamed := path.Dir(first) + "/2026-01-03 " + name + ".pdf"
				d.moveInArchive(t, e, first, renamed)
				if number != "" { // an older version has given the name to another document already
					copied := path.Dir(first) + "/2026-01-20 " + name + ".pdf"
					e.archive(copied, doc(4700, "20.01.2026"))
					d.sync(t, e)
					d.do(func() {
						if _, err := d.ix.DB().Exec("UPDATE files SET (method, category, issuer, issuer_text, doc_date, dir_pattern, name_pattern) = (SELECT 'archive', category, issuer, issuer_text, '2026-01-20', dir_pattern, name_pattern FROM files WHERE rel_path = ?) WHERE rel_path = ?", renamed, copied); err != nil {
							t.Error(err)
						}
					})
				}
				if r := d.next(t, e, "b.pdf", doc(4712, "03.02.2026")); r.Counts.Filed != 1 {
					t.Fatalf("not filed: %+v", r.Counts)
				}
				for _, f := range e.files("archive") {
					if !strings.Contains(f, "/2026-01") && (number != "" && strings.Contains(f, number) || number == "" && path.Base(f) != "2026-02-03 "+name+".pdf") {
						t.Errorf("filed as %s", f)
					}
				}
			})
		}
	}
}
