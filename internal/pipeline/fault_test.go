package pipeline

import (
	"context"
	"fmt"
	"hash/crc32"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
	"github.com/phsc84/tidysafe/internal/testutil/faultdb"
)

// The index fails once at a step of something the daemon does. It halts, no document gets lost, and after
// the user has resumed it, everything ends as if nothing had happened (I1, I7, §12.5, §12.6).

// faultCase is what the daemon does while the index fails.
type faultCase struct {
	removes bool // the document is removed for good, as the user wanted
	reads   bool // an answer that cannot be read is an error for the one who asked, and needs no halt
	// prepare starts the daemon and returns how it is started again, and what is done. What is done is done
	// again after the failure, as the user would.
	prepare func(t *testing.T, e *env) (start func() *running, do func(d *running))
}

// inReview is a case about an invoice that waits for the user; first brings it into the state the case
// begins with.
func inReview(first func(t *testing.T, e *env, d *running, it itemRow), do func(d *running, it itemRow)) faultCase {
	return faultCase{prepare: func(t *testing.T, e *env) (func() *running, func(*running)) {
		e.setPolicy("mode: dry_run", "mode: supervised")
		start := func() *running { return e.startProcessing(t) }
		d := start()
		e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
		d.settle(t, e)
		it := d.items(t)[0]
		if first != nil {
			first(t, e, d, it)
			it.version = d.seqOf(t, it.fileID)
		}
		return start, func(d *running) { do(d, it) }
	}}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func approved(t *testing.T, _ *env, d *running, it itemRow) {
	_, err := d.resolve(t, it.id, ActionApprove, nil, 1)
	must(t, err)
}

func deleted(t *testing.T, _ *env, d *running, it itemRow) {
	must(t, d.trash(executor.OpDelete, it.id, 1))
}

func (r *running) ask(name string, args any) {
	r.Handle(context.Background(), control.Command{Name: name, Args: args, Peer: control.Peer{UID: 501}})
}

func TestIndexFailsWhileProcessing(t *testing.T) {
	faultCase{prepare: func(t *testing.T, e *env) (func() *running, func(*running)) {
		e.setPolicy("mode: dry_run", "mode: live")
		e.archive("Rechnungen/2026/2026-10-03_Musterwerk_Rechnung.pdf", docgen.TextPDF(strings.ReplaceAll(invoiceText, "03.11.", "03.10.")))
		start := func() *running { return e.startProcessing(t) }
		start().syncAll(e)
		e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
		e.inbox("copy.pdf", docgen.TextPDF(invoiceText))
		e.inbox("letter.pdf", docgen.TextPDF(letterText))
		return start, func(d *running) {
			d.Handle(context.Background(), runOnceCommand())
			e.clk.Advance(31 * time.Second)
			d.Handle(context.Background(), runOnceCommand())
		}
	}}.everyStep(t)
}

func TestIndexFailsWhileApproving(t *testing.T) {
	inReview(nil, func(d *running, it itemRow) {
		d.do(func() { d.Resolve(it.id, ActionApprove, nil, it.version, "uid:501") })
	}).everyStep(t)
}

func TestIndexFailsWhileLeavingUnfiled(t *testing.T) {
	inReview(nil, func(d *running, it itemRow) {
		d.do(func() { d.Resolve(it.id, ActionUnfile, nil, it.version, "uid:501") })
	}).everyStep(t)
}

func TestIndexFailsWhileDeleting(t *testing.T) {
	inReview(nil, func(d *running, it itemRow) { d.trash(executor.OpDelete, it.id, it.version) }).everyStep(t)
}

func TestIndexFailsWhileReturning(t *testing.T) {
	inReview(nil, func(d *running, it itemRow) { d.trash(executor.OpReturn, it.id, it.version) }).everyStep(t)
}

func TestIndexFailsWhileUndoing(t *testing.T) {
	inReview(approved, func(d *running, it itemRow) { d.do(func() { d.Undo(it.fileID, "cli", "uid:501") }) }).everyStep(t)
}

func TestIndexFailsWhileRestoring(t *testing.T) {
	inReview(deleted, func(d *running, it itemRow) { d.restore(it.fileID, it.version) }).everyStep(t)
}

func TestIndexFailsWhilePurging(t *testing.T) {
	c := inReview(func(t *testing.T, e *env, d *running, it itemRow) {
		deleted(t, e, d, it)
		e.clk.Advance((TrashDays + 1) * 24 * time.Hour)
		d.do(d.purgeTick)
		e.clk.Advance(purgePatience)
	}, func(d *running, _ itemRow) { d.do(d.purgeTick) })
	c.removes = true
	c.everyStep(t)
}

func TestIndexFailsWhileEmptyingTheTrash(t *testing.T) {
	c := inReview(deleted, func(d *running, it itemRow) { d.EmptyTrash(context.Background(), it.version, "pc:TEST") })
	c.removes = true
	c.everyStep(t)
}

func TestIndexFailsWhileLooking(t *testing.T) {
	c := inReview(nil, func(d *running, it itemRow) {
		if f, _, err := d.OpenDocument(it.fileID); err == nil {
			f.Close()
		}
		d.MarkSeen(context.Background(), it.version, "pc:TEST")
		d.ask("status", nil)
	})
	c.reads = true
	c.everyStep(t)
}

func TestIndexFailsWhileConfirming(t *testing.T) {
	faultCase{prepare: func(t *testing.T, e *env) (func() *running, func(*running)) {
		e.setPolicy("mode: dry_run", "mode: live")
		start := func() *running { return e.startProcessing(t) }
		id, v := start().tracked(t, e, "Wohnung/2026/Strom 2026-10-01.pdf", docgen.TextPDF(strom+"01.10.2026"))
		return start, func(d *running) {
			d.do(func() {
				d.Confirm(id, v, ConfirmValues{Category: "rechnung", Issuer: "Stromwerk & Soehne", Date: "2026-10-01", LearnScheme: true}, "uid:501")
			})
		}
	}}.everyStep(t)
}

func TestIndexFailsAfterUserChanges(t *testing.T) {
	faultCase{prepare: func(t *testing.T, e *env) (func() *running, func(*running)) {
		e.setPolicy("mode: dry_run", "mode: live")
		e.fill(20)
		e.archive("Rechnungen/2026/2026-10-03_Musterwerk_Rechnung.pdf", docgen.TextPDF(invoiceText))
		e.archive("Alt/a.txt", []byte("Brief vom 01.10.2026"))
		start := func() *running { return e.startProcessing(t) }
		start().syncAll(e)
		e.userMove("Rechnungen/2026/2026-10-03_Musterwerk_Rechnung.pdf", "Strom/2026/2026-10-03_Musterwerk_Rechnung.pdf")
		e.userDelete("Alt/a.txt")
		e.archive("Neu/2026-10-05_Neu.txt", []byte("Neuer Brief vom 05.10.2026"))
		return start, func(d *running) {
			for range 3 {
				e.clk.Advance(time.Hour)
				d.do(func() { d.run.sync.next = time.Time{}; d.syncTick() })
			}
		}
	}}.everyStep(t)
}

func TestIndexFailsWhileLearning(t *testing.T) {
	faultCase{prepare: func(t *testing.T, e *env) (func() *running, func(*running)) {
		e.archive("Rechnungen/2026/2026-10-03_Musterwerk_Rechnung.pdf", docgen.TextPDF(invoiceText))
		e.archive("Rechnungen/2026/2026-10-04_Laden_Rechnung.pdf", docgen.TextPDF(strom+"04.10.2026"))
		start := func() *running { return e.startProcessing(t) }
		start()
		return start, func(d *running) {
			d.ask("index_archive", &control.IndexArchiveArgs{})
			d.ask("eval_archive", &control.EvalArchiveArgs{})
		}
	}}.everyStep(t)
}

func TestIndexFailsWhileMakingARule(t *testing.T) {
	c := inReview(nil, func(d *running, it itemRow) {
		d.CreateRule(context.Background(), it.id, RuleInput{Category: "rechnung", Issuer: "Musterwerk", Phrases: []string{"Musterwerk Energie"}, Priority: 7}, true, "ui:admin")
	})
	prepare := c.prepare
	c.prepare = func(t *testing.T, e *env) (func() *running, func(*running)) {
		e.realRulesRepo(t)
		return prepare(t, e)
	}
	c.everyStep(t)
}

// where is what the user has: every document with its place, and what the index says about it.
func (e *env) where(t *testing.T, d *running) string {
	t.Helper()
	var out []string
	for doc, places := range e.documents(t) {
		for _, p := range places {
			out = append(out, fmt.Sprintf("%s %08x", p, crc32.ChecksumIEEE([]byte(doc))))
		}
	}
	slices.Sort(out)
	d.do(func() {
		for _, q := range []string{
			`SELECT status || ' ' || COALESCE(root, '-') || '/' || COALESCE(rel_path, '-') || ' ' || COALESCE(category, '-') || ' ' || COALESCE(issuer, '-') FROM files ORDER BY file_id`,
			`SELECT reason || ' ' || status FROM review_items ORDER BY id`,
		} {
			d.rows(q, nil, func(scan func(...any) error) error {
				var s string
				err := scan(&s)
				out = append(out, s)
				return err
			})
		}
	})
	return strings.Join(out, "\n")
}

// documents are the contents of all documents with their places.
func (e *env) documents(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, root := range []string{"inbox", "review", "duplicates", "archive"} {
		for _, f := range e.files(root) {
			b, err := os.ReadFile(filepath.Join(e.root, root, f))
			must(t, err)
			out[string(b)] = append(out[string(b)], root+"/"+f)
		}
	}
	return out
}

// everyStep does the case once without a failure, and then with one at each step, or at maxSteps of them.
func (c faultCase) everyStep(t *testing.T) {
	requireMac(t)
	steps, want := c.fail(t, 0, "")
	if steps < 5 {
		t.Fatalf("%d steps", steps)
	}
	for n := 1; n <= steps; n += 1 + (steps-1)/maxSteps {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			t.Parallel()
			c.fail(t, n, want)
		})
	}
}

// fail does the case with the n-th step failing (0: none) and returns the number of steps and how it ends.
func (c faultCase) fail(t *testing.T, n int, want string) (steps int, after string) {
	e := newEnv(t)
	start, do := c.prepare(t, e)
	d, had := e.last, e.documents(t)
	name, db, err := faultdb.New()
	must(t, err)
	d.do(func() {
		d.ix.Close()
		if d.ix, err = index.Open(d.dbPath, index.WithDriver(name)); err == nil {
			d.apply = d.ix.Apply
		}
	})
	must(t, err)
	db.Fail(n)
	do(d)
	steps = db.Done()
	db.Fail(0)
	if n > 0 {
		if steps < n {
			return steps, "" // there was a step more the first time
		}
		if reason := d.haltReason(); reason != HaltIndexFailure && !(c.reads && reason == "") {
			t.Errorf("halted: %q", reason)
		}
		has := e.documents(t)
		if !maps.EqualFunc(has, had, func(a, b []string) bool { return len(a) == len(b) }) && !(c.removes && len(has) == len(had)-1) {
			t.Errorf("documents %v, before %v", slices.Collect(maps.Values(has)), slices.Collect(maps.Values(had)))
		}
		if n%2 == 0 { // every other time the daemon is restarted first
			d.stop()
			d = start()
		}
		if _, err := d.cmd(t, "resume"); err != nil {
			t.Fatalf("resume: %v", err)
		}
		do(d)
	}
	d.runOnce(t) // a document in review without an item gets one (C151)
	if after = e.where(t, d); n > 0 && after != want {
		t.Errorf("it ends with\n%s\nwant\n%s", after, want)
	}
	return steps, after
}
