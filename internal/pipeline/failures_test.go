package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Per-file errors, blocked, retry and vanished review items (M2.2, §12.6, §8.4, §14.1).

func (r *running) retryCmd(fileID string) error {
	_, err := r.Handle(context.Background(), control.Command{Name: "retry", Args: &control.RetryArgs{FileID: fileID}, Peer: control.Peer{UID: 501}})
	return err
}

// failUntil makes every file fail (unwritable working directory) and walks it through the
// backoff steps; it returns after the attempt that follows the third backoff.
func failUntil(t *testing.T, e *env, d *running) {
	t.Helper()
	tmp := filepath.Join(e.root, "state", "tmp")
	os.Chmod(tmp, 0o500)
	t.Cleanup(func() { os.Chmod(tmp, 0o700) })
	e.clk.Advance(31 * time.Second)
	for _, w := range []time.Duration{0, 2 * time.Second, 6 * time.Second, 31 * time.Second} {
		e.clk.Advance(w)
		d.runOnce(t)
	}
}

func TestStepToReviewLive(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	e.setPolicy("consecutive_errors: 5", "consecutive_errors: 20")
	d := e.startProcessing(t)
	e.inbox("a.pdf", docgen.TextPDF(invoiceText))
	d.runOnce(t)
	failUntil(t, e, d)
	if got := e.files("inbox"); len(got) != 0 {
		t.Fatalf("after the backoff the file goes to review: inbox %v", got)
	}
	if got := e.files("review"); len(got) != 1 || !strings.HasSuffix(got[0], "_a.pdf") {
		t.Errorf("review: %v", got)
	}
	rv := eventsNamed(e.events(), "review_created")
	if len(rv) != 1 || rv[0].Data["reason"] != "action_failed" || rv[0].Data["virtual"] != false {
		t.Errorf("review item: %v", rv)
	}
	if st, _ := d.cmd(t, "status"); st["halted"] != nil {
		t.Errorf("halted: %v", st["halted"])
	}
}

func TestBlockedAndRetry(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	e.setPolicy("consecutive_errors: 5", "consecutive_errors: 20")
	d := e.startProcessing(t)
	e.inbox("a.pdf", docgen.TextPDF(invoiceText))
	d.runOnce(t)
	review := filepath.Join(e.root, "review")
	os.Chmod(review, 0o500) // the step to review fails as well
	t.Cleanup(func() { os.Chmod(review, 0o750) })
	failUntil(t, e, d)

	blocked := func(r journal.Record) bool {
		m, _ := r.Data["error"].(map[string]any)
		return m["code"] == "blocked"
	}
	if n := e.count("action_result", blocked); n != 1 {
		t.Fatalf("blocked results: %d (%v)", n, eventNames(e.events()))
	}
	fileID := fileIDOf(eventsNamed(e.events(), "file_detected")[0])
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE file_id = ? AND status = 'blocked'`, fileID); n != 1 {
		t.Fatal("not blocked in the index")
	}
	// Blocked files are silent, also after a restart.
	n := len(e.events())
	for i := 0; i < 3; i++ {
		e.clk.Advance(time.Minute)
		d.runOnce(t)
	}
	d.stop()
	d = e.startProcessing(t)
	e.clk.Advance(time.Minute)
	d.runOnce(t)
	e.clk.Advance(time.Minute)
	d.runOnce(t)
	for _, r := range e.events()[n:] {
		if fileIDOf(r) == fileID || (r.Event == "file_deferred" && r.Data["original_name"] == "a.pdf") {
			t.Errorf("a blocked file produced %s", r.Event)
		}
	}

	// retry: refused for unknown and unblocked files; unblocks this one.
	if err := d.retryCmd(strings.Repeat("0", 64)); code(err) != control.CodeNotFound {
		t.Errorf("unknown file: %v", err)
	}
	os.Chmod(review, 0o750)
	os.Chmod(filepath.Join(e.root, "state", "tmp"), 0o700)
	if err := d.retryCmd(fileID); err != nil {
		t.Fatal(err)
	}
	if err := d.retryCmd(fileID); code(err) != control.CodeConflict {
		t.Errorf("second retry: %v", err)
	}
	e.clk.Advance(time.Minute)
	if r := d.settle(t, e); r.Counts.Filed != 1 { // stable again first (the tracker started anew)
		t.Errorf("after retry: %+v", r.Counts)
	}
	if got := e.files("archive"); len(got) != 1 {
		t.Errorf("archive: %v", got)
	}
}

// A scanner that always writes the same name: a blocked document does not hold up the next one, before and
// after a restart, and is no longer reported once it is gone (C180).
func TestNextFileOfABlockedName(t *testing.T) {
	for _, restart := range []bool{false, true} {
		e := newEnv(t)
		e.setPolicy("mode: dry_run", "mode: live")
		e.setPolicy("consecutive_errors: 5", "consecutive_errors: 20")
		d := e.startProcessing(t)
		e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
		d.runOnce(t)
		review := filepath.Join(e.root, "review")
		os.Chmod(review, 0o500)
		failUntil(t, e, d)
		os.Chmod(review, 0o750)
		os.Chmod(filepath.Join(e.root, "state", "tmp"), 0o700)
		if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE status = 'blocked'`); n != 1 {
			t.Fatalf("%d blocked", n)
		}
		if restart {
			d.stop()
			d = e.startProcessing(t)
		}
		e.clk.Advance(time.Minute)
		if d.settle(t, e); len(e.files("inbox")) != 1 {
			t.Fatal("the blocked document was moved")
		}
		os.Remove(filepath.Join(e.root, "inbox", "scan.pdf"))
		e.inbox("scan.pdf", docgen.TextPDF(strings.Replace(invoiceText, "03.11.2026", "04.11.2026", 1)))
		if r := d.settle(t, e); r.Counts.Filed != 1 {
			t.Errorf("restart %v: the next document: %+v, inbox %v", restart, r.Counts, e.files("inbox"))
		}
		if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE status = 'blocked'`); n != 0 {
			t.Errorf("restart %v: %d still blocked", restart, n)
		}
	}
}

// The disk goes away while review/ is compared with its items: that says nothing about the documents (C168).
func TestReviewDiskGoesAway(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	e.inbox("brief.pdf", docgen.TextPDF("Liebe Grüsse\nDatum: 01.11.2026"))
	if r := d.settle(t, e); r.Counts.Review != 1 {
		t.Fatalf("%+v", r.Counts)
	}
	review := filepath.Join(e.root, "review")
	n := len(e.events())
	d.do(func() {
		volume, calls := d.run.exec.CheckVolume, 0
		d.run.exec.CheckVolume = func() error {
			if calls++; calls > 1 {
				return errors.New("not mounted")
			}
			return nil
		}
		for _, name := range e.files("review") {
			os.Rename(filepath.Join(review, name), filepath.Join(e.root, name))
			defer os.Rename(filepath.Join(e.root, name), filepath.Join(review, name))
		}
		d.checkReview()
		d.run.exec.CheckVolume = volume
	})
	d.do(d.checkReview)
	if len(e.events()) != n || d.queryInt(t, `SELECT COUNT(*) FROM review_items WHERE status = 'open'`) != 1 {
		t.Errorf("events: %v", e.events()[n:])
	}
}

func TestVanishedReviewItem(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	e.inbox("brief.pdf", docgen.TextPDF("Liebe Grüsse\nDatum: 01.11.2026"))
	if r := d.settle(t, e); r.Counts.Review != 1 {
		t.Fatalf("%+v", r.Counts)
	}
	got := e.files("review")
	if len(got) != 1 {
		t.Fatalf("review: %v", got)
	}
	os.Remove(filepath.Join(e.root, "review", got[0])) // removed by hand
	e.clk.Advance(time.Minute)
	d.runOnce(t)
	res := eventsNamed(e.events(), "review_resolved")
	if len(res) != 1 || res[0].Data["action"] != "vanished" || res[0].Actor != journal.ActorDaemon {
		t.Fatalf("vanished: %v", res)
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM review_items WHERE status = 'vanished' AND version = 2`); n != 1 {
		t.Error("item not vanished")
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE status = 'gone' AND root IS NULL`); n != 1 {
		t.Error("file not gone")
	}
	n := len(e.events())
	e.clk.Advance(time.Minute)
	if r := d.runOnce(t); r.RunID != "" || len(e.events()) != n {
		t.Errorf("re-scan after vanished added events")
	}
}
