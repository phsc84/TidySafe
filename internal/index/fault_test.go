package index

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/journal"
)

// errDisk is what the database says when a step fails, e.g. because the disk is full.
var errDisk = errors.New("injected: the disk is full")

// failing is SQLite with a step that fails: the left-th statement, beginning or end of a transaction
// from now on. 0: none.
type failing struct {
	driver.Driver
	left int
}

func (f *failing) step() error {
	if f.left > 0 {
		if f.left--; f.left == 0 {
			return errDisk
		}
	}
	return nil
}

func (f *failing) Open(name string) (driver.Conn, error) {
	c, err := f.Driver.Open(name)
	if err != nil {
		return nil, err
	}
	return &failingConn{c, f}, nil
}

type failingConn struct {
	driver.Conn
	f *failing
}

func (c *failingConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if err := c.f.step(); err != nil {
		return nil, err
	}
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
}

func (c *failingConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if err := c.f.step(); err != nil {
		return nil, err
	}
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
}

func (c *failingConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	if err := c.f.step(); err != nil {
		return nil, err
	}
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, o)
	return failingTx{tx, c.f}, err
}

type failingTx struct {
	driver.Tx
	f *failing
}

func (tx failingTx) Commit() error {
	if err := tx.f.step(); err != nil {
		tx.Tx.Rollback()
		return err
	}
	return tx.Tx.Commit()
}

// openFailing is openT with a database whose steps can fail.
func openFailing(t *testing.T) (*Index, *failing) {
	t.Helper()
	plain, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	f := &failing{Driver: plain.Driver()}
	plain.Close()
	sql.Register(t.Name(), f)
	db, err := sql.Open(t.Name(), dsn(filepath.Join(t.TempDir(), "tidysafe.db"), false, "OFF"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return &Index{db: db}, f
}

// failEveryStep does do with the first step failing, then the second, and so on, until none fails.
// Every time do has to report it, and the index has to be as before.
func failEveryStep(t *testing.T, ix *Index, f *failing, what string, do func() error) {
	t.Helper()
	before := dump(t, ix)
	for n := 1; ; n++ {
		f.left = n
		err := do()
		if f.left > 0 { // the failure was not reached: this time it was done
			f.left = 0
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			return
		}
		if !errors.Is(err, errDisk) {
			t.Fatalf("%s: step %d failed, but the answer is %v", what, n, err)
		}
		if after := dump(t, ix); after != before {
			t.Fatalf("%s: step %d failed and the index is half changed: %s", what, n, firstDiff(before, after))
		}
	}
}

// kindOf is the event with the values its projection depends on.
func kindOf(r journal.Record) string {
	kind := r.Event
	for _, k := range []string{"op", "status", "action", "method", "how", "active", "present", "decision", "mode"} {
		if v, ok := r.Data[k]; ok {
			kind += fmt.Sprintf(" %s=%v", k, v)
		}
	}
	return kind
}

// TestEveryStepCanFail replays a random journal, and for each kind of event the database fails at
// every single step: the event is then not in the index at all, and works the next time (I7, §16.1).
func TestEveryStepCanFail(t *testing.T) {
	ix, f := openFailing(t)
	f.left = 1
	if err := ix.migrate(); !errors.Is(err, errDisk) {
		t.Fatalf("migrate: %v", err)
	}
	for n := 2; ; n++ {
		f.left = n
		err := ix.migrate()
		if f.left > 0 {
			f.left = 0
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		if !errors.Is(err, errDisk) {
			t.Fatalf("migrate: step %d failed, but the answer is %v", n, err)
		}
	}
	tried := map[string]int{}
	for _, r := range genRecords(t, 3)[:1500] {
		if kind := kindOf(r); tried[kind] < 3 {
			tried[kind]++
			failEveryStep(t, ix, f, fmt.Sprintf("seq %d %s", r.Seq, kind), func() error { return ix.Apply(r) })
		} else if err := ix.Apply(r); err != nil {
			t.Fatal(err)
		}
	}
	for event := range projections {
		found := false
		for kind := range tried {
			found = found || strings.HasPrefix(kind, event)
		}
		if !found && event != "ingest_discarded" && event != "rule_created" && event != "rules_edited" && event != "config_rejected" && event != "journal_repaired" {
			t.Errorf("no %s among the events", event)
		}
	}
	for _, do := range []func() error{
		func() error { _, _, err := ix.Tail(); return err },
		func() error { _, err := ix.CatchUp(t.TempDir()); return err },
		func() error { _, err := ix.SyncWithJournal(t.TempDir(), 1500, ""); return err },
	} {
		if f.left = 1; !errors.Is(do(), errDisk) {
			t.Error("a tail that cannot be read is not reported")
		}
	}
}

// TestDamagedEvents: a record whose data has the wrong form, or refers to nothing, is refused and
// changes nothing. It is never projected by half.
func TestDamagedEvents(t *testing.T) {
	ix := openT(t)
	c := &chain{t: t}
	id := fid(1)
	at := func(root, path string) map[string]any { return map[string]any{"root": root, "path": path} }
	applyAll(t, ix, []journal.Record{
		c.d("file_detected", id, map[string]any{"original_name": "a.pdf", "type": "pdf"}),
		c.d("review_created", id, map[string]any{"review_id": "rv-000001", "reason": "undo"}),
	})
	list := []any{1}
	for _, bad := range []struct {
		event, file string
		data        map[string]any
	}{
		{"file_detected", id, map[string]any{"original_name": list}},
		{"file_detected", "", map[string]any{"original_name": "a.pdf"}},
		{"extraction_done", id, map[string]any{"sender_keys": "x"}},
		{"extraction_done", "", nil},
		{"classification", id, map[string]any{"category": list}},
		{"classification", "", nil},
		{"decision", id, map[string]any{"decision": list}},
		{"decision", "", nil},
		{"action_result", id, map[string]any{"op": list}},
		{"action_result", "", map[string]any{"op": "file", "status": "ok", "dst": at("archive_root", "a.pdf")}},
		{"action_result", id, map[string]any{"op": "file", "status": "ok"}},
		{"action_result", id, map[string]any{"op": "file", "status": "ok", "dst": at("archive_root", "")}},
		{"action_result", id, map[string]any{"op": "file", "status": "ok", "dst": at("", "a.pdf")}},
		{"action_result", id, map[string]any{"op": "purge", "status": "ok"}},
		{"action_result", id, map[string]any{"op": "purge", "status": "ok", "src": at("trash", "")}},
		{"action_result", fid(2), map[string]any{"op": "file", "status": "ok", "dst": at("archive_root", "a.pdf")}},
		{"review_created", id, map[string]any{"review_id": list}},
		{"review_created", id, map[string]any{"reason": "undo"}},
		{"review_created", "", map[string]any{"review_id": "rv-000002"}},
		{"review_resolved", "", map[string]any{"review_id": list}},
		{"review_resolved", "", map[string]any{"review_id": "rv-000009", "action": "file"}},
		{"review_resolved", "", map[string]any{"review_id": "rv-000001", "action": "burn"}},
		{"retry", "", nil},
		{"archive_moved", id, map[string]any{"to": "x"}},
		{"archive_moved", id, map[string]any{"how": "rename"}},
		{"archive_moved", "", map[string]any{"to": at("archive_root", "a.pdf")}},
		{"archive_removed", id, map[string]any{"from": "x"}},
		{"archive_removed", "", nil},
		{"archive_added", id, map[string]any{"to": "x"}},
		{"archive_added", "", map[string]any{"to": at("archive_root", "a.pdf")}},
		{"attention_changed", "", map[string]any{"kind": list}},
		{"attention_changed", "", map[string]any{"active": true}},
		{"halted", "", map[string]any{"reason": list}},
		{"kill_switch", "", map[string]any{"present": "x"}},
		{"seen", "", map[string]any{"to_seq": "x"}},
		{"ingest_stopped", "", map[string]any{"reason": list}},
		{"ingest_result", "", map[string]any{"status": list}},
		{"ingest_discarded", "", map[string]any{"status": list}},
		{"run_finished", "", map[string]any{"counts": "x"}},
		{"config_loaded", "", map[string]any{"mode": list}},
		{"mode_changed", "", map[string]any{"to": list}},
		{"health", "", map[string]any{"ok": "x"}},
	} {
		before := dump(t, ix)
		n := len(c.recs)
		r := c.d(bad.event, bad.file, bad.data)
		c.recs = c.recs[:n]
		data, _ := json.Marshal(bad.data)
		if err := ix.Apply(r); err == nil {
			t.Errorf("%s %s (file %q) accepted", bad.event, data, bad.file)
		} else if !strings.Contains(err.Error(), bad.event) {
			t.Errorf("the error does not name the event %s: %v", bad.event, err)
		}
		if after := dump(t, ix); after != before {
			t.Errorf("%s %s changed the index: %s", bad.event, data, firstDiff(before, after))
		}
	}
}

// TestDamagedIndex: an index that is not one, or whose tail is damaged, is reported.
func TestDamagedIndex(t *testing.T) {
	dir := t.TempDir()
	garbage := filepath.Join(dir, "garbage.db")
	if err := os.WriteFile(garbage, []byte(strings.Repeat("this is no database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if ix, err := Open(garbage); err == nil {
		ix.Close()
		t.Error("Open accepted a file that is no database")
	}
	if db, err := OpenReadOnly(filepath.Join(dir, "no", "such.db")); err == nil {
		db.Close()
		t.Error("OpenReadOnly accepted a missing database")
	}
	if ix, err := Rebuild(filepath.Join(dir, "no", "such.db"), dir, t0); err == nil {
		ix.Close()
		t.Error("Rebuild in a missing folder")
	}
	ix := openT(t)
	c := &chain{t: t}
	applyAll(t, ix, []journal.Record{c.d("daemon_started", "", nil)})
	ix.db.Exec(`UPDATE meta SET value = 'x' WHERE key = 'last_seq'`)
	if _, _, err := ix.Tail(); err == nil {
		t.Error("a tail that is no number accepted")
	}
	if err := ix.Apply(c.d("daemon_started", "", nil)); err == nil {
		t.Error("Apply on a damaged tail")
	}
}
