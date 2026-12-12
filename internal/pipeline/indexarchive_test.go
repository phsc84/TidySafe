package pipeline

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Existing archive (M2.5, §10.8, §17.2).

// archive puts a file into archive_root as the user does via SMB, last changed an hour ago.
func (e *env) archive(rel string, data []byte) string {
	e.t.Helper()
	p := filepath.Join(e.root, "archive", filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o640); err != nil {
		e.t.Fatal(err)
	}
	old := e.clk.Now().Add(-time.Hour)
	os.Chtimes(p, old, old)
	return p
}

func (r *running) index(t *testing.T, a control.IndexArchiveArgs) (IndexArchiveResult, error) {
	t.Helper()
	v, err := r.Handle(context.Background(), control.Command{Name: "index_archive", Args: &a, Peer: control.Peer{UID: 501}})
	if err != nil {
		return IndexArchiveResult{}, err
	}
	return v.(IndexArchiveResult), nil
}

func (r *running) mustIndex(t *testing.T, a control.IndexArchiveArgs) IndexArchiveResult {
	t.Helper()
	res, err := r.index(t, a)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// archiveState is every path below archive_root with its identity and mode.
func (e *env) archiveState() map[string]fsx.Info {
	e.t.Helper()
	out := map[string]fsx.Info{}
	filepath.WalkDir(filepath.Join(e.root, "archive"), func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			e.t.Fatal(err)
		}
		info, err := fsx.Lstat(p)
		if err != nil {
			e.t.Fatal(err)
		}
		out[p] = info
		return nil
	})
	return out
}

const oldInvoice = "Musterwerk Energie AG\nRechnung Nr. 7\nRechnungsdatum: 03.11.2025\nTotal CHF 80.00"
const oldPolicy = "Muster & Co. AG\nPolice 12\nDatum: 01.02.2005\nPraemie CHF 99.00"

func TestIndexArchive(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	invoice := docgen.TextPDF(oldInvoice)
	e.archive("Rechnungen/2025/2025-11-03_Musterwerk-Energie-AG_Rechnung.pdf", invoice)
	e.archive("Versicherungen/2005/2005-02-01_Muster-Co-AG_Versicherung.pdf", docgen.TextPDF(oldPolicy)) // older than the date window
	e.archive("Rechnungen/2025/Strom November.pdf", docgen.TextPDF("Musterwerk\nfreier Name"))           // category folder, other name
	e.archive("Privat/2025-11-03_Musterwerk_Rechnung.pdf", docgen.TextPDF("Musterwerk\nPrivat"))         // template name, other folder
	e.archive("Rechnungen/2025/2205-11-03_Musterwerk_Rechnung.pdf", docgen.TextPDF("Musterwerk\nTippfehler"))
	e.archive("Alt/kopie.pdf", invoice) // sorts first: tracked there, the template file is the copy
	e.archive("Notizen/liste.txt", []byte("nur Text"))
	e.archive("Notizen/Thumbs.db", []byte("x"))
	e.archive("Notizen/~$liste.docx", []byte("x"))
	os.Symlink(filepath.Join(e.root, "inbox"), filepath.Join(e.root, "archive", "Verweis"))
	fresh := e.archive("Notizen/neu.txt", []byte("wird noch kopiert"))
	os.Chtimes(fresh, e.clk.Now(), e.clk.Now())
	before := e.archiveState()
	notable := d.queryInt(t, `SELECT COUNT(*) FROM events WHERE notable = 1`)

	r := d.mustIndex(t, control.IndexArchiveArgs{})
	want := IndexArchiveResult{Hashed: 7, Added: 7, DuplicatesFound: 1, Imported: 1, Skipped: 2}
	if r != want {
		t.Fatalf("import: %+v\nwant    %+v", r, want)
	}
	if !reflect.DeepEqual(e.archiveState(), before) {
		t.Error("the import changed the archive (I1, I2)")
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM events WHERE notable = 1`); n != notable {
		t.Errorf("an import the user asked for must not flood /since: %d new notable events", n-notable)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.root, "state", "tmp", "index-archive")); len(entries) != 0 {
		t.Errorf("working copies left: %v", entries)
	}
	var cat, issuer, text, date, method string
	if err := d.ix.DB().QueryRow(`SELECT category, issuer, issuer_text, doc_date, method FROM files WHERE rel_path LIKE 'Versicherungen/%'`).
		Scan(&cat, &issuer, &text, &date, &method); err != nil {
		t.Fatal(err)
	}
	if cat != "versicherung" || issuer != "Muster-Co-AG" || text != "muster & co. ag" || date != "2005-02-01" || method != "imported" {
		t.Errorf("imported: %s %s %q %s %s", cat, issuer, text, date, method)
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE status = 'archived' AND method IS NULL AND issuer IS NULL`); n != 5 {
		t.Errorf("files that are only tracked: %d, want 5", n)
	}

	// Again: nothing to do, no events.
	n := len(e.events())
	if r := d.mustIndex(t, control.IndexArchiveArgs{}); r != (IndexArchiveResult{Skipped: 2}) || len(e.events()) != n {
		t.Errorf("second import: %+v, %d new events", r, len(e.events())-n)
	}

	// The imported reference files the sender's next letter; known content is a duplicate and
	// leaves the archived files in the index as they are.
	if r := d.next(t, e, "brief.pdf", docgen.TextPDF("Muster & Co. AG\nMitteilung\nDatum: 05.11.2026")); r.Counts.Filed != 1 {
		t.Fatalf("next letter: %+v", r.Counts)
	}
	if _, err := os.Stat(filepath.Join(e.root, "archive", "Versicherungen", "2026", "2026-11-05_Muster-Co-AG_Versicherung.pdf")); err != nil {
		t.Errorf("next letter: %v\n%v", err, e.files("archive"))
	}
	for _, data := range [][]byte{invoice, docgen.TextPDF(oldPolicy)} {
		if r := d.next(t, e, "nochmal.pdf", data); r.Counts.Duplicate != 1 {
			t.Errorf("known content: %+v", r.Counts)
		}
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE status = 'archived' AND method = 'imported' AND rel_path LIKE 'Versicherungen/2005/%'`); n != 1 {
		t.Error("a duplicate removed the imported reference")
	}
	if b, _ := json.Marshal(e.events()); !json.Valid(b) || e.count("halted", nil) != 0 {
		t.Error("halted")
	}

	// The index stays a pure function of the journal.
	dump := func() string {
		var s string
		d.ix.DB().QueryRow(`SELECT group_concat(file_id||status||COALESCE(rel_path,'')||COALESCE(method,'')||COALESCE(issuer_text,''), '|') FROM (SELECT * FROM files ORDER BY file_id)`).Scan(&s)
		return s
	}
	live := dump()
	if _, err := d.cmd(t, "reindex"); err != nil {
		t.Fatal(err)
	}
	if dump() != live {
		t.Error("reindex gives another index")
	}
}

func TestIndexArchiveSlices(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t, func(o *Options) { o.IndexSlice = -1 }) // one file per call
	for _, n := range []string{"c", "a/b", "a-b", "a/c"} {
		e.archive(n+".txt", []byte(n))
	}
	// --limit: new files only, in path order.
	if r := d.mustIndex(t, control.IndexArchiveArgs{Limit: 1}); r.Hashed != 1 || r.Next != "a-b.txt" {
		t.Fatalf("limit 1: %+v", r)
	}
	a, hashed := control.IndexArchiveArgs{}, 0
	var nexts []string
	for i := 0; i < 10; i++ {
		r := d.mustIndex(t, a)
		hashed += r.Hashed
		nexts = append(nexts, r.Next)
		if a.After = r.Next; a.After == "" {
			break
		}
	}
	if hashed != 3 || strings.Join(nexts, ",") != "a/b.txt,a/c.txt," {
		t.Errorf("slices: %d hashed, next %q", hashed, nexts)
	}
	// A caller that gave up before its turn starts nothing.
	e.archive("d.txt", []byte("d"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n := len(e.events())
	d.do(func() { d.indexArchive(ctx, control.IndexArchiveArgs{}) })
	if len(e.events()) != n {
		t.Error("an abandoned command worked anyway")
	}
}

func TestIndexArchiveRefused(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	e.archive("a.txt", []byte("a"))
	e.setKillSwitch(true)
	if _, err := d.index(t, control.IndexArchiveArgs{}); code(err) != control.CodeKillSwitch {
		t.Errorf("kill switch: %v", err)
	}
	e.setKillSwitch(false)
	marker := filepath.Join(e.root, "archive", fsx.MarkerName)
	saved, _ := os.ReadFile(marker)
	os.Remove(marker)
	if _, err := d.index(t, control.IndexArchiveArgs{}); code(err) != control.CodeConflict || !strings.Contains(err.Error(), executor.ReasonArchiveUnavailable) {
		t.Errorf("no marker: %v", err)
	}
	os.WriteFile(marker, saved, 0o640)
	if n := e.count("archive_added", nil); n != 0 {
		t.Errorf("refused imports recorded %d files", n)
	}
	d.do(func() { d.halt(HaltCircuitBreaker, "test") })
	if _, err := d.index(t, control.IndexArchiveArgs{}); code(err) != control.CodeHalted {
		t.Errorf("halted: %v", err)
	}
}

// A file that fails to extract stays tracked and is tried again; files the user replaced or
// moved are recorded by the reconciliation the command starts with (§12.7).
func TestIndexArchiveRetryMovedReplaced(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	const name = "Rechnungen/2025/2025-11-03_Musterwerk-Energie-AG_Rechnung.pdf"
	p := e.archive(name, []byte("%PDF-1.4 kaputt"))
	if r := d.mustIndex(t, control.IndexArchiveArgs{}); r.Added != 1 || r.Errors != 1 || r.Imported != 0 {
		t.Fatalf("broken PDF: %+v", r)
	}
	if r := d.mustIndex(t, control.IndexArchiveArgs{}); r != (IndexArchiveResult{Errors: 1}) {
		t.Errorf("tried again: %+v", r)
	}
	e.archive(name, docgen.TextPDF(oldInvoice)) // replaced
	if r := d.mustIndex(t, control.IndexArchiveArgs{}); r != (IndexArchiveResult{Hashed: 1, Added: 1, Imported: 1, Removed: 1}) {
		t.Errorf("replaced: %+v", r)
	}
	a := e.archive("Alt/a.txt", []byte("a"))
	d.mustIndex(t, control.IndexArchiveArgs{})
	n := len(e.events())
	os.Rename(a, filepath.Join(filepath.Dir(p), "a.txt"))
	if r := d.mustIndex(t, control.IndexArchiveArgs{}); r != (IndexArchiveResult{Moved: 1}) || len(e.events()) != n+1 {
		t.Errorf("moved: %+v, %d events", r, len(e.events())-n)
	}
}

func TestIndexArchiveRekey(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	e.archive("Rechnungen/2025/2025-11-03_Musterwerk-Energie-AG_Rechnung.pdf", docgen.TextPDF(oldInvoice+"\nIBAN CH12 9999 9000 0006 5432 1"))
	e.archive("Rechnungen/2025/2025-12-03_Musterwerk-Energie-AG_Rechnung.pdf", docgen.TextPDF(oldInvoice+"\nDezember\nIBAN CH12 9999 9000 0006 5432 1"))
	if r := d.mustIndex(t, control.IndexArchiveArgs{}); r.Imported != 2 {
		t.Fatalf("import: %+v", r)
	}
	n := len(e.events())
	if r := d.mustIndex(t, control.IndexArchiveArgs{Rekey: true}); r.Rekeyed != 0 || len(e.events()) != n {
		t.Errorf("same key: %+v, %d events", r, len(e.events())-n)
	}
	hashes := func() int {
		return d.queryInt(t, `SELECT COUNT(DISTINCT hash) FROM sender_keys WHERE kind = 'iban'`)
	}
	refs := d.queryInt(t, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'refs_version'`)
	var old string
	d.ix.DB().QueryRow(`SELECT MIN(hash) FROM sender_keys`).Scan(&old)
	d.do(func() { d.run.senderKey = []byte(strings.Repeat("n", 32)) }) // sender.key lost and created anew
	// One text comes from the cache, the other document is extracted again.
	cache, _ := filepath.Glob(filepath.Join(e.root, "state", "cache", "text", "*.txt.gz"))
	if len(cache) != 2 {
		t.Fatalf("text cache: %v", cache)
	}
	os.Remove(cache[0])
	if r := d.mustIndex(t, control.IndexArchiveArgs{Rekey: true}); r.Rekeyed != 2 || r.Errors != 0 {
		t.Errorf("rekey: %+v", r)
	}
	if hashes() != 1 || d.queryInt(t, `SELECT COUNT(*) FROM sender_keys WHERE hash = ?`, old) != 0 {
		t.Error("old sender keys left")
	}
	if got := d.queryInt(t, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'refs_version'`); got <= refs {
		t.Errorf("refs_version %d → %d: memoized documents must be decided again", refs, got)
	}
	if b, _ := json.Marshal(e.events()); strings.Contains(string(b), "CH12") {
		t.Error("an IBAN reached the journal (§10.8)")
	}
}
