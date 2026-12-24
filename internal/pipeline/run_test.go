package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

const brewBin = "/opt/homebrew/bin/"

// startProcessing starts a daemon that really extracts: real Poppler/Tesseract (S8 is skipped,
// because /opt/homebrew belongs to the test user) and the test binary as internal-exec.
func (e *env) startProcessing(t *testing.T, opts ...func(*Options)) *running {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("processing needs Poppler, Tesseract and sips on the Mac (SPEC D7)")
	}
	for _, tool := range []string{"pdfinfo", "pdftotext", "pdftoppm", "tesseract"} {
		if _, err := os.Stat(brewBin + tool); err != nil {
			t.Fatalf("%s missing: brew install poppler tesseract tesseract-lang", brewBin+tool)
		}
		e.src = strings.Replace(e.src, e.root+"/tools/"+tool, brewBin+tool, 1)
	}
	e.src = strings.Replace(e.src, e.root+"/tools/sips", "/usr/bin/sips", 1)
	e.writePolicy(e.src)
	all := append([]func(*Options){func(o *Options) { o.SkipChecks = true; o.Self = os.Args[0] }}, opts...)
	return e.start(all...)
}

const invoiceText = "Musterwerk Energie AG\nIndustriestrasse 1, 9490 Musterdorf\nRechnung Nr. 2026-11-4711\n" +
	"Rechnungsdatum: 03.11.2026\nStromlieferung Oktober 2026\nTotal zu bezahlen CHF 123.45\n" +
	"Zahlbar bis 03.12.2026 auf IBAN CH12 9999 9000 0006 5432 1"

func (e *env) inbox(name string, data []byte) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.root, "inbox", name), data, 0o640); err != nil {
		e.t.Fatal(err)
	}
}

func runOnceCommand() control.Command {
	return control.Command{Name: "run_once", Args: &control.RunOnceArgs{}, Peer: control.Peer{UID: 501}}
}

func (r *running) runOnce(t *testing.T) RunResult {
	t.Helper()
	v, err := r.Handle(context.Background(), runOnceCommand())
	if err != nil {
		t.Fatal(err)
	}
	return v.(RunResult)
}

func eventsNamed(recs []journal.Record, event string) []journal.Record {
	var out []journal.Record
	for _, r := range recs {
		if r.Event == event {
			out = append(out, r)
		}
	}
	return out
}

func TestRunDryRun(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	e.inbox("brief.pdf", docgen.TextPDF("Liebe Grüsse\nEin Brief ohne Regel\nDatum: 01.11.2026"))
	e.inbox("fake.jpg", []byte("hello, I am not a JPEG")) // wrong content for the extension
	e.inbox(".DS_Store", []byte{0})

	r1 := d.runOnce(t)
	if r1.Counts.Deferred != 3 || r1.Counts.Skipped != 1 || r1.RunID == "" {
		t.Fatalf("first run (not stable yet): %+v", r1)
	}
	e.clk.Advance(31 * time.Second)
	r2 := d.runOnce(t)
	if r2.Counts.Filed != 1 || r2.Counts.Review != 2 || r2.Counts.Errors != 0 {
		t.Fatalf("second run: %+v\n%v", r2, eventNames(e.events()))
	}
	for _, name := range []string{"scan.pdf", "brief.pdf", "fake.jpg"} {
		if _, err := os.Stat(filepath.Join(e.root, "inbox", name)); err != nil {
			t.Errorf("dry run moved %s", name)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(e.root, "archive")); len(entries) != 2 { // marker + probe dir
		t.Errorf("dry run created something in the archive: %v", entries)
	}

	recs := e.events()
	decisions := map[string]string{}
	for _, r := range eventsNamed(recs, "decision") {
		decisions[r.Data["reason"].(string)] = r.Data["decision"].(string)
		if r.Data["mode"] != "dry_run" {
			t.Errorf("decision mode %v", r.Data["mode"])
		}
	}
	if decisions["rule_match"] != "file" || decisions["no_rule"] != "review" || decisions["unsupported_type"] != "review" {
		t.Errorf("decisions = %v", decisions)
	}
	var fileResult journal.Record
	for _, r := range eventsNamed(recs, "action_result") {
		if r.Data["op"] == executor.OpFile {
			fileResult = r
		}
	}
	dst, _ := json.Marshal(fileResult.Data["dst"])
	if fileResult.Data["status"] != "dry_run" || !strings.Contains(string(dst), "Rechnungen/2026/2026-11-03_Musterwerk_Rechnung.pdf") {
		t.Errorf("dry-run target: %v", fileResult.Data)
	}
	if rv := eventsNamed(recs, "review_created"); len(rv) != 2 || rv[0].Data["virtual"] != true {
		t.Errorf("review items: %v", rv)
	}
	ext := eventsNamed(recs, "extraction_done")
	if len(ext) != 2 {
		t.Fatalf("extraction_done: %d", len(ext))
	}
	withKey := 0
	for _, x := range ext { // brief.pdf has no IBAN, scan.pdf one foreign IBAN
		keys, _ := json.Marshal(x.Data["sender_keys"])
		if strings.Contains(string(keys), `"kind":"iban"`) {
			withKey++
		}
	}
	if withKey != 1 {
		t.Errorf("documents with an IBAN sender key: %d, want 1", withKey)
	}
	if b, _ := json.Marshal(recs); strings.Contains(string(b), "CH12") || strings.Contains(string(b), "CH1299999") {
		t.Error("an IBAN reached the journal (§10.8: keyed hash only)")
	}
	cache, _ := os.ReadDir(filepath.Join(e.root, "state", "cache", "text"))
	if len(cache) != 2 {
		t.Errorf("text cache: %d files", len(cache))
	}
	if cls := eventsNamed(recs, "classification"); len(cls) != 1 || cls[0].Data["rule_id"] != "r-0001" {
		t.Errorf("classification: %v", cls)
	}
	if n := len(eventsNamed(recs, "run_started")); n != 2 {
		t.Errorf("run_started = %d, want 2", n)
	}

	// Re-scans add no events (M1 done criterion): memoized and already-logged entries are silent.
	before := len(e.events())
	for i := 0; i < 3; i++ {
		e.clk.Advance(time.Minute)
		if r := d.runOnce(t); r.RunID != "" {
			t.Errorf("re-scan %d produced a run: %+v", i, r)
		}
	}
	if after := len(e.events()); after != before {
		t.Errorf("re-scans added %d events: %v", after-before, eventNames(e.events()[before:]))
	}
	// Ticks scan as well, with the same result.
	d.do(d.tick)
	if after := len(e.events()); after != before {
		t.Errorf("tick added events")
	}
}

func TestRunDuplicateOfArchive(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	pdf := docgen.TextPDF(invoiceText)
	sum, _ := executor.FileSHA256(writeTemp(t, pdf))
	e.archive("Rechnungen/2026/x.pdf", pdf)
	d.do(func() {
		d.put("archive_added", sum, map[string]any{"to": map[string]any{"root": "archive_root", "path": "Rechnungen/2026/x.pdf"}, "size": len(pdf)})
	})
	e.inbox("again.pdf", pdf)
	d.runOnce(t)
	e.clk.Advance(31 * time.Second)
	if r := d.runOnce(t); r.Counts.Duplicate != 1 {
		t.Fatalf("duplicate run: %+v", r)
	}
	dec := eventsNamed(e.events(), "decision")
	if len(dec) != 1 || dec[0].Data["reason"] != "duplicate_of_archive" {
		t.Errorf("decision: %v", dec)
	}
	if n := len(eventsNamed(e.events(), "extraction_done")); n != 0 {
		t.Errorf("a known file was extracted again (%d)", n)
	}
}

// A document is a duplicate only if the other one is really there. The user may have deleted or moved it,
// or changed the file, and the reconciliation has not seen that yet (C158).
func TestDuplicateOnlyIfTheOtherIsThere(t *testing.T) {
	const at = "Rechnungen/2026/x.pdf"
	pdf := docgen.TextPDF(invoiceText)
	changed := append([]byte(nil), pdf...)
	changed[len(changed)-1] ^= 1 // the same size, and the file keeps its inode
	for _, c := range []struct {
		name          string
		noSync        bool
		change        func(e *env)
		waits         bool
		duplicate     bool
		archivedAfter int
	}{
		{"there", false, func(*env) {}, false, true, 1},
		{"deleted", false, func(e *env) { e.userDelete(at) }, true, false, 0},
		{"moved", false, func(e *env) { e.userMove(at, "Rechnungen/2026/y.pdf") }, true, true, 1},
		{"changed", false, func(e *env) { e.archive(at, changed) }, true, false, 1},
		{"deleted, no reconciliation", true, func(e *env) { e.userDelete(at) }, false, false, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.setPolicy("mode: dry_run", "mode: supervised")
			d := e.startProcessing(t)
			e.archive(at, pdf)
			d.sync(t, e)
			if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE status = 'archived'`); n != 1 {
				t.Fatalf("%d documents in the archive", n)
			}
			d.do(func() {
				d.cfg.Policy.ArchiveSync.Enabled = !c.noSync
				d.run.sync.next = e.clk.Now().Add(time.Hour)
			})
			c.change(e)
			e.inbox("again.pdf", pdf)
			d.settle(t, e)
			waiting := e.count("file_deferred", dataIs("reason", "archive_changed")) == 1
			if waiting != c.waits {
				t.Errorf("waits for the reconciliation: %v", waiting)
			}
			for range 3 {
				d.do(d.syncTick)
				d.runOnce(t)
			}
			if n := len(e.files("duplicates")); (n == 1) != c.duplicate {
				t.Errorf("%d files in duplicates", n)
			}
			if n := len(e.files("review")); (n == 1) == c.duplicate {
				t.Errorf("%d files in review", n)
			}
			if n := len(e.files("archive")); n != c.archivedAfter {
				t.Errorf("%d files in the archive", n)
			}
			if len(e.files("inbox")) != 0 {
				t.Error("still in the inbox")
			}
			if h := d.haltReason(); h != "" {
				t.Errorf("halted: %s", h)
			}
		})
	}
}

// The same document is missing a second time, long after the first: it waits for the reconciliation again (C177).
func TestMissingASecondTime(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	pdf := docgen.TextPDF(invoiceText)
	e.archive("Rechnungen/2026/x.pdf", pdf)
	d.sync(t, e)
	d.do(func() { d.run.sync.next = e.clk.Now().Add(time.Hour) })
	e.userDelete("Rechnungen/2026/x.pdf")
	e.inbox("first.pdf", pdf)
	d.settle(t, e)
	d.sync(t, e)
	d.runOnce(t)
	it := d.lastItem(t)
	if _, err := d.resolve(t, it.id, ActionApprove, nil, 1); err != nil {
		t.Fatal(err)
	}
	d.sync(t, e)
	filed := d.queryStr(t, `SELECT rel_path FROM files WHERE file_id = ?`, it.fileID)
	d.do(func() { d.run.sync.next = e.clk.Now().Add(time.Hour) })
	e.userMove(filed, "Rechnungen/2026/moved.pdf")
	e.inbox("second.pdf", pdf)
	d.settle(t, e)
	d.sync(t, e)
	d.runOnce(t)
	if n := e.count("file_deferred", dataIs("reason", "archive_changed")); n != 2 {
		t.Errorf("waited %d times", n)
	}
	if len(e.files("duplicates")) != 1 || len(e.files("review")) != 0 {
		t.Errorf("duplicates %v, review %v", e.files("duplicates"), e.files("review"))
	}
}

// The copy in duplicates/ was deleted by hand: the same document again is not one of two.
func TestDuplicateOfDeletedDuplicate(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	pdf := docgen.TextPDF(invoiceText)
	sum, _ := executor.FileSHA256(writeTemp(t, pdf))
	d.do(func() {
		d.put("file_detected", sum, map[string]any{"original_name": "a.pdf", "type": "pdf"})
		d.put("action_result", sum, map[string]any{"op": "to_duplicates", "status": "ok", "dst": map[string]any{"root": "duplicates", "path": "a.pdf"}})
	})
	e.inbox("again.pdf", pdf)
	d.settle(t, e)
	if len(e.files("duplicates")) != 0 || len(e.files("review")) != 1 {
		t.Errorf("duplicates %v, review %v", e.files("duplicates"), e.files("review"))
	}
}

func writeTemp(t *testing.T, data []byte) string {
	p := filepath.Join(t.TempDir(), "x")
	os.WriteFile(p, data, 0o600)
	return p
}

func TestRecoveryAtStart(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	e.inbox("scan.pdf", []byte("%PDF-1.4 pending"))
	d.do(func() {
		d.put("action_intent", strings.Repeat("ab", 32), map[string]any{"op": "file",
			"src": map[string]any{"root": "inbox", "path": "scan.pdf"}, "dst": map[string]any{"root": "archive_root", "path": "R/x.pdf"},
			"mode": "live", "expect": map[string]any{"dev": 1, "ino": 2, "size": 3}}) // the identity no longer matches
	})
	d.stop()
	e.startProcessing(t)
	res := eventsNamed(e.events(), "action_result")
	if len(res) != 1 || res[0].Data["status"] != executor.StatusRecoveredMissing {
		t.Fatalf("recovery result: %v", res)
	}
	if b, err := os.ReadFile(filepath.Join(e.root, "state", HaltFile)); err != nil || !strings.Contains(string(b), HaltRecoveryMissing) {
		t.Errorf("recovered_missing must halt: %s %v", b, err)
	}
}

func TestCircuitBreaker(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	e.inbox("a.pdf", docgen.TextPDF("x"))
	d.runOnce(t) // not stable yet
	tmp := filepath.Join(e.root, "state", "tmp")
	os.Chmod(tmp, 0o500) // every file now fails with an unexpected error
	t.Cleanup(func() { os.Chmod(tmp, 0o700) })
	e.clk.Advance(31 * time.Second)
	waits := []time.Duration{0, 2 * time.Second, 6 * time.Second, 31 * time.Second, 31 * time.Second}
	for i, w := range waits {
		e.clk.Advance(w)
		if r := d.runOnce(t); r.Counts.Errors != 1 && i < 4 {
			t.Fatalf("attempt %d: %+v", i+1, r)
		}
	}
	st, _ := d.cmd(t, "status")
	if h, _ := st["halted"].(map[string]any); h["reason"] != HaltCircuitBreaker {
		t.Errorf("after 5 consecutive errors: %v", st["halted"])
	}
	// After the backoff (attempt 4) one step to review: in dry run a virtual item; attempt 5
	// blocks the file (§12.6).
	if rv := eventsNamed(e.events(), "review_created"); len(rv) != 1 || rv[0].Data["reason"] != "action_failed" || rv[0].Data["virtual"] != true {
		t.Errorf("step to review: %v", rv)
	}
	if n := e.count("action_result", func(r journal.Record) bool { return fmt.Sprint(r.Data["error"]) == "map[code:blocked]" }); n != 1 {
		t.Errorf("blocked results: %d", n)
	}
}
