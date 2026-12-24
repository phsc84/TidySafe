package pipeline

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Real moves in supervised and live (M2.1, §12.1, §13).

func (e *env) setPolicy(old, new string) {
	e.t.Helper()
	if !strings.Contains(e.src, old) {
		e.t.Fatalf("policy lacks %q", old)
	}
	e.src = strings.Replace(e.src, old, new, 1)
}

// files lists the regular files below a root (relative paths), the archive marker and probe
// directory excluded.
func (e *env) files(root string) []string {
	e.t.Helper()
	var out []string
	base := filepath.Join(e.root, root)
	filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == fsx.MarkerName {
			return nil
		}
		rel, _ := filepath.Rel(base, p)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out
}

func (e *env) total() int {
	return len(e.files("inbox")) + len(e.files("review")) + len(e.files("duplicates")) + len(e.files("archive"))
}

func (r *running) queryInt(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := r.ix.DB().QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// settle runs once (nothing is stable yet), waits past stable_after and runs again.
func (r *running) settle(t *testing.T, e *env) RunResult {
	t.Helper()
	r.runOnce(t)
	e.clk.Advance(31 * time.Second)
	return r.runOnce(t)
}

func TestRunLive(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	dup := docgen.TextPDF(invoiceText + "\nKopie")
	sum, _ := executor.FileSHA256(writeTemp(t, dup))
	e.archive("Alt/x.pdf", dup)
	d.do(func() {
		d.put("archive_added", sum, map[string]any{"to": map[string]any{"root": "archive_root", "path": "Alt/x.pdf"}, "size": len(dup)})
	})
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	e.inbox("brief.pdf", docgen.TextPDF("Liebe Grüsse\nEin Brief ohne Regel\nDatum: 01.11.2026"))
	e.inbox("fake.jpg", []byte("hello, I am not a JPEG"))
	e.inbox("again.pdf", dup)
	before := e.total()

	r := d.settle(t, e)
	if r.Counts.Filed != 1 || r.Counts.Review != 2 || r.Counts.Duplicate != 1 || r.Counts.Errors != 0 {
		t.Fatalf("live run: %+v", r.Counts)
	}
	if got := e.files("inbox"); len(got) != 0 {
		t.Errorf("inbox not empty: %v", got)
	}
	if got := e.files("archive"); len(got) != 2 || got[0] != "Alt/x.pdf" || got[1] != "Rechnungen/2026/2026-11-03_Musterwerk_Rechnung.pdf" {
		t.Errorf("archive: %v", got)
	}
	if got := e.files("review"); len(got) != 2 || !strings.HasSuffix(got[0], "_brief.pdf") || !strings.HasSuffix(got[1], "_fake.jpg") {
		t.Errorf("review: %v", got)
	}
	if got := e.files("duplicates"); len(got) != 1 || !strings.HasSuffix(got[0], "_again.pdf") {
		t.Errorf("duplicates: %v", got)
	}
	if e.total() != before {
		t.Errorf("file count changed: %d → %d (I2)", before, e.total())
	}
	recs := e.events()
	if n := len(eventsNamed(recs, "mkdir")); n != 2 {
		t.Errorf("mkdir events: %d, want 2 (Rechnungen, Rechnungen/2026)", n)
	}
	ok := 0
	for _, r := range eventsNamed(recs, "action_result") {
		if r.Data["status"] == executor.StatusOK {
			ok++
		}
	}
	if ok != 4 {
		t.Errorf("action_result ok: %d, want 4", ok)
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM review_items WHERE virtual = 0 AND status = 'open' AND rel_path IS NOT NULL`); n != 2 {
		t.Errorf("open review items with a file: %d", n)
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE status = 'archived' AND root = 'archive_root' AND rel_path = ?`,
		"Rechnungen/2026/2026-11-03_Musterwerk_Rechnung.pdf"); n != 1 {
		t.Errorf("archived file not in the index")
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE file_id = ? AND status = 'archived' AND rel_path = 'Alt/x.pdf'`, sum); n != 1 {
		t.Errorf("a duplicate must not take the archived file out of the index")
	}

	// Re-scans add nothing; a new file is filed next to the first with its own name.
	n := len(e.events())
	e.clk.Advance(time.Minute)
	if r := d.runOnce(t); r.RunID != "" {
		t.Errorf("re-scan produced a run: %+v", r.Counts)
	}
	if len(e.events()) != n {
		t.Errorf("re-scan added events")
	}
}

func TestRunSupervised(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	if r := d.settle(t, e); r.Counts.Review != 1 || r.Counts.Filed != 0 {
		t.Fatalf("supervised: %+v", r.Counts)
	}
	if got := e.files("archive"); len(got) != 0 {
		t.Errorf("supervised filed into the archive: %v", got)
	}
	rv := eventsNamed(e.events(), "review_created")
	if len(rv) != 1 || rv[0].Data["reason"] != "supervised" || rv[0].Data["virtual"] != false {
		t.Fatalf("review item: %v", rv)
	}
	prop, _ := rv[0].Data["proposal"].(map[string]any)
	if prop["category"] != "rechnung" || prop["issuer"] != "Musterwerk" || prop["date"] != "2026-11-03" || prop["rule_id"] != "r-0001" {
		t.Errorf("supervised items carry the full proposal: %v", prop)
	}
}

func TestRunRateLimited(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	e.setPolicy("max_moves_per_hour: 60", "max_moves_per_hour: 1")
	d := e.startProcessing(t)
	e.inbox("a.pdf", docgen.TextPDF(invoiceText))
	e.inbox("b.pdf", docgen.TextPDF(strings.Replace(invoiceText, "03.11.2026", "04.11.2026", 1)))
	if r := d.settle(t, e); r.Counts.Filed != 1 || r.Counts.Deferred != 1 {
		t.Fatalf("first hour: %+v", r.Counts)
	}
	waits := func() int {
		return e.count("file_deferred", dataIs("reason", executor.ReasonRateLimited))
	}
	decisions := len(eventsNamed(e.events(), "decision"))
	if waits() != 1 || decisions != 1 {
		t.Fatalf("rate limited: %d file_deferred, %d decisions", waits(), decisions)
	}
	n := len(e.events())
	e.clk.Advance(10 * time.Minute)
	d.runOnce(t)
	if len(e.events()) != n {
		t.Errorf("a waiting file added events: %v", eventNames(e.events()[n:]))
	}
	e.clk.Advance(51 * time.Minute)
	if r := d.runOnce(t); r.Counts.Filed != 1 {
		t.Errorf("after the hour: %+v", r.Counts)
	}
	if got := e.files("archive"); len(got) != 2 {
		t.Errorf("archive: %v", got)
	}
}

func TestRunArchiveTargets(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	dir := filepath.Join(e.root, "archive", "Rechnungen", "2026")
	os.MkdirAll(dir, 0o750)
	same := docgen.TextPDF(invoiceText)
	os.WriteFile(filepath.Join(dir, "2026-11-03_Musterwerk_Rechnung.pdf"), same, 0o640) // put there via SMB, not indexed yet
	other := strings.Replace(invoiceText, "4711", "4712", 1)
	e.inbox("same.pdf", same)
	e.inbox("other.pdf", docgen.TextPDF(other))
	if r := d.settle(t, e); r.Counts.Filed != 1 || r.Counts.Duplicate != 1 || r.Counts.Errors != 0 {
		t.Fatalf("run: %+v", r.Counts)
	}
	if got := e.files("archive"); len(got) != 2 || got[1] != "Rechnungen/2026/2026-11-03_Musterwerk_Rechnung_2.pdf" {
		t.Errorf("archive: %v (a different file gets _2)", got)
	}
	if got := e.files("duplicates"); len(got) != 1 || !strings.HasSuffix(got[0], "_same.pdf") {
		t.Errorf("identical content at the target → duplicates: %v", got)
	}

	// A plain file where a folder must be: the archive move fails, the file goes to review with
	// the proposal (action_failed).
	os.WriteFile(filepath.Join(e.root, "archive", "Versicherungen"), []byte("not a folder"), 0o640)
	e.inbox("police.pdf", docgen.TextPDF("Versicherung Muster AG\nPolice\nDatum: 01.07.2026"))
	if r := d.settle(t, e); r.Counts.Review != 1 || r.Counts.Errors != 0 {
		t.Fatalf("blocked folder: %+v", r.Counts)
	}
	rv := eventsNamed(e.events(), "review_created")
	if len(rv) != 1 || rv[0].Data["reason"] != executor.ReasonActionFailed {
		t.Fatalf("review: %v", rv)
	}
	if prop, _ := rv[0].Data["proposal"].(map[string]any); prop["category"] != "versicherung" {
		t.Errorf("the proposal is kept for the review form: %v", prop)
	}
}

func TestRunArchiveUnavailable(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	marker := filepath.Join(e.root, "archive", fsx.MarkerName)
	saved, _ := os.ReadFile(marker)
	os.Remove(marker)
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	r := d.settle(t, e)
	if r.Counts.Deferred != 1 || r.Counts.Filed != 0 {
		t.Fatalf("no marker: %+v", r.Counts)
	}
	if n := e.count("file_deferred", dataIs("reason", executor.ReasonArchiveUnavailable)); n != 1 {
		t.Errorf("file_deferred archive_unavailable: %d", n)
	}
	if n := len(eventsNamed(e.events(), "file_detected")); n != 0 {
		t.Errorf("a file that cannot move was processed (%d)", n)
	}
	os.WriteFile(marker, saved, 0o640)
	e.clk.Advance(time.Minute)
	if r := d.runOnce(t); r.Counts.Filed != 1 {
		t.Errorf("marker back: %+v", r.Counts)
	}
}

func fileIDOf(r journal.Record) string {
	if r.FileID == nil {
		return ""
	}
	return *r.FileID
}

// A decomposed file name (as some macOS programs write it) is filed like any other.
func TestDecomposedInboxName(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	e.inbox("Müller.pdf", docgen.TextPDF(invoiceText))
	if r := d.settle(t, e); r.Counts.Filed != 1 || r.Counts.Errors != 0 {
		t.Errorf("%+v", r)
	}
}

func (r *running) queryStr(t *testing.T, q string, args ...any) string {
	t.Helper()
	var s string
	if err := r.ix.DB().QueryRow(q, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return s
}
