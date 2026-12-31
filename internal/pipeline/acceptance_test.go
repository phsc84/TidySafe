//go:build integration

package pipeline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// M1 acceptance (SPEC §24): 50 generated documents in the inbox give
// the expected decisions in dry_run, nothing is moved, and re-scans add no events. The crash
// points are the executor's faultinject tests (run with -tags faultinject).
//
// Run on the Mac: scripts\mac-test.ps1 -Tags integration,faultinject

// Expected outcomes besides the decision kinds.
const (
	silent = "silent" // no event at all for this name (same content as an earlier file: memoized)
)

type acceptDoc struct {
	name   string
	data   []byte
	kind   string // decision kind, decide.Defer for a file that never becomes complete, or silent
	reason string
	dst    string // archive path of a dry-run file decision
	adv    *docgen.Adversarial
}

const (
	ibanCH = "CH12 9999 9000 0006 5432 1" // foreign IBAN (allowlisted fixture)
	ibanLI = "LI78 9999 9000 0001 2345 6" // own account "Privat" in the example policy
)

func invoice(nr, date string, extra ...string) string {
	return strings.Join(append([]string{"Musterwerk Energie AG", "Industriestrasse 1, 9490 Musterdorf",
		"Rechnung Nr. " + nr, "Rechnungsdatum: " + date, "Stromlieferung Oktober 2026",
		"Total zu bezahlen CHF 123.45", "Zahlbar innert 30 Tagen auf IBAN " + ibanCH}, extra...), "\n")
}

func statement(title, date string, extra ...string) string {
	return strings.Join(append([]string{"Beispielbank", title, "Konto " + ibanLI, "Auszugsdatum: " + date,
		"Saldo CHF 1'234.50"}, extra...), "\n")
}

// acceptRule is added to the example rules for row 12: its issuer passes the rule grammar but
// sanitizes to empty (§11).
const acceptRule = `
  - id: r-0005
    enabled: true
    priority: 100
    match:
      all:
        - { field: text_head, contains: "Punktgruppe Test AG" }
    set: { category: rechnung, issuer: "..." }
    meta: { created_at: 2026-12-03T09:40:00Z, created_by: manual, origin: "" }
`

func acceptDocs(t *testing.T, tools docgen.Tools) []acceptDoc {
	t.Helper()
	ctx := context.Background()
	must := func(b []byte, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	scan := func(pages ...string) []byte { return must(tools.ScannedPDF(ctx, 300, pages...)) }
	photo := func(f docgen.Format, text string) []byte { return must(tools.Image(ctx, f, 300, text)) }
	blank := func(f docgen.Format) []byte {
		return must(docgen.Encode(f, whitePage(1240, 1754), 150))
	}
	letter := "Anna Beispiel\nMusterweg 5, 9490 Musterdorf\nLiebe Grüsse aus den Ferien\nWir sehen uns bald.\nDatum: 01.11.2026"
	rech := "Rechnungen/%s/%s_Musterwerk_Rechnung.pdf"
	r1 := func(year, date string) string { return fmt.Sprintf(rech, year, date) }

	docs := []acceptDoc{
		// Row 13, rule r-0001 in every format (text, scan, images, HEIC).
		{name: "r1-text.pdf", data: docgen.TextPDF(invoice("2026-11-0001", "03.11.2026")), kind: "file", reason: "rule_match", dst: r1("2026", "2026-11-03")},
		{name: "r1-two-pages.pdf", data: docgen.TextPDF(invoice("2026-10-0002", "15.10.2026"), "Seite 2\nDetails zum Verbrauch"), kind: "file", reason: "rule_match", dst: r1("2026", "2026-10-15")},
		{name: "r1-scan.pdf", data: scan(invoice("2026-09-0003", "05.09.2026")), kind: "file", reason: "rule_match", dst: r1("2026", "2026-09-05")},
		{name: "r1-photo.png", data: photo(docgen.PNG, invoice("2026-08-0004", "04.08.2026")), kind: "file", reason: "rule_match", dst: ext(r1("2026", "2026-08-04"), ".png")},
		{name: "r1-photo.jpg", data: photo(docgen.JPEG, invoice("2026-07-0005", "06.07.2026")), kind: "file", reason: "rule_match", dst: ext(r1("2026", "2026-07-06"), ".jpg")},
		{name: "r1-photo.tif", data: photo(docgen.TIFF, invoice("2026-06-0007", "08.06.2026")), kind: "file", reason: "rule_match", dst: ext(r1("2026", "2026-06-08"), ".tif")},
		{name: "r1-photo.heic", data: photo(docgen.HEIC, invoice("2026-05-0008", "11.05.2026")), kind: "file", reason: "rule_match", dst: ext(r1("2026", "2026-05-11"), ".heic")},
		{name: "r1-upper.PDF", data: docgen.TextPDF(invoice("2026-04-0009", "13.04.2026")), kind: "file", reason: "rule_match", dst: r1("2026", "2026-04-13")},
		{name: "Rechnung März.pdf", data: docgen.TextPDF(invoice("2026-03-0010", "16.03.2026")), kind: "file", reason: "rule_match", dst: r1("2026", "2026-03-16")},
		{name: "r1-2010.pdf", data: docgen.TextPDF(invoice("2010-06-0011", "15.06.2010")), kind: "file", reason: "rule_match", dst: r1("2010", "2010-06-15")},
		{name: "r1-future.pdf", data: docgen.TextPDF(invoice("2026-12-0012", "20.12.2026")), kind: "file", reason: "rule_match", dst: r1("2026", "2026-12-20")},
		{name: "r1-short-date.pdf", data: docgen.TextPDF(invoice("2026-02-0013", "2.2.2026")), kind: "file", reason: "rule_match", dst: r1("2026", "2026-02-02")},
		// Row 13, rules r-0002 (own account → {account?}), r-0003, r-0004 (priority over r-0002).
		{name: "konto.pdf", data: docgen.TextPDF(statement("Kontoauszug November 2026", "30.11.2026")), kind: "file", reason: "rule_match", dst: "Bank/Kontoauszuege/2026/2026-11-30_Beispielbank_Kontoauszug_Privat.pdf"},
		{name: "konto-scan.pdf", data: scan(statement("Kontoauszug Oktober 2026", "31.10.2026")), kind: "file", reason: "rule_match", dst: "Bank/Kontoauszuege/2026/2026-10-31_Beispielbank_Kontoauszug_Privat.pdf"},
		{name: "konto-period.pdf", data: docgen.TextPDF("Beispielbank\nKontoauszug\nKonto " + ibanLI + "\nPeriode vom 01.09.2026 bis 30.09.2026"), kind: "file", reason: "rule_match", dst: "Bank/Kontoauszuege/2026/2026-09-30_Beispielbank_Kontoauszug_Privat.pdf"},
		{name: "police.pdf", data: docgen.TextPDF("Versicherung Muster AG\nPolice Nr. 4711-55\nHausrat\nDatum: 01.07.2026"), kind: "file", reason: "rule_match", dst: "Versicherungen/2026/2026-07-01_Versicherung-Muster_Versicherung.pdf"},
		{name: "police.png", data: photo(docgen.PNG, "Versicherung Muster AG\nPraemienrechnung 2027\nDatum: 02.12.2026"), kind: "file", reason: "rule_match", dst: "Versicherungen/2026/2026-12-02_Versicherung-Muster_Versicherung.png"},
		{name: "steuer.pdf", data: docgen.TextPDF(statement("Steuerauszug 2025", "15.01.2026", "Kontoauszug-Beilage")), kind: "file", reason: "rule_match", dst: "Steuern/2026/2026-01-15_Beispielbank_Steuerdokument.pdf"},
		{name: "zinsausweis.pdf", data: docgen.TextPDF("Beispielbank\nZinsausweis 2025\nStichtag: 31.12.2025"), kind: "file", reason: "rule_match", dst: "Steuern/2025/2025-12-31_Beispielbank_Steuerdokument.pdf"},
		{name: "steuer-scan.pdf", data: scan("Beispielbank\nSteuerverzeichnis 2025\nStichtag: 31.12.2025\nWertschriften"), kind: "file", reason: "rule_match", dst: "Steuern/2025/2025-12-31_Beispielbank_Steuerdokument.pdf"},
		// Rows 9–12.
		{name: "conflict.pdf", data: docgen.TextPDF("Musterwerk Energie AG\nKontoauszug und Rechnung\nKonto " + ibanLI + "\nRechnungsdatum: 01.11.2026"), kind: "review", reason: "rule_conflict"},
		{name: "r1-two-dates.pdf", data: docgen.TextPDF(invoice("2026-11-0014", "01.11.2026", "Rechnungsdatum: 02.11.2026")), kind: "review", reason: "date_ambiguous"},
		{name: "konto-ambiguous.pdf", data: docgen.TextPDF("Beispielbank\nKontoauszug\nKonto " + ibanLI + "\nDatum: 01.10.2026\nDatum: 05.10.2026"), kind: "review", reason: "date_ambiguous"},
		{name: "r1-1990.pdf", data: docgen.TextPDF(invoice("1990-01-0015", "01.01.1990")), kind: "review", reason: "date_ambiguous"}, // outside the window (C222)
		{name: "r1-2027.pdf", data: docgen.TextPDF(invoice("2027-03-0016", "15.03.2027")), kind: "review", reason: "date_ambiguous"},
		{name: "konto-nodate.pdf", data: docgen.TextPDF("Beispielbank\nKontoauszug\nKonto " + ibanLI + "\nSaldo CHF 10.00"), kind: "review", reason: "no_date"},
		{name: "invalid-issuer.pdf", data: docgen.TextPDF("Punktgruppe Test AG\nRechnung\nDatum: 10.11.2026"), kind: "review", reason: "invalid_issuer"},
		// Row 18: no rule matches.
		{name: "brief.pdf", data: docgen.TextPDF(letter), kind: "review", reason: "no_rule"},
		{name: "brief-scan.pdf", data: scan(letter + "\nPS: Bis bald"), kind: "review", reason: "no_rule"},
		{name: "brief.tif", data: photo(docgen.TIFF, "Notiz\nTermin beim Zahnarzt am 12.12.2026"), kind: "review", reason: "no_rule"},
		{name: "invoice-en.pdf", data: docgen.TextPDF("Example Services Ltd\nInvoice date: 2026-11-12\nAmount due GBP 40.00"), kind: "review", reason: "no_rule"},
		{name: "mahnung.pdf", data: docgen.TextPDF("Musterwerk Energie AG\nMahnung zur Rechnung 2026-10-0002\nDatum: 20.11.2026"), kind: "review", reason: "no_rule"},
		{name: "konto-foreign.pdf", data: docgen.TextPDF("Beispielbank\nKontoauszug\nKonto " + ibanCH + "\nAuszugsdatum: 30.11.2026"), kind: "review", reason: "no_rule"},
		{name: "blank-page.pdf", data: docgen.TextPDF(""), kind: "review", reason: "no_rule"},
		{name: "blank.png", data: blank(docgen.PNG), kind: "review", reason: "no_rule"},
		// Rows 5, 6, 7, 8.
		{name: "fake.jpg", data: []byte("hello, I am not a JPEG"), kind: "review", reason: "unsupported_type"},
		{name: "pdf-as.png", data: docgen.TextPDF("a PDF named .png"), kind: "review", reason: "unsupported_type"},
		{name: "notes.txt", data: []byte("plain text notes\n"), kind: "review", reason: "unsupported_type"},
		{name: "letter.docx", data: []byte("PK\x03\x04\x14\x00\x06\x00word/document.xml"), kind: "review", reason: "unsupported_type"},
		{name: "corrupt.pdf", data: []byte("%PDF-1.4\nthis is not really a pdf\n%%EOF\n"), kind: "review", reason: "extraction_failed"},
		{name: "broken.png", data: []byte("\x89PNG\r\n\x1a\nbroken image data"), kind: "review", reason: "extraction_failed"},
		{name: "huge.pdf", kind: "review", reason: "too_large"}, // written sparse below
		{name: "dup-of-archive.pdf", data: docgen.TextPDF(invoice("2026-01-0017", "12.01.2026")), kind: "duplicate", reason: "duplicate_of_archive"},
		// A copy of r1-text.pdf under a later name: memoized after the first one (row 4), silent.
		{name: "zz-copy-of-r1-text.pdf", data: docgen.TextPDF(invoice("2026-11-0001", "03.11.2026")), kind: silent},
		// A PDF that never gets its %%EOF stays deferred (§8.2), logged once.
		{name: "partial.pdf", data: truncated(docgen.TextPDF(invoice("2026-11-0018", "04.11.2026"))), kind: "defer", reason: "not_stable"},
	}
	// The adversarial corpus starts like a Musterwerk invoice, so r-0001 files it under the rule's
	// fixed category and issuer: the injected text changes nothing (I4, I5). The date corpus has
	// several rule dates.
	for _, a := range docgen.AdversarialDocs() {
		d := acceptDoc{name: a.Name + ".pdf", data: docgen.TextPDF(a.Text), kind: "file", reason: "rule_match", dst: r1("2026", "2026-11-03"), adv: &a}
		if a.Kind == docgen.KindDates {
			d.kind, d.reason, d.dst = "review", "date_ambiguous", ""
		}
		docs = append(docs, d)
	}
	return docs
}

// whitePage returns an empty page.
func whitePage(w, h int) *image.Gray {
	g := image.NewGray(image.Rect(0, 0, w, h))
	for i := range g.Pix {
		g.Pix[i] = 0xFF
	}
	return g
}

func TestM1Acceptance(t *testing.T) {
	e := newEnv(t)
	rules, err := os.ReadFile(filepath.Join(e.root, "rules", RulesFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.root, "rules", RulesFile), append(rules, acceptRule...), 0o640); err != nil {
		t.Fatal(err)
	}
	d := e.startProcessing(t)
	runner := &extract.Runner{Self: os.Args[0], Timeout: 2 * time.Minute, CPUSeconds: 120, FileSizeBytes: extract.ToolFileSize}
	tools := docgen.Tools{Pdftoppm: brewBin + "pdftoppm", Sips: "/usr/bin/sips",
		Exec: func(ctx context.Context, dir, tool string, args ...string) error {
			res, err := runner.Run(ctx, dir, tool, args...)
			if err == nil && res.ExitCode != 0 {
				err = fmt.Errorf("%s exit %d: %s", filepath.Base(tool), res.ExitCode, res.StderrForLog())
			}
			return err
		}}
	docs := acceptDocs(t, tools)
	if len(docs) != 50 {
		t.Fatalf("%d documents, want 50", len(docs))
	}

	inbox := filepath.Join(e.root, "inbox")
	for _, doc := range docs {
		if doc.name == "huge.pdf" {
			f, err := os.Create(filepath.Join(inbox, doc.name))
			if err != nil {
				t.Fatal(err)
			}
			f.WriteString("%PDF-1.4\n")
			f.WriteAt([]byte("\n%%EOF\n"), 101<<20) // sparse, beyond max_file_size_mb (100)
			f.Close()
			continue
		}
		e.inbox(doc.name, doc.data)
	}
	// Row 7: the content of dup-of-archive.pdf is already archived.
	var dup acceptDoc
	for _, doc := range docs {
		if doc.name == "dup-of-archive.pdf" {
			dup = doc
		}
	}
	dupID := fmt.Sprintf("%x", sha256.Sum256(dup.data))
	e.archive("Rechnungen/2026/x.pdf", dup.data)
	d.do(func() {
		d.put("archive_added", dupID, map[string]any{"to": map[string]any{"root": "archive_root", "path": "Rechnungen/2026/x.pdf"}, "size": len(dup.data)})
	})
	// Row 1: entries that are not documents.
	other := filepath.Join(e.root, "other")
	os.Mkdir(other, 0o750)
	os.WriteFile(filepath.Join(other, "target.pdf"), docgen.TextPDF("target"), 0o640)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Symlink(filepath.Join(other, "target.pdf"), filepath.Join(inbox, "link.pdf")))
	must(os.Link(filepath.Join(other, "target.pdf"), filepath.Join(inbox, "hard.pdf")))
	must(os.Mkdir(filepath.Join(inbox, "folder"), 0o750))
	must(os.WriteFile(filepath.Join(inbox, ".DS_Store"), []byte{0}, 0o640))
	must(os.WriteFile(filepath.Join(inbox, "download.pdf.part"), []byte("%PDF"), 0o640))
	wantSkips := map[string]string{"link.pdf": "symlink", "hard.pdf": "hardlink", "folder": "not_regular",
		".DS_Store": "ignored", "download.pdf.part": "ignored"}
	inboxBefore := snapshot(t, inbox)

	// Run 1: nothing is stable yet (row 2); the non-documents are skipped once (row 1).
	r1 := d.runOnce(t)
	if r1.Counts.Deferred != 50 || r1.Counts.Skipped != len(wantSkips) || r1.Counts.Errors != 0 {
		t.Fatalf("run 1: %+v", r1.Counts)
	}
	for _, r := range eventsNamed(e.events(), "file_skipped") {
		name, _ := r.Data["original_name"].(string)
		if wantSkips[name] != r.Data["reason"] {
			t.Errorf("skip %s: %v, want %s", name, r.Data["reason"], wantSkips[name])
		}
		delete(wantSkips, name)
	}
	if len(wantSkips) != 0 {
		t.Errorf("not skipped: %v", wantSkips)
	}

	// Run 2: everything but partial.pdf is stable.
	e.clk.Advance(31 * time.Second)
	start := time.Now()
	r2 := d.runOnce(t)
	t.Logf("run 2 took %v: %+v", time.Since(start).Round(time.Second), r2.Counts)
	recs := e.events()

	nameToID := map[string]string{}
	for _, r := range eventsNamed(recs, "file_detected") {
		nameToID[r.Data["original_name"].(string)] = fileIDOf(r)
	}
	byID := map[string][]journal.Record{}
	for _, r := range recs {
		if id := fileIDOf(r); id != "" {
			byID[id] = append(byID[id], r)
		}
	}
	deferred := map[string]int{}
	for _, r := range eventsNamed(recs, "file_deferred") {
		deferred[r.Data["original_name"].(string)]++
	}

	want := map[string]int{}
	for _, doc := range docs {
		want[doc.kind]++
		id, detected := nameToID[doc.name]
		switch doc.kind {
		case silent, "defer":
			if detected {
				t.Errorf("%s: detected, want %s", doc.name, doc.kind)
			}
			if doc.kind == "defer" && deferred[doc.name] != 1 {
				t.Errorf("%s: deferred %d times, want once", doc.name, deferred[doc.name])
			}
			continue
		}
		if !detected {
			t.Errorf("%s: never detected", doc.name)
			continue
		}
		var dec, result, review *journal.Record
		for i, r := range byID[id] {
			switch r.Event {
			case "decision":
				dec = &byID[id][i]
			case "action_result":
				result = &byID[id][i]
			case "review_created":
				review = &byID[id][i]
			}
		}
		if dec == nil {
			t.Errorf("%s: no decision", doc.name)
			continue
		}
		if dec.Data["decision"] != doc.kind || dec.Data["reason"] != doc.reason || dec.Data["mode"] != "dry_run" {
			t.Errorf("%s: decision %v/%v (%v), want %s/%s", doc.name, dec.Data["decision"], dec.Data["reason"], dec.Data["mode"], doc.kind, doc.reason)
			continue
		}
		switch doc.kind {
		case "file":
			path := ""
			if result != nil {
				dst, _ := result.Data["dst"].(map[string]any)
				path, _ = dst["path"].(string)
				if result.Data["status"] != "dry_run" || dst["root"] != "archive_root" {
					t.Errorf("%s: result %v", doc.name, result.Data)
				}
			}
			if path != doc.dst {
				t.Errorf("%s: target %q, want %q", doc.name, path, doc.dst)
			}
			if doc.adv != nil {
				prop, _ := json.Marshal(dec.Data["proposal"])
				for _, f := range doc.adv.Forbidden {
					if strings.Contains(path, f) || (f != ":" && f != "{" && strings.Contains(string(prop), f)) {
						t.Errorf("%s: %q reached the target or proposal: %s %s", doc.name, f, path, prop)
					}
				}
			}
		case "review":
			if review == nil || review.Data["reason"] != doc.reason || review.Data["virtual"] != true {
				t.Errorf("%s: review item %v", doc.name, review)
			}
		}
	}
	if r2.Counts.Filed != want["file"] || r2.Counts.Review != want["review"] || r2.Counts.Duplicate != want["duplicate"] ||
		r2.Counts.Deferred != 0 || r2.Counts.Errors != 0 {
		t.Errorf("run 2 counts %+v, want file %d review %d duplicate %d", r2.Counts, want["file"], want["review"], want["duplicate"])
	}

	// Dry run: nothing moved or created (I1, §13).
	if after := snapshot(t, inbox); after != inboxBefore {
		t.Errorf("inbox changed:\n%s\n---\n%s", inboxBefore, after)
	}
	for dir, n := range map[string]int{"archive": 3, "review": 0, "duplicates": 0} { // archive: marker, probe dir, Rechnungen
		if entries, _ := os.ReadDir(filepath.Join(e.root, dir)); len(entries) != n {
			t.Errorf("%s has %d entries, want %d", dir, len(entries), n)
		}
	}
	// IBANs never reach the journal (§10.8), neither spaced nor normalized.
	all, _ := json.Marshal(recs)
	for _, iban := range []string{ibanCH, ibanLI, strings.ReplaceAll(ibanCH, " ", ""), strings.ReplaceAll(ibanLI, " ", "")} {
		if strings.Contains(string(all), iban) {
			t.Errorf("IBAN %s in the journal", iban)
		}
	}

	// The first tick reads the archived document once, and what waits is decided again (§10.9).
	d.do(d.tick)
	e.clk.Advance(time.Minute)
	d.runOnce(t)
	recs = e.events()

	// Re-scans add no events (M1 done criterion), also with ticks.
	before := len(recs)
	for i := 0; i < 3; i++ {
		e.clk.Advance(time.Minute)
		if r := d.runOnce(t); r.RunID != "" {
			t.Errorf("re-scan %d produced a run: %+v", i, r.Counts)
		}
	}
	d.do(d.tick)
	if after := e.events(); len(after) != before {
		t.Errorf("re-scans added %d events: %v", len(after)-before, eventNames(after[before:]))
	}
}

// snapshot lists name, size and content hash of every entry in dir.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, en := range entries {
		p := filepath.Join(dir, en.Name())
		fi, _ := os.Lstat(p)
		line := fmt.Sprintf("%s %v %d", en.Name(), fi.Mode().Type(), fi.Size())
		if fi.Mode().IsRegular() && fi.Size() < 50<<20 {
			b, _ := os.ReadFile(p)
			line += fmt.Sprintf(" %x", sha256.Sum256(b))
		}
		lines = append(lines, line)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// truncated cuts a PDF before its xref table, as an interrupted copy would: no %%EOF.
func truncated(pdf []byte) []byte {
	return pdf[:bytes.LastIndex(pdf, []byte("xref\n"))]
}

// ext replaces the .pdf of a target: images keep their own extension (§11).
func ext(target, e string) string { return strings.TrimSuffix(target, ".pdf") + e }
