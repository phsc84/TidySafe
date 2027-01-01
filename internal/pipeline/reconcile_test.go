package pipeline

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Archive reconciliation (M2.6, §12.7).

// TestPlanSync is the matching table of §12.7 without a filesystem (it also runs on the PC).
func TestPlanSync(t *testing.T) {
	entry := func(id, path string, ino uint64, size int64) knownFile {
		return knownFile{fileID: id, path: path, ino: ino, size: size, method: "user"}
	}
	file := func(rel string, ino uint64, size int64) archiveFile {
		return archiveFile{rel: rel, info: fsx.Info{Identity: fsx.Identity{Ino: ino, Size: size}}}
	}
	a, b := entry("A", "x/a", 1, 10), entry("B", "x/b", 2, 20)
	for _, c := range []struct {
		name     string
		entries  []knownFile
		copies   []knownFile
		files    []archiveFile
		unstable []string
		hashes   map[string]string
		want     string
	}{
		{"unchanged", []knownFile{a, b}, nil, []archiveFile{file("x/a", 1, 10), file("x/b", 2, 20)}, nil, nil, ""},
		{"renamed", []knownFile{a, b}, nil, []archiveFile{file("x/b", 2, 20), file("y/a", 1, 10)}, nil, nil, "rename A>y/a"},
		{"size decides what is read", []knownFile{a}, nil, []archiveFile{file("y/a", 7, 10), file("y/c", 8, 11)}, nil, nil, "read y/a"},
		{"copy and delete", []knownFile{a}, nil, []archiveFile{file("y/a", 7, 10)}, nil, map[string]string{"y/a": "A"}, "copy_delete A>y/a"},
		{"deleted", []knownFile{a, b}, nil, []archiveFile{file("x/b", 2, 20)}, nil, nil, "gone A, missing 1"},
		{"same size, other content", []knownFile{a}, nil, []archiveFile{file("y/c", 7, 10)}, nil, map[string]string{"y/c": "C"}, "gone A, add y/c, missing 1"},
		{"changed in place: read first", []knownFile{a}, nil, []archiveFile{file("x/a", 1, 11)}, nil, nil, "read x/a"},
		{"replaced", []knownFile{a}, nil, []archiveFile{file("x/a", 7, 11)}, nil, map[string]string{"x/a": "C"}, "gone A, add x/a"},
		{"restored from a backup", []knownFile{a}, nil, []archiveFile{file("x/a", 7, 10)}, nil, map[string]string{"x/a": "A"}, ""},
		{"new", []knownFile{a}, nil, []archiveFile{file("x/a", 1, 10), file("y/c", 7, 10)}, nil, nil, "add y/c"},
		{"moved over another file", []knownFile{a, b}, nil, []archiveFile{file("x/b", 1, 10)}, nil, nil, "rename A>x/b, gone B"},
		{"swapped", []knownFile{a, b}, nil, []archiveFile{file("x/a", 2, 20), file("x/b", 1, 10)}, nil, nil, "rename B>x/a, rename A>x/b"},
		{"moved, new file at the old path", []knownFile{a}, nil, []archiveFile{file("x/a", 7, 10), file("y/a", 1, 10)}, nil, nil, "rename A>y/a, add x/a"},
		{"two copies, original deleted", []knownFile{a}, nil, []archiveFile{file("y/1", 7, 10), file("y/2", 8, 10)}, nil,
			map[string]string{"y/1": "A", "y/2": "A"}, "copy_delete A>y/1, add y/2"},
		{"recorded copy", []knownFile{a}, []knownFile{entry("A", "y/a", 7, 10)}, []archiveFile{file("x/a", 1, 10), file("y/a", 7, 10)}, nil, nil, ""},
		{"recorded copy deleted", []knownFile{a}, []knownFile{entry("A", "y/a", 7, 10)}, []archiveFile{file("x/a", 1, 10)}, nil, nil, ""},
		{"recorded copy takes over", []knownFile{a}, []knownFile{entry("A", "y/a", 7, 10)}, []archiveFile{file("y/a", 7, 10)}, nil, nil, "copy_delete A>y/a"},
		{"another file in place of a copy", []knownFile{a}, []knownFile{entry("A", "y/a", 7, 10)}, []archiveFile{file("x/a", 1, 10), file("y/a", 9, 10)}, nil, nil, "add y/a"},
		{"still being written", []knownFile{a}, nil, nil, []string{"x/a"}, nil, ""},
		{"location taken by another file", []knownFile{entry("A", "", 1, 10), b}, nil, []archiveFile{file("x/b", 2, 20)}, nil, nil, "gone A, missing 1"},
		{"identity not recorded", []knownFile{entry("A", "x/a", 0, 0)}, nil, []archiveFile{file("y/c", 7, 99)}, nil, nil, "read y/c"},
	} {
		ix := archiveIndex{entries: c.entries, copies: map[string]knownFile{}}
		for _, k := range c.copies {
			ix.copies[k.path] = k
		}
		w := archiveWalk{files: c.files, unstable: map[string]bool{}}
		for _, u := range c.unstable {
			w.unstable[u] = true
		}
		p := planSync(ix, w, c.hashes)
		var got []string
		for _, f := range p.needHash {
			got = append(got, "read "+f.rel)
		}
		for _, m := range p.moves {
			got = append(got, m.how+" "+m.entry.fileID+">"+m.to.rel)
		}
		for _, e := range p.removed {
			got = append(got, "gone "+e.fileID)
		}
		for _, f := range p.added {
			got = append(got, "add "+f.rel)
		}
		if p.missing > 0 {
			got = append(got, fmt.Sprintf("missing %d", p.missing))
		}
		if s := strings.Join(got, ", "); s != c.want {
			t.Errorf("%s: %q, want %q", c.name, s, c.want)
		}
	}
}

// sync makes a reconciliation due and runs one pass, as the tick does. It fails if the pass
// changed anything in the archive (I1, I2).
func (r *running) sync(t *testing.T, e *env) {
	t.Helper()
	before := e.archiveState()
	r.do(func() { r.run.sync.next = time.Time{}; r.syncTick() })
	if !reflect.DeepEqual(e.archiveState(), before) {
		t.Error("the reconciliation changed the archive (I1)")
	}
}

// userMove renames a file of the archive as the user does via SMB.
func (e *env) userMove(from, to string) {
	e.t.Helper()
	root := filepath.Join(e.root, "archive")
	os.MkdirAll(filepath.Join(root, filepath.Dir(to)), 0o750)
	if err := os.Rename(filepath.Join(root, from), filepath.Join(root, to)); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) userDelete(rel string) {
	e.t.Helper()
	if err := os.Remove(filepath.Join(e.root, "archive", rel)); err != nil {
		e.t.Fatal(err)
	}
}

// fill archives files that only keep the share of missing files below max_missing_ratio.
func (e *env) fill(n int) {
	for i := range n {
		e.archive(fmt.Sprintf("Ablage/%02d.txt", i), []byte(fmt.Sprintf("Ablage Nummer %04d", i)))
	}
}

func last(recs []journal.Record, event string) map[string]any {
	named := eventsNamed(recs, event)
	if len(named) == 0 {
		return nil
	}
	return named[len(named)-1].Data
}

func row(t *testing.T, r *running, rel string) string {
	t.Helper()
	var s string
	if err := r.ix.DB().QueryRow(`SELECT COALESCE(category, '')||'|'||COALESCE(method, '')||'|'||COALESCE(dir_pattern, '')||'|'||COALESCE(name_pattern, '')
		FROM files WHERE status = 'archived' AND rel_path = ?`, rel).Scan(&s); err != nil {
		return "not indexed"
	}
	return s
}

const musterLetter = "Musterwerk Energie AG\nMitteilung %d\nDatum: %s"

// The user moves and renames documents: TidySafe follows and files the sender's next document
// the same way (§12.7, §10.8).
func TestSyncMovesAndLearning(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	e.fill(5)
	const r25 = "Rechnungen/2025/2025-11-03_Musterwerk-Energie-AG_Rechnung.pdf"
	const r24 = "Rechnungen/2024/2024-11-03_Musterwerk-Energie-AG_Rechnung.pdf"
	e.archive(r25, docgen.TextPDF(fmt.Sprintf(musterLetter, 1, "03.11.2025")))
	e.archive(r24, docgen.TextPDF(fmt.Sprintf(musterLetter, 2, "03.11.2024")))
	d.mustIndex(t, control.IndexArchiveArgs{})
	if got := row(t, d, r25); got != "rechnung|imported||" {
		t.Fatalf("import: %s", got)
	}
	n := len(e.events())
	d.sync(t, e)
	if len(e.events()) != n {
		t.Fatalf("unchanged archive: new events %v", eventNames(e.events()[n:]))
	}

	// An older document: only its own record changes.
	e.userMove(r24, "Alt/2024/brief.pdf")
	d.sync(t, e)
	if got := row(t, d, "Alt/2024/brief.pdf"); got != "rechnung|user|Alt/{year}|brief" {
		t.Errorf("older document: %s", got)
	}
	// The ambiguity group is one category; the newest document still decides.
	if r := d.next(t, e, "a.pdf", docgen.TextPDF(fmt.Sprintf(musterLetter, 3, "01.10.2026"))); r.Counts.Filed != 1 {
		t.Fatalf("next: %+v", r.Counts)
	}
	const filed = "Rechnungen/2026/2026-10-01_Musterwerk-Energie-AG_Rechnung.pdf"
	if row(t, d, filed) == "not indexed" {
		t.Fatalf("archive: %v", e.files("archive"))
	}

	// The newest document (filed by TidySafe, identity from the intent): folder and name.
	const own = "Wohnen/Strom/2026/2026-10-01_Musterwerk-Energie-AG_Strom.pdf"
	e.userMove(filed, own)
	refs := d.queryInt(t, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'refs_version'`)
	d.sync(t, e)
	m := last(e.events(), "archive_moved")
	if m == nil || m["how"] != howRename || m["from"].(map[string]any)["path"] != filed || m["to"].(map[string]any)["path"] != own {
		t.Fatalf("moved: %v", m)
	}
	if got := row(t, d, own); got != "rechnung|user|Wohnen/Strom/{year}|{date}_{issuer}_Strom" {
		t.Errorf("learned: %s", got)
	}
	if got := d.queryInt(t, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'refs_version'`); got <= refs {
		t.Error("refs_version not bumped")
	}
	if r := d.next(t, e, "b.pdf", docgen.TextPDF(fmt.Sprintf(musterLetter, 4, "05.11.2026"))); r.Counts.Filed != 1 {
		t.Fatalf("next: %+v", r.Counts)
	}
	const nov = "Wohnen/Strom/2026/2026-11-05_Musterwerk-Energie-AG_Strom.pdf"
	if got := row(t, d, nov); !strings.HasPrefix(got, "rechnung|archive|") {
		t.Errorf("next document: %s\n%v", got, e.files("archive"))
	}

	// A file the user adds to the learned folder follows the sender's scheme and keeps it.
	const dec = "Wohnen/Strom/2026/2026-12-01_Musterwerk-Energie-AG_Strom.pdf"
	e.archive(dec, docgen.TextPDF(fmt.Sprintf(musterLetter, 5, "01.12.2026")))
	d.sync(t, e)
	if got := row(t, d, dec); got != "rechnung|imported|Wohnen/Strom/{year}|{date}_{issuer}_Strom" {
		t.Errorf("added to the learned folder: %s", got)
	}

	// Into another category's folder: the category changes, the kept name is no scheme.
	const tax = "Steuern/2026/2026-12-01_Musterwerk-Energie-AG_Strom.pdf"
	e.userMove(dec, tax)
	d.sync(t, e)
	if got := row(t, d, tax); got != "steuern|user||{date}_{issuer}_Strom" {
		t.Errorf("other category: %s", got)
	}
	// Moving and renaming back reverts it.
	const back = "Rechnungen/2026/2026-12-01_Musterwerk-Energie-AG_Rechnung.pdf"
	e.userMove(tax, back)
	d.sync(t, e)
	if got := row(t, d, back); got != "rechnung|user||" {
		t.Errorf("moved back: %s", got)
	}
	l := last(e.events(), "archive_moved")["learned"].(map[string]any)
	if l["category_before"] != "steuern" || l["category_after"] != "rechnung" {
		t.Errorf("learned: %v", l)
	}

	// Moved and deleted files are found with the index rebuilt from the journal, too.
	if _, err := d.cmd(t, "reindex"); err != nil {
		t.Fatal(err)
	}
	n = len(e.events())
	d.sync(t, e)
	if got := row(t, d, back); got != "rechnung|user||" || len(e.events()) != n {
		t.Errorf("after reindex: %s, %d new events", got, len(e.events())-n)
	}
}

func TestSyncLearnOff(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("learn: true", "learn: false")
	d := e.startProcessing(t)
	const r25 = "Rechnungen/2025/2025-11-03_Musterwerk-Energie-AG_Rechnung.pdf"
	e.archive(r25, docgen.TextPDF(oldInvoice))
	d.mustIndex(t, control.IndexArchiveArgs{})
	e.userMove(r25, "Steuern/2025/x.pdf")
	d.sync(t, e)
	if got := row(t, d, "Steuern/2025/x.pdf"); got != "rechnung|imported||" || last(e.events(), "archive_moved")["learned"] != nil {
		t.Errorf("learn: false: %s", got)
	}
}

func TestSyncAddDeleteReplace(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	e.fill(12)
	const r25 = "Rechnungen/2025/2025-11-03_Musterwerk-Energie-AG_Rechnung.pdf"
	invoice := docgen.TextPDF(oldInvoice)
	e.archive(r25, invoice)
	e.archive("Notizen/Thumbs.db", []byte("x"))
	d.sync(t, e) // the first pass imports what is there
	if got := row(t, d, r25); got != "rechnung|imported||" {
		t.Errorf("added: %s", got)
	}
	if a := last(e.events(), "archive_added"); a["trigger"] != TriggerSync || fmt.Sprint(a["ino"]) == "0" {
		t.Errorf("archive_added: %v", a)
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM events WHERE event = 'archive_added' AND notable = 1`); n != 13 {
		t.Errorf("%d notable additions, want 13", n)
	}
	if s := last(e.events(), "archive_sync_done"); fmt.Sprint(s["added"]) != "13" || fmt.Sprint(s["scanned"]) != "13" {
		t.Errorf("archive_sync_done: %v", s)
	}

	// Copy and delete: matched by content.
	e.archive("Alt/rechnung.pdf", invoice)
	e.userDelete(r25)
	d.sync(t, e)
	if m := last(e.events(), "archive_moved"); m == nil || m["how"] != howCopyDelete {
		t.Errorf("copy and delete: %v", m)
	}
	// A copy that stays is recorded once; deleting the original makes it the document.
	e.archive("Alt/kopie.pdf", invoice)
	d.sync(t, e)
	if a := last(e.events(), "archive_added"); a["copy_of"] == nil {
		t.Errorf("copy: %v", a)
	}
	e.userDelete("Alt/rechnung.pdf")
	d.sync(t, e)
	if got := row(t, d, "Alt/kopie.pdf"); !strings.HasPrefix(got, "rechnung|user|") {
		t.Errorf("the copy takes over: %s", got)
	}

	// Replaced by another file.
	e.archive("Ablage/00.txt", []byte("neuer Inhalt"))
	removed, added := e.count("archive_removed", nil), e.count("archive_added", nil)
	d.sync(t, e)
	if e.count("archive_removed", nil) != removed+1 || e.count("archive_added", nil) != added+1 {
		t.Error("replaced: want one archive_removed and one archive_added")
	}
	// The same content with another inode (restored from a backup) is nothing new.
	n := len(e.events())
	p := filepath.Join(e.root, "archive", "Ablage", "01.txt")
	b, _ := os.ReadFile(p)
	os.Remove(p)
	e.archive("Ablage/neu/01.txt", b)
	e.userMove("Ablage/neu/01.txt", "Ablage/01.txt")
	d.sync(t, e)
	if len(e.events()) != n {
		t.Errorf("restored file: %v", eventNames(e.events()[n:]))
	}

	// Deleted: gone, no reference any more.
	e.userDelete("Alt/kopie.pdf")
	d.sync(t, e)
	if r := last(e.events(), "archive_removed"); r["was_reference"] != true {
		t.Errorf("deleted reference: %v", r)
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE status = 'gone' AND rel_path IS NULL AND issuer = 'Musterwerk-Energie-AG'`); n != 1 {
		t.Error("the deleted document is not gone")
	}
	// Moving a file that was only tracked to where folder and name say what it is imports it.
	e.archive("Ablage/scan.pdf", docgen.TextPDF(oldPolicy))
	d.sync(t, e)
	const pol = "Versicherungen/2005/2005-02-01_Muster-Co-AG_Versicherung.pdf"
	if got := row(t, d, "Ablage/scan.pdf"); got != "|||" {
		t.Errorf("unknown file: %s, want only tracked", got)
	}
	e.userMove("Ablage/scan.pdf", pol)
	d.sync(t, e)
	if got := row(t, d, pol); got != "versicherung|imported||" {
		t.Errorf("sorted by the user: %s", got)
	}
	if e.count("halted", nil) != 0 {
		t.Error("halted")
	}
}

// Nothing is recorded while the archive looks wrong or is changing (§12.7 Safety).
func TestSyncSafety(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	e.fill(10)
	d.sync(t, e)
	n := len(e.events())
	quiet := func(what string) {
		t.Helper()
		d.sync(t, e)
		if got := e.events()[n:]; len(got) != 0 {
			t.Errorf("%s: recorded %v", what, eventNames(got))
		}
	}

	marker := filepath.Join(e.root, "archive", fsx.MarkerName)
	saved, _ := os.ReadFile(marker)
	os.Remove(marker)
	e.userDelete("Ablage/00.txt")
	quiet("no marker")
	os.WriteFile(marker, saved, 0o640)

	// A file being copied may be the missing one.
	fresh := e.archive("Neu/00.txt", []byte("Ablage Nummer 0000"))
	os.Chtimes(fresh, e.clk.Now(), e.clk.Now())
	quiet("copy in progress")
	if !d.run.sync.pending {
		t.Error("a pass with a file in progress must continue at the next scan interval")
	}
	e.clk.Advance(31 * time.Second)
	d.sync(t, e)
	if m := last(e.events(), "archive_moved"); m == nil || m["how"] != howCopyDelete || e.count("archive_removed", nil) != 0 {
		t.Errorf("after the copy: %v", eventNames(e.events()[n:]))
	}

	// An unreadable folder is not a deleted one.
	n = len(e.events())
	locked := filepath.Join(e.root, "archive", "Neu")
	os.Chmod(locked, 0)
	d.do(func() { d.run.sync.next = time.Time{}; d.syncTick() })
	os.Chmod(locked, 0o750)
	if len(e.events()) != n {
		t.Errorf("unreadable folder: %v", eventNames(e.events()[n:]))
	}

	// More than 20 % missing: nothing but the attention item, raised once, cleared when it ends.
	away := filepath.Join(e.root, "weg")
	if err := os.Rename(filepath.Join(e.root, "archive", "Ablage"), away); err != nil {
		t.Fatal(err)
	}
	d.sync(t, e)
	d.sync(t, e)
	if got := strings.Join(eventNames(e.events()[n:]), ","); got != "attention_changed" {
		t.Errorf("mass deletion: %s", got)
	}
	st, _ := d.cmd(t, "status")
	if !strings.Contains(attentionKinds(st), "archive_unavailable") {
		t.Error("archive_unavailable not raised")
	}
	if _, err := d.index(t, control.IndexArchiveArgs{}); code(err) != control.CodeConflict {
		t.Errorf("index-archive: %v", err)
	}
	os.Rename(away, filepath.Join(e.root, "archive", "Ablage"))
	d.sync(t, e)
	st, _ = d.cmd(t, "status")
	if strings.Contains(attentionKinds(st), "archive_unavailable") || e.count("archive_removed", nil) != 0 {
		t.Error("attention not cleared, or files recorded as deleted")
	}

	// Halted or under the kill switch nothing is recorded.
	n = len(e.events())
	e.setKillSwitch(true)
	e.archive("Neu/x.txt", []byte("x"))
	quiet("kill switch")
	e.setKillSwitch(false)
}

// In a small archive up to four deleted files are ordinary deletions; five are too many at once.
func TestSyncSmallArchive(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	e.fill(9)
	d.sync(t, e)
	for i := range 4 {
		e.userDelete(fmt.Sprintf("Ablage/%02d.txt", i))
	}
	d.sync(t, e)
	if n := e.count("archive_removed", nil); n != 4 {
		t.Errorf("4 of 9 deleted: %d recorded", n)
	}
	for i := 4; i < 9; i++ {
		e.userDelete(fmt.Sprintf("Ablage/%02d.txt", i))
	}
	d.sync(t, e)
	if n := e.count("archive_removed", nil); n != 4 || e.count("attention_changed", dataIs("detail", detailManyMissing)) != 1 {
		t.Errorf("5 of 5 missing: %d recorded as deleted, want the attention item only", n-4)
	}
}

// When the pass runs: at the first tick, then every interval, and again at the next tick while
// new files are left.
// A command does not wait for the whole pass (C153): it stops after one file and goes on later.
func TestSyncGivesWay(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t, func(o *Options) { o.IndexSlice = time.Hour })
	e.fill(3)
	d.do(func() {
		d.queue <- job{fn: func() (any, error) { return nil, nil }, reply: make(chan jobResult, 1)}
		d.syncTick()
		if n := e.count("archive_added", nil); n != 1 {
			t.Errorf("%d files added while the user waits, want 1", n)
		}
		if !d.run.sync.pending {
			t.Error("the rest is forgotten")
		}
	})
	d.do(d.tick)
	if n := e.count("archive_added", nil); n != 3 {
		t.Errorf("%d files added in the end, want 3", n)
	}
}

// Reading one long document is broken off for a command, and the document is read later (C153).
func TestSyncBreaksOffReading(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	e.fill(3)
	d.do(d.tick)
	e.archive("Ablage/lang.pdf", letterOn("03.11.2026"))
	read := func() int { return len(eventsNamed(e.events(), "extraction_done")) }
	before := read()
	var tool string
	d.do(func() {
		tool, d.run.extractor.Opts.Tools.Pdfinfo = d.run.extractor.Opts.Tools.Pdfinfo, "/usr/bin/yes" // never ends
		d.run.sync.next = time.Time{}
		time.AfterFunc(500*time.Millisecond, func() {
			d.queue <- job{fn: func() (any, error) { return nil, nil }, reply: make(chan jobResult, 1)}
		})
		start := time.Now()
		d.syncTick()
		if took := time.Since(start); took < 400*time.Millisecond || took > 10*time.Second {
			t.Errorf("the pass took %s", took)
		}
		if !d.run.sync.pending {
			t.Error("the document is forgotten")
		}
	})
	if n := read(); n != before {
		t.Errorf("%d documents read, want %d", n, before)
	}
	d.do(func() { d.run.extractor.Opts.Tools.Pdfinfo = tool; d.syncTick() })
	if n := read(); n != before+1 {
		t.Errorf("%d documents read in the end, want %d", n, before+1)
	}
}

func TestSyncSchedule(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t, func(o *Options) { o.IndexSlice = -1 }) // one file per pass
	e.fill(3)
	tick := func() int {
		d.do(d.tick)
		return e.count("archive_added", nil)
	}
	for want := 1; want <= 3; want++ {
		if got := tick(); got != want {
			t.Fatalf("pass %d: %d files added", want, got)
		}
	}
	tick()
	e.archive("neu.txt", []byte("neu"))
	if got := tick(); got != 3 {
		t.Error("a pass ran before the interval was over")
	}
	e.clk.Advance(16 * time.Minute)
	if got := tick(); got != 4 {
		t.Error("no pass after the interval")
	}
}

// The user corrects the date in the name of a document (§12.7, C204): TidySafe takes it over, and the
// sender's next document is named with its own date. So it is with a fixed date learned before C204.
func TestSyncCorrectedDate(t *testing.T) {
	const inbox = "Rechnungen/2026/2026-10-01_Musterwerk-Energie-AG_Rechnung.pdf"
	for _, c := range []struct{ name, renamed, date, scheme, next string }{
		{"as the category names it", "2026-10-02_Musterwerk-Energie-AG_Rechnung", "2026-10-02", "", "2026-11-05_Musterwerk-Energie-AG_Rechnung"},
		{"own words", "2026-10-02_Musterwerk-Energie-AG_Strom", "2026-10-02", "{date}_{issuer}_Strom", "2026-11-05_Musterwerk-Energie-AG_Strom"},
		{"without the day", "2026-10_Strom", "2026-10-01", "{year}-{month}_Strom", "2026-11_Strom"},
		{"in the future", "2062-10-01_Strom", "2026-10-01", "{date}_Strom", "2026-11-05_Strom"},
		{"a second date", "2026-10-01_Strom_bis_2027-09-30", "2026-10-01", "", "2026-11-05_Musterwerk-Energie-AG_Rechnung"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.setPolicy("mode: dry_run", "mode: live")
			d := e.startProcessing(t)
			e.fill(5)
			e.archive(inbox, docgen.TextPDF(fmt.Sprintf(musterLetter, 1, "01.10.2026")))
			d.mustIndex(t, control.IndexArchiveArgs{})
			renamed := "Rechnungen/2026/" + c.renamed + ".pdf"
			e.userMove(inbox, renamed)
			d.sync(t, e)
			date := func() (s string) {
				d.ix.DB().QueryRow(`SELECT doc_date FROM files WHERE rel_path = ?`, renamed).Scan(&s)
				return s
			}
			if got := row(t, d, renamed); got != "rechnung|user||"+c.scheme || date() != c.date {
				t.Errorf("learned: %s, date %s", got, date())
			}
			if _, err := d.cmd(t, "reindex"); err != nil || date() != c.date {
				t.Errorf("after reindex: date %s, %v", date(), err)
			}
			if r := d.next(t, e, "b.pdf", docgen.TextPDF(fmt.Sprintf(musterLetter, 2, "05.11.2026"))); r.Counts.Filed != 1 {
				t.Fatalf("next: %+v", r.Counts)
			}
			if row(t, d, "Rechnungen/2026/"+c.next+".pdf") == "not indexed" {
				t.Errorf("the next document is not called %s: %v", c.next, e.files("archive"))
			}
		})
	}

	t.Run("learned before", func(t *testing.T) {
		e := newEnv(t)
		e.setPolicy("mode: dry_run", "mode: live")
		d := e.startProcessing(t)
		e.archive(inbox, docgen.TextPDF(fmt.Sprintf(musterLetter, 1, "01.10.2026")))
		d.mustIndex(t, control.IndexArchiveArgs{})
		if _, err := d.ix.DB().Exec(`UPDATE files SET method = 'user', name_pattern = '2026-10-02_{issuer}_Strom' WHERE rel_path = ?`, inbox); err != nil {
			t.Fatal(err)
		}
		if r := d.next(t, e, "b.pdf", docgen.TextPDF(fmt.Sprintf(musterLetter, 2, "05.11.2026"))); r.Counts.Filed != 1 {
			t.Fatalf("next: %+v", r.Counts)
		}
		if row(t, d, "Rechnungen/2026/2026-11-05_Musterwerk-Energie-AG_Strom.pdf") == "not indexed" {
			t.Errorf("filed: %v", e.files("archive"))
		}
	})
}

// A document filed into a folder that is spelled otherwise on the disk has not been moved by the user (§12.7,
// C250): it keeps its method, and the log says nothing of a move.
func TestSyncFolderSpelling(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	must(t, os.MkdirAll(filepath.Join(e.root, "archive", "rechnungen", "2026"), 0o750))
	d := e.startProcessing(t)
	ids := twoOfGardener(t, e, d)
	before := d.fileRow(t, ids[1])["method"]
	d.sync(t, e)
	if n := e.count("archive_moved", nil); n != 0 {
		t.Errorf("%d documents count as moved by the user", n)
	}
	if got := d.fileRow(t, ids[1]); got["method"] != before || before != "archive" {
		t.Errorf("filed by %q, now %q", before, got["method"])
	}
	e.userMove("rechnungen", "rechnungen-alt") // a real move still counts
	d.sync(t, e)
	if n := e.count("archive_moved", nil); n != 2 {
		t.Errorf("%d moves recorded, want 2", n)
	}
}
