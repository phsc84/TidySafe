package pipeline

import (
	"context"
	"errors"

	"testing"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/testutil/faultdb"
)

// TestRequestsWithoutIndex: whatever a request cannot read in the index, it says so and does nothing. "Not
// known" and "cannot be read" must never look the same (I7).
func TestRequestsWithoutIndex(t *testing.T) {
	s := newShelf(t)
	ctx := context.Background()
	name, db, err := faultdb.New()
	must(t, err)
	s.do(func() {
		s.ix.Close()
		if s.ix, err = index.Open(s.dbPath, index.WithDriver(name)); err == nil {
			s.apply = s.ix.Apply
		}
	})
	must(t, err)
	handle := func(name string, args any) func() error {
		return func() error {
			_, err := s.Handle(ctx, control.Command{Name: name, Args: args, Peer: control.Peer{UID: 501}})
			return err
		}
	}
	resolve := func(it itemRow, action string, v *ResolveValues) func() error {
		return func() error { _, err := s.resolve(t, it.id, action, v, it.version); return err }
	}
	seen, trackedSeq, trashedSeq := s.seqOf(t, s.tracked), s.seqOf(t, s.tracked), s.seqOf(t, s.trashed.fileID)
	unfiledVersion := s.version(t, s.unfiled.id)

	for _, c := range []struct {
		name  string
		least int // reads that were failed
		do    func() error
	}{
		{"status", 3, handle("status", nil)},
		{"seen", 1, func() error { return s.MarkSeen(ctx, seen, "pc:TEST") }},
		{"log seen", 1, func() error { return s.MarkLogSeen(ctx, seen, "pc:TEST") }},
		{"index the archive", 1, handle("index_archive", &control.IndexArchiveArgs{})},
		{"self-test", 1, handle("eval_archive", &control.EvalArchiveArgs{})},
		{"make a rule", 1, func() error {
			_, err := s.CreateRule(ctx, s.open.id, RuleInput{Category: "rechnung", Issuer: "Musterwerk", Phrases: []string{"Musterwerk Energie"}, Priority: 7}, true, "ui:admin")
			return err
		}},
		{"leave unfiled", 1, resolve(s.open, ActionUnfile, nil)},
		{"open again", 1, resolve(itemRow{id: s.unfiled.id, version: unfiledVersion}, ActionReopen, nil)},
		{"approve several", 1, func() error {
			res, err := s.BulkApproveItems(ctx, []BulkItem{{ID: s.unfiled.id, Version: unfiledVersion + 1}}, "pc:TEST")
			return errors.Join(err, res.Err)
		}},
		{"undo", 3, func() error { _, err := s.undo(t, s.archived.fileID); return err }},
		{"restore", 1, func() error { return s.restore(s.trashed.fileID, trashedSeq) }},
		{"confirm", 2, func() error {
			_, err := s.ConfirmFile(ctx, s.tracked, trackedSeq, ConfirmValues{Category: "rechnung", Issuer: "Stromwerk", Date: "2026-10-01"}, "pc:TEST")
			return err
		}},
		{"empty the trash", 1, func() error {
			_, err := s.EmptyTrash(ctx, 1<<40, "pc:TEST")
			return err
		}},
		{"delete", 1, func() error { return s.trash(executor.OpDelete, s.open.id, s.open.version+1) }},
	} {
		if n := s.atEveryRead(t, db, c.name, c.do); n < c.least {
			t.Errorf("%s: only %d reads failed", c.name, n)
		}
	}
}

// atEveryRead repeats the request, each time with the next access to the index failing, until the request has
// written something or runs through. It returns how often the request was refused.
func (s *shelf) atEveryRead(t *testing.T, db *faultdb.Steps, name string, do func() error) int {
	t.Helper()
	for n := 1; ; n++ {
		state, events := s.e.where(t, s.running), len(s.e.events())
		db.Fail(n)
		err := do()
		steps := db.Done()
		db.Fail(0)
		if steps < n {
			if err != nil {
				t.Errorf("%s: %v although nothing failed", name, err)
			}
			return n - 1
		}
		wrote := false
		for _, r := range s.e.events()[events:] {
			wrote = wrote || r.Event != "halted"
		}
		if _, err := s.cmd(t, "resume"); err != nil {
			t.Fatalf("%s: resume: %v", name, err)
		}
		if wrote {

			return n - 1
		}
		if err == nil {
			t.Errorf("%s: access %d to the index failed, and the answer does not say so", name, n)
		}
		if now := s.e.where(t, s.running); now != state {
			t.Errorf("%s: access %d failed, but it changed from\n%s\nto\n%s", name, n, state, now)
		}

	}
}
