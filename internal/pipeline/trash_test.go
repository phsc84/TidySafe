package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

func (r *running) trash(op, id string, version int64) error {
	var err error
	r.do(func() { err = r.Trash(id, op, version, "pc:TEST") })
	return err
}

func (r *running) restore(fileID string, version int64) error {
	var err error
	r.do(func() { _, err = r.Restore(fileID, version, "pc:TEST") })
	return err
}

func (r *running) seqOf(t *testing.T, fileID string) int64 {
	return int64(r.queryInt(t, `SELECT last_seq FROM files WHERE file_id = ?`, fileID))
}

// Delete, restore, delete again, and 30 days later it is gone for good (C143, §12.8).
func TestTrashAndPurge(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	doc := docgen.TextPDF(invoiceText)
	e.inbox("scan.pdf", doc)
	d.settle(t, e)
	it := d.items(t)[0]
	refs := d.refsVersion(t)

	if err := d.trash(executor.OpDelete, it.id, 9); code(err) != control.CodeConflict {
		t.Errorf("stale version: %v", err)
	}
	if err := d.trash(executor.OpPurge, it.id, 1); code(err) != control.CodeBadRequest {
		t.Errorf("another op: %v", err)
	}
	if err := d.trash(executor.OpDelete, it.id, 1); err != nil {
		t.Fatal(err)
	}
	if got := e.files("review"); len(got) != 1 || !strings.HasPrefix(got[0], ".trash/") {
		t.Fatalf("review: %v", got)
	}
	if err := d.trash(executor.OpDelete, it.id, 2); code(err) != control.CodeConflict {
		t.Errorf("twice: %v", err)
	}
	if _, err := d.resolve(t, it.id, ActionReopen, nil, 2); code(err) != control.CodeConflict {
		t.Errorf("reopen: %v", err)
	}
	if f, name, err := d.OpenDocument(it.fileID); err != nil || name != "scan.pdf" { // still shown
		t.Errorf("open: %v", err)
	} else {
		f.Close()
	}
	if err := d.restore(it.fileID, 1); code(err) != control.CodeConflict {
		t.Errorf("stale restore: %v", err)
	}
	if err := d.restore(it.fileID, d.seqOf(t, it.fileID)); err != nil {
		t.Fatal(err)
	}
	if now := d.items(t)[0]; now.status != "open" || now.version != 3 || e.total() != 1 {
		t.Fatalf("restored: %+v", now)
	}
	d.runOnce(t) // the item has its file: not "vanished"
	if now := d.items(t)[0]; now.status != "open" {
		t.Fatalf("after a scan: %+v", now)
	}

	if _, err := d.resolve(t, it.id, ActionUnfile, nil, 3); err != nil { // left unfiled can be deleted, too
		t.Fatal(err)
	}
	if err := d.trash(executor.OpReturn, it.id, 4); err != nil {
		t.Fatal(err)
	}
	if d.refsVersion(t) != refs {
		t.Error("something was learned from it")
	}
	text := filepath.Join(e.root, "state", "cache", "text", it.fileID+".txt.gz")
	if _, err := os.Stat(text); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(TrashDays*24*time.Hour - time.Hour)
	d.do(d.purgeTick)
	if len(e.files("review")) != 1 {
		t.Fatal("too early")
	}
	e.clk.Advance(2 * time.Hour)
	e.setKillSwitch(true)
	d.do(d.purgeTick)
	if len(e.files("review")) != 1 {
		t.Fatal("under the kill switch")
	}
	e.setKillSwitch(false)
	d.do(d.purgeTick)
	e.clk.Advance(purgePatience - time.Second)
	d.do(d.purgeTick)
	if len(e.files("review")) != 1 {
		t.Fatal("at the first look")
	}
	e.clk.Advance(time.Second)
	d.do(d.purgeTick)
	if got := e.files("review"); len(got) != 0 {
		t.Fatalf("not purged: %v", got)
	}
	if _, err := os.Stat(text); err == nil {
		t.Error("its text is still there")
	}
	if err := d.restore(it.fileID, d.seqOf(t, it.fileID)); code(err) != control.CodeConflict {
		t.Errorf("restore after the purge: %v", err)
	}

	// The same document may come back; it is a new one.
	e.inbox("scan.pdf", doc)
	d.settle(t, e)
	if its := d.items(t); len(its) != 2 || its[1].status != "open" {
		t.Errorf("again: %+v", its)
	}
	for _, r := range eventsNamed(e.events(), "action_result") {
		op, user := r.Data["op"], r.Actor == journal.ActorUser
		if want := op == "delete" || op == "return" || op == "restore"; want != user {
			t.Errorf("%v: actor %s (I13)", op, r.Actor)
		}
	}
	d.stop()
}

// Without the archive's drive every file of the bin seems to be gone. Nothing is counted as removed, and
// the bin is as it was when the drive is back.
func TestPurgeDriveMissing(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	d.settle(t, e)
	it := d.items(t)[0]
	if err := d.trash(executor.OpDelete, it.id, 1); err != nil {
		t.Fatal(err)
	}
	seen := int64(d.queryInt(t, `SELECT MAX(seq) FROM trash`))
	review := filepath.Join(e.root, "review")
	drive := func(there bool) {
		t.Helper()
		from, to, err := review, review+" away", errors.New("the drive is missing")
		if there {
			from, to, err = to, from, nil
		}
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
		d.do(func() { d.run.exec.CheckVolume = func() error { return err } })
	}
	drive(false)
	if res, err := d.EmptyTrash(context.Background(), seen, "pc:TEST"); code(err) != control.CodeConflict || res.Removed != 0 {
		t.Errorf("emptied by the user: %+v %v", res, err)
	}
	e.clk.Advance((TrashDays + 1) * 24 * time.Hour)
	d.do(d.purgeTick)
	e.clk.Advance(purgePatience)
	d.do(d.purgeTick)
	if n := e.count("action_intent", dataIs("op", "purge")); n != 0 {
		t.Errorf("%d documents were to be removed", n)
	}
	drive(true)
	if n := d.queryInt(t, `SELECT COUNT(*) FROM trash`); n != 1 || len(e.files("review")) != 1 {
		t.Fatalf("%d documents in the bin, files %v", n, e.files("review"))
	}
	if h := d.haltReason(); h != "" {
		t.Errorf("halted: %s", h)
	}
	if res, err := d.EmptyTrash(context.Background(), seen, "pc:TEST"); err != nil || res.Removed != 1 || len(e.files("review")) != 0 {
		t.Errorf("with the drive: %+v %v", res, err)
	}
}

// A clock that is years ahead after the start must not empty the bin before it is set right (C160).
func TestPurgeWaitsForTheClock(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	d.settle(t, e)
	if err := d.trash(executor.OpDelete, d.items(t)[0].id, 1); err != nil {
		t.Fatal(err)
	}
	const ahead = 10 * 365 * 24 * time.Hour
	for range 2 { // the second time the first look is forgotten
		e.clk.Advance(ahead)
		d.do(d.purgeTick)
		e.clk.Advance(purgePatience / 2)
		d.do(d.purgeTick)
		e.clk.Advance(-ahead)
		d.do(d.purgeTick)
	}
	if len(e.files("review")) != 1 {
		t.Error("removed although its time is not over")
	}
}

// Deleted while the clock was behind, a document stays 30 days from then on, not from what the clock said
// (C165).
func TestPurgeAfterAClockBehind(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	d.settle(t, e)
	const behind = 90 * 24 * time.Hour
	e.clk.Advance(-behind)
	if err := d.trash(executor.OpDelete, d.items(t)[0].id, 1); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(behind)
	look := func(after time.Duration) int {
		e.clk.Advance(after)
		d.do(d.purgeTick)
		e.clk.Advance(purgePatience)
		d.do(d.purgeTick)
		return len(e.files("review"))
	}
	if look(0) != 1 || look((TrashDays-1)*24*time.Hour) != 1 {
		t.Error("removed although its time is not over")
	}
	if look(24*time.Hour) != 0 {
		t.Error("not removed after its time")
	}
}

// A file that is not the document any more is never removed.
func TestPurgeKeepsOtherContent(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	d.settle(t, e)
	if err := d.trash(executor.OpDelete, d.items(t)[0].id, 1); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(e.root, "review", e.files("review")[0])
	os.WriteFile(p, []byte("another document"), 0o640)
	e.clk.Advance((TrashDays + 1) * 24 * time.Hour)
	d.do(d.purgeTick)
	for range 2 {
		e.clk.Advance(purgePatience)
		d.do(d.purgeTick)
	}
	d.do(func() {
		if !d.run.keepTrash[filepath.Base(p)] {
			t.Error("not looked at")
		}
	})
	if _, err := os.Stat(p); err != nil {
		t.Error("removed")
	}
	if n := e.count("action_intent", dataIs("op", "purge")); n != 0 {
		t.Errorf("%d intents", n)
	}
}

// The uploaded original goes with the document, through the agent, and a new upload is taken again.
func TestTrashDiscardsUpload(t *testing.T) {
	requireMac(t)
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t, e.withIngest(t))
	os.Mkdir(filepath.Join(e.root, "mactrash"), 0o700)
	a, ctx := e.agent(d), context.Background()
	send := func(name string) {
		e.upload(name, docgen.TextPDF(invoiceText))
		a.Round(ctx)
		e.clk.Advance(61 * time.Second)
		a.Round(ctx)
		d.settle(t, e)
	}
	send("rechnung.pdf")
	if err := d.trash(executor.OpDelete, d.items(t)[0].id, 1); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(6 * time.Minute)
	a.Round(ctx)
	if u, m := e.files("upload"), e.files("mactrash"); len(u) != 0 || strings.Join(m, " ") != "rechnung.pdf" {
		t.Fatalf("upload folder %v, Trash %v", u, m)
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM upload_discard`); n != 0 {
		t.Errorf("%d left", n)
	}
	send("nochmal.pdf")
	if its := d.items(t); len(its) != 2 || its[1].status != "open" {
		t.Errorf("uploaded again: %+v", its)
	}
	if u := e.files("upload"); strings.Join(u, " ") != "_ingested/2026-12/nochmal.pdf" {
		t.Errorf("upload folder: %v", u)
	}
}

// Emptying removes what the user has seen, more than one step's worth, and nothing that came later (C144).
func TestEmptyTrash(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	const n = maxPurge + 2
	for i := range n {
		e.inbox(fmt.Sprintf("scan%02d.pdf", i), docgen.TextPDF(fmt.Sprintf("%s\nNr. %d", invoiceText, i)))
	}
	d.settle(t, e)
	its := d.items(t)
	if len(its) != n {
		t.Fatalf("%d items", len(its))
	}
	for _, it := range its[1:] {
		if err := d.trash(executor.OpDelete, it.id, 1); err != nil {
			t.Fatal(err)
		}
	}
	seen := int64(d.queryInt(t, `SELECT MAX(seq) FROM trash`))
	if err := d.trash(executor.OpDelete, its[0].id, 1); err != nil {
		t.Fatal(err)
	}
	var changed string
	d.ix.DB().QueryRow(`SELECT rel_path FROM trash WHERE file_id = ?`, its[1].fileID).Scan(&changed)
	os.WriteFile(filepath.Join(e.root, "review", ".trash", changed), []byte("another document"), 0o640)

	e.setKillSwitch(true)
	if _, err := d.EmptyTrash(context.Background(), seen, "pc:TEST"); code(err) != control.CodeKillSwitch {
		t.Errorf("kill switch: %v", err)
	}
	e.setKillSwitch(false)
	res, err := d.EmptyTrash(context.Background(), seen, "pc:TEST")
	if err != nil || res.Removed != n-2 || res.Kept != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if left := e.files("review"); len(left) != 2 {
		t.Errorf("left: %v", left)
	}
	if err := d.restore(its[0].fileID, d.seqOf(t, its[0].fileID)); err != nil {
		t.Errorf("the later one: %v", err)
	}
	for _, r := range eventsNamed(e.events(), "action_result") {
		if r.Data["op"] == "purge" && (r.Actor != journal.ActorUser || r.ActorID == nil || *r.ActorID != "pc:TEST") {
			t.Errorf("actor %s (I13)", r.Actor)
		}
	}
}
