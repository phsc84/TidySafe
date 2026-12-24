package pipeline

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// The daemon stops instead of guessing (I7, C148): moves without a result, an index that cannot be read,
// panics.

func (r *running) haltReason() (reason string) {
	r.do(func() {
		if r.halted != nil {
			reason = r.halted.Reason
		}
	})
	return reason
}

// liveInvoice starts in live mode with one invoice that is ready to be filed at the next scan.
func liveInvoice(t *testing.T, opts ...func(*Options)) (*env, *running) {
	t.Helper()
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t, opts...)
	e.inbox("a.pdf", docgen.TextPDF(invoiceText))
	d.runOnce(t)
	e.clk.Advance(31 * time.Second)
	return e, d
}

// After the rename the folder cannot be synced: nobody knows yet whether the move lasts.
func TestErrorAfterRename(t *testing.T) {
	for name, failing := range map[string]int{"source folder": 1, "target folder": 2} {
		t.Run(name, func(t *testing.T) {
			volume := error(nil)
			e := newEnv(t)
			e.setPolicy("mode: dry_run", "mode: live")
			d := e.startProcessing(t, func(o *Options) { o.CheckVolume = func() error { return volume } })
			e.inbox("a.pdf", docgen.TextPDF(invoiceText))
			e.inbox("b.pdf", docgen.TextPDF(invoiceText+" zweite")) // ready, too, but must not move any more
			d.runOnce(t)
			e.clk.Advance(31 * time.Second)
			d.do(func() {
				n, sync := 0, d.run.exec.SyncDir
				d.run.exec.SyncDir = func(dir string) error {
					if n++; n == failing {
						return errors.New("I/O error")
					}
					return sync(dir)
				}
			})
			d.do(func() { d.runScan("timer", false) })
			if got := d.haltReason(); got != HaltMoveUnfinished {
				t.Fatalf("halted: %q", got)
			}
			if n := len(eventsNamed(e.events(), "action_intent")); n != 1 {
				t.Errorf("%d intents: something moved after the error", n)
			}
			// Without the disk nothing can be said about the move: it stays open.
			d.do(func() { volume = errors.New("not mounted") })
			if _, err := d.cmd(t, "resume"); err == nil || d.haltReason() != HaltRecoveryFailed {
				t.Errorf("resumed without the disk: %v, %q", err, d.haltReason())
			}
			if n := len(eventsNamed(e.events(), "action_result")); n != 0 {
				t.Errorf("%d results without the disk", n)
			}
			d.do(func() { volume = nil })
			if _, err := d.cmd(t, "resume"); err != nil || d.haltReason() != "" {
				t.Fatalf("resume: %v, %q", err, d.haltReason())
			}
			res := eventsNamed(e.events(), "action_result")
			if len(res) != 1 || res[0].Data["status"] != executor.StatusRecoveredOK {
				t.Fatalf("results: %v", res)
			}
			if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE status = 'archived'`); n != 1 {
				t.Errorf("%d archived in the index", n)
			}
		})
	}
}

// Recovery that cannot read what it needs halts instead of finding nothing to do.
func TestRecoveryCannotRead(t *testing.T) {
	for name, damage := range map[string]string{
		"no table":   `ALTER TABLE events RENAME TO lost`,
		"bad intent": `INSERT INTO events(seq, ts, event, actor, data) VALUES (9000, '', 'action_intent', 'daemon', 'no json')`,
		"bad fields": `INSERT INTO events(seq, ts, event, actor, data) VALUES (9000, '', 'action_intent', 'daemon', '{"src":3}')`,
	} {
		t.Run(name, func(t *testing.T) {
			_, d := liveInvoice(t)
			d.do(func() {
				if _, err := d.ix.DB().Exec(damage); err != nil {
					t.Error(err)
				}
				d.recover()
			})
			if got := d.haltReason(); got != HaltIndexFailure && got != HaltRecoveryFailed {
				t.Errorf("halted: %q", got)
			}
		})
	}
}

// A result without the number of its intent hides no unfinished move.
func TestRecoveryIgnoresResultWithoutIntent(t *testing.T) {
	_, d := liveInvoice(t)
	var n int
	d.do(func() {
		d.ix.DB().Exec(`INSERT INTO events(seq, ts, event, actor, data) VALUES (9000, '', 'action_result', 'daemon', '{}'), (9001, '', 'action_intent', 'daemon', '{"op":"file"}')`)
		list, err := d.unfinishedMoves()
		if n = len(list); err != nil {
			t.Error(err)
		}
	})
	if n != 1 {
		t.Errorf("%d unfinished moves", n)
	}
}

// An index that cannot be read ends no attention item and decides no document.
func TestIndexCannotBeRead(t *testing.T) {
	e, d := liveInvoice(t)
	d.do(func() {
		d.setAttention("file_blocked", true, "warning", "")
		d.ix.DB().Exec(`ALTER TABLE files RENAME TO lost`)
		d.attentionTick()
	})
	if got := d.haltReason(); got != HaltIndexFailure {
		t.Errorf("halted: %q", got)
	}
	if n := e.count("attention_changed", dataIs("active", false)); n != 0 {
		t.Errorf("%d items ended", n)
	}

	e, d = liveInvoice(t)
	d.do(func() {
		d.ix.DB().Exec(`ALTER TABLE files RENAME TO lost`)
		d.runScan("timer", false)
	})
	if got := d.haltReason(); got != HaltIndexFailure || len(eventsNamed(e.events(), "action_intent")) != 0 {
		t.Errorf("halted: %q, %v", got, eventNames(e.events()))
	}
}

// A panic while a document is read is an error of this document: the others go on, and the journal is
// complete afterwards.
func TestPanicInDocument(t *testing.T) {
	for _, how := range []string{"timer", "run_once"} {
		t.Run(how, func(t *testing.T) {
			e, d := liveInvoice(t)
			x := d.run.extractor
			d.do(func() { d.run.extractor = nil })
			if how == "timer" {
				d.do(d.tick)
			} else {
				d.runOnce(t)
			}
			if got := d.haltReason(); got != "" {
				t.Fatalf("halted: %q", got)
			}
			if f := d.run.failures["a.pdf"]; f == nil || f.attempts != 1 {
				t.Errorf("failure %+v", f)
			}
			d.do(func() { d.run.extractor = x })
			e.clk.Advance(2 * time.Second)
			if r := d.runOnce(t); r.Counts.Filed != 1 {
				t.Errorf("afterwards: %+v", r)
			}
		})
	}
}

// A panic in the middle of a move halts, and resuming finds the document.
func TestPanicInMove(t *testing.T) {
	e, d := liveInvoice(t)
	sync := d.run.exec.SyncDir
	d.do(func() { d.run.exec.SyncDir = func(string) error { panic("in the middle") } })
	d.do(func() { d.guarded("scan", d.tick) })
	d.do(func() { d.run.exec.SyncDir = sync }) // the recovery syncs, too
	if got := d.haltReason(); got != HaltMoveUnfinished {
		t.Fatalf("halted: %q", got)
	}
	if _, err := d.cmd(t, "resume"); err != nil {
		t.Fatal(err)
	}
	if got := e.files("archive"); len(got) != 1 || len(e.files("inbox")) != 0 {
		t.Errorf("archive %v, inbox %v", got, e.files("inbox"))
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE status = 'archived'`); n != 1 {
		t.Errorf("%d archived in the index", n)
	}
}

// A panic that belongs to no document halts instead of ending the process again and again.
func TestPanicOutsideDocument(t *testing.T) {
	e, d := liveInvoice(t)
	d.do(func() { d.guarded("scan", func() { panic("test") }) })
	if got := d.haltReason(); got != HaltInternalError {
		t.Errorf("halted: %q", got)
	}
	if _, err := os.Stat(filepath.Join(e.root, "state", HaltFile)); err != nil {
		t.Error(err)
	}
	if _, err := d.cmd(t, "resume"); err != nil {
		t.Error(err)
	}
}

// noReviewCreated is a journal that fails when a review item is to be written, as if TidySafe had been
// stopped right after the move.
type noReviewCreated struct{ journalWriter }

func (j noReviewCreated) Append(ev journal.Event) (journal.Record, error) {
	if _, ok := ev.Data.(event.ReviewCreated); ok {
		return journal.Record{}, errors.New("stopped")
	}
	return j.journalWriter.Append(ev)
}

// A document that came to review without its item gets it at the next scan (§14.1, C151).
func TestMissingReviewItem(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	again := func() {
		t.Helper()
		if got := d.haltReason(); got != HaltJournalFailure {
			t.Fatalf("halted: %q", got)
		}
		d.stop()
		d = e.startProcessing(t)
		if n := len(d.items(t)); n != 0 {
			t.Fatalf("%d items before the scan", n)
		}
		if _, err := d.cmd(t, "resume"); err != nil {
			t.Fatal(err)
		}
		d.runOnce(t)
		d.runOnce(t) // only once
	}

	// stopped after to_review
	e.inbox("brief.pdf", docgen.TextPDF("Liebe Grüsse\nDatum: 01.11.2026"))
	d.runOnce(t)
	e.clk.Advance(31 * time.Second)
	d.do(func() { d.j = noReviewCreated{d.j}; d.runScan("timer", false) })
	again()
	if it := d.items(t); len(it) != 1 || it[0].reason != "no_rule" {
		t.Fatalf("items: %+v", it)
	}
	if n := e.count("review_created", dataIs("virtual", false)); n != 1 {
		t.Errorf("%d items journaled", n)
	}
	if _, err := d.resolve(t, d.items(t)[0].id, ActionFile, &ResolveValues{Category: "rechnung", Issuer: "Muster", Date: "2026-11-01"}, 1); err != nil {
		t.Fatal(err)
	}

	// stopped after undo
	fileID := fileIDOf(eventsNamed(e.events(), "file_detected")[0])
	d.do(func() { d.j = noReviewCreated{d.j}; d.Undo(fileID, "cli", "uid:501") })
	d.do(func() { d.ix.DB().Exec(`DELETE FROM review_items`) }) // the resolved one, so that items counts from 0
	again()
	it := d.items(t)
	if len(it) != 1 || it[0].reason != ReasonUndone {
		t.Fatalf("items after undo: %+v", it)
	}
	if got := d.queryStr(t, `SELECT data->>'$.proposal.issuer' FROM events WHERE event = 'review_created' ORDER BY seq DESC LIMIT 1`); got != "Muster" {
		t.Errorf("proposal of %q", got)
	}
}

// Without the review folder nobody can say that a document was removed from it (C151).
func TestReviewFolderAway(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	e.inbox("brief.pdf", docgen.TextPDF("Liebe Grüsse\nDatum: 01.11.2026"))
	d.settle(t, e)
	review, away := filepath.Join(e.root, "review"), filepath.Join(e.root, "away")
	os.Rename(review, away)
	d.runOnce(t)
	os.Rename(away, review)
	d.runOnce(t)
	if n := e.count("review_resolved", nil); n != 0 || len(d.items(t)) != 1 {
		t.Errorf("%d closed, items %+v", n, d.items(t))
	}
}

// A halt that is in the journal stays one without halt.json (I9, C151).
func TestHaltWithoutFile(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	d.do(func() { d.halt(HaltCircuitBreaker, "5 errors") })
	d.stop()
	file := filepath.Join(e.root, "state", HaltFile)
	os.Remove(file)
	d = e.start()
	if got := d.haltReason(); got != HaltCircuitBreaker {
		t.Fatalf("halted: %q", got)
	}
	if _, err := os.Stat(file); err != nil {
		t.Error(err)
	}
	if _, err := d.cmd(t, "resume"); err != nil {
		t.Fatal(err)
	}
	d.stop()
	if d = e.start(); d.haltReason() != "" {
		t.Errorf("halted after resume: %q", d.haltReason())
	}
}
