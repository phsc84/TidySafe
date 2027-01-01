package pipeline

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

func powerBill(day string) []byte {
	return docgen.TextPDF(fmt.Sprintf("Musterstrom Genossenschaft\nIhre Stromabrechnung vom %s\nVerbrauch Hochtarif Niedertarif Netznutzung Grundgebuehr\nZaehlerstand alt neu Differenz\nwww.musterstrom.example", day))
}

// powerArchive has three bills in a folder of the user's own, with names no template knows.
func powerArchive(e *env) {
	for _, m := range []string{"01", "02", "03"} {
		e.archive("Wohnen/Strom/2026/Stromrechnung 2026-"+m+".pdf", powerBill("15."+m+".2026"))
	}
	e.archive("Privat/Reisen/Ferien 2026.pdf", docgen.TextPDF("Reisebuero Beispiel\nBuchungsbestaetigung fuer Ihre Reise ans Meer\nHotel Abflug Rueckflug Fruehstueck"))
}

func (r *running) proposed(t *testing.T) (reason, dir string) {
	t.Helper()
	it := r.lastItem(t)
	if err := r.ix.DB().QueryRow(`SELECT reason, COALESCE(proposal_json->>'dir_pattern', '') FROM review_items WHERE id = ?`, it.id).Scan(&reason, &dir); err != nil {
		t.Fatal(err)
	}
	return reason, dir
}

// A document like archived ones that follow no template goes to review with their folder, also in
// live; filed once, the sender is known (§10.9, C125).
func TestPrecedent(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	powerArchive(e)
	if r := d.mustIndex(t, control.IndexArchiveArgs{}); r.Imported != 0 || r.Added != 4 {
		t.Fatalf("index: %+v", r)
	}
	if n := len(eventsNamed(e.events(), "extraction_done")); n != 4 {
		t.Errorf("%d archived documents read, want 4", n)
	}
	if r := d.next(t, e, "scan1.pdf", powerBill("15.04.2026")); r.Counts.Review != 1 {
		t.Fatalf("bill: %+v", r.Counts)
	}
	if reason, dir := d.proposed(t); reason != "like_archived" || dir != "Wohnen/Strom/{year}" {
		t.Errorf("proposal: %s %q", reason, dir)
	}
	c := eventsNamed(e.events(), "classification")
	last := c[len(c)-1].Data
	if refs, _ := last["ref_file_ids"].([]any); last["method"] != "precedent" || len(refs) != 3 || last["category"] != "" {
		t.Errorf("classification: %v", last)
	}
	// The user chooses the category the precedent left open, and the folder stays.
	d.fileLast(t, &ResolveValues{Category: "versicherung", Issuer: "Musterstrom", Date: "2026-04-15"})
	var rel string
	d.ix.DB().QueryRow(`SELECT rel_path FROM files WHERE method = 'user'`).Scan(&rel)
	if !strings.HasPrefix(rel, "Wohnen/Strom/2026/") {
		t.Errorf("filed to %s", rel)
	}
	if r := d.next(t, e, "scan2.pdf", powerBill("15.05.2026")); r.Counts.Filed != 1 {
		t.Errorf("the sender is known now: %+v", r.Counts)
	}

	// Another kind of document is not like any of them.
	d.next(t, e, "x.pdf", docgen.TextPDF("Tierarztpraxis Muster\nImpfung Katze Kontrolle Wurmkur\nDatum: 01.06.2026"))
	if reason, dir := d.proposed(t); reason != "no_rule" || dir != "" {
		t.Errorf("unlike document: %s %q", reason, dir)
	}
}

func TestPrecedentSeveralFolders(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	powerArchive(e)
	e.archive("Ferienhaus/2026/Strom 2026-04.pdf", docgen.TextPDF("Musterstrom Genossenschaft\nIhre Stromabrechnung Ferienhaus\nVerbrauch Hochtarif Netznutzung\nwww.musterstrom.example"))
	d.mustIndex(t, control.IndexArchiveArgs{})
	d.next(t, e, "scan.pdf", powerBill("15.05.2026"))
	var dirs string
	if err := d.ix.DB().QueryRow(`SELECT COALESCE(proposal_json->>'dirs', '') FROM review_items WHERE id = ?`, d.lastItem(t).id).Scan(&dirs); err != nil {
		t.Fatal(err)
	}
	if _, dir := d.proposed(t); dir != "Wohnen/Strom/{year}" || dirs != `["Ferienhaus/{year}"]` {
		t.Errorf("folder %q, others %s", dir, dirs)
	}
}

// The model fills in what the archive does not know, and the journal says which values are its.
func TestPrecedentWithModel(t *testing.T) {
	e := newEnv(t)
	m, opt := e.withModel(t, "live")
	d := e.startProcessing(t, opt)
	powerArchive(e)
	d.mustIndex(t, control.IndexArchiveArgs{})
	m.set(says("rechnung", "Musterstrom Genossenschaft", "2026-04-15"))
	if r := d.next(t, e, "scan.pdf", powerBill("15.04.2026")); r.Counts.Review != 1 || r.Counts.Filed != 0 {
		t.Fatalf("%+v", r.Counts)
	}
	if reason, dir := d.proposed(t); reason != "like_archived" || dir != "Wohnen/Strom/{year}" {
		t.Errorf("proposal: %s %q", reason, dir)
	}
	c := eventsNamed(e.events(), "classification")
	last := c[len(c)-1].Data
	if last["method"] != "precedent" || last["category"] != "rechnung" || last["issuer"] != "Musterstrom Genossenschaft" || fmt.Sprint(last["from_model"]) != "[category sender]" {
		t.Errorf("classification: %v", last)
	}
	// Without the server the document waits, as for any other question to the model (row 19).
	m.set(func(llm.Input) (llm.Output, error) { return llm.Output{}, llm.ErrUnavailable })
	if r := d.next(t, e, "scan2.pdf", powerBill("15.06.2026")); r.Counts.Deferred != 1 {
		t.Errorf("model away: %+v", r.Counts)
	}
}

func TestSimilarity(t *testing.T) {
	fs := &forms{byID: map[string]form{}, ids: map[string]int32{}}
	add := func(id, text string) []int32 {
		w := fs.words(foldCase.String(text))
		fs.byID[id] = form{words: w}
		for _, i := range w {
			fs.df[i]++
		}
		return w
	}
	a := add("a", "Rechnung Musterwerk 123 Strom Netz")
	b := add("b", "Rechnung Musterwerk 456 Strom Netz")
	c := add("c", "Rechnung Tierarzt Katze Impfung")
	if !slices.Equal(a, b) || fs.similarity(a, b) != 1000 { // numbers do not count
		t.Errorf("same form: %d", fs.similarity(a, b))
	}
	if s := fs.similarity(a, c); s <= 0 || s >= minSimilarity {
		t.Errorf("one common word: %d", s)
	}
	if s := fs.similarity(a, nil); s != 0 {
		t.Errorf("empty text: %d", s)
	}
}

// A yearly document in a folder by tax year that several categories share, with the same name every year: the
// newest of the earlier ones is the reference, and folder, category and name are right (C258, C259, C260).
func TestPrecedentEveryYear(t *testing.T) {
	assessment := func(year int, more string) []byte {
		return docgen.TextPDF(fmt.Sprintf("Gemeinde Musterdorf\nGemeindekasse Musterdorf\nSteuerjahr %d\nVeranlagung und Rechnung\nDatum: 05.11.%d\nPflichtig Tarif Verheiratet Vermoegen Erwerb Zuschlag\nLandessteuer Gemeindesteuer Abzug Betrag Franken Zahlbar\nEinsprache Frist Tage Zustellung Gemeindeverwaltung Konto Zinsen Rate Total %s", year, year+1, more))
	}
	e := newEnv(t)
	e.setPolicy("    dir: \"Steuern/{year}\"\n", "    dir: \"Steuern/{year}\"\n    tax_year: true\n")
	e.setPolicy(`dir: "Versicherungen/{year}"`, `dir: "Steuern/{year}"`)
	m, opt := e.withModel(t, "supervised")
	m.set(says("steuern", "Gemeinde Musterdorf", "2026-11-05"))
	d := e.startProcessing(t, opt)
	e.archive("Steuern/2022/10_Verfuegung.pdf", assessment(2022, ""))
	e.archive("Steuern/2023/10_Verfuegung.pdf", assessment(2023, ""))
	e.archive("Steuern/2024/10_Verfuegung.pdf", assessment(2024, "gescannt")) // a little less similar
	e.archive("Steuern/2024/Muster-AG_2024-03-01_Versicherung.pdf", docgen.TextPDF("Muster AG\nPolice\nDatum: 01.03.2024"))
	d.mustIndex(t, control.IndexArchiveArgs{})
	d.next(t, e, "scan.pdf", assessment(2025, ""))

	c := eventsNamed(e.events(), "classification")
	last := c[len(c)-1].Data
	refs, _ := last["ref_file_ids"].([]any)
	var newest string
	d.ix.DB().QueryRow(`SELECT file_id FROM files WHERE rel_path = 'Steuern/2024/10_Verfuegung.pdf'`).Scan(&newest)
	if last["method"] != "precedent" || last["category"] != "steuern" || last["name_pattern"] != "10_Verfuegung" || len(refs) != 3 || newest == "" || last["ref_file_id"] != newest {
		t.Errorf("classification: %v", last)
	}
	d.fileLast(t, &ResolveValues{Category: "steuern", Issuer: "Gemeinde Musterdorf", Date: "2026-11-05"})
	var rel string
	d.ix.DB().QueryRow(`SELECT rel_path FROM files WHERE method = 'user'`).Scan(&rel)
	if rel != "Steuern/2025/10_Verfuegung.pdf" {
		t.Errorf("filed to %s", rel)
	}
}
