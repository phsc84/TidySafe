package pipeline

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// What the user asks for is refused when it does not fit what is there, with the reason, and then nothing is
// moved, recorded or changed (§14.1, §12.7, §12.8).

// shelf is an installation with a document in every place.
type shelf struct {
	*running
	e                                *env
	open, unfiled, trashed, archived itemRow
	tracked                          string // in the archive, only its place is known
}

func newShelf(t *testing.T) *shelf {
	t.Helper()
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	s := &shelf{running: e.startProcessing(t), e: e}
	s.tracked, _ = s.running.tracked(t, e, "Alt/Strom.pdf", docgen.TextPDF(strom+"01.10.2026"))
	for i, name := range []string{"open", "unfiled", "trashed", "archived"} {
		e.inbox(name+".pdf", docgen.TextPDF(strings.Replace(invoiceText, "03.11.2026", "0"+strconv.Itoa(i+1)+".11.2026", 1)))
	}
	s.settle(t, e)
	items := map[string]itemRow{}
	for _, it := range s.items(t) {
		items[s.queryStr(t, `SELECT original_name FROM files WHERE file_id = ?`, it.fileID)] = it
	}
	s.open, s.unfiled, s.trashed, s.archived = items["open.pdf"], items["unfiled.pdf"], items["trashed.pdf"], items["archived.pdf"]
	_, err := s.resolve(t, s.unfiled.id, ActionUnfile, nil, 1)
	must(t, err)
	must(t, s.trash(executor.OpDelete, s.trashed.id, 1))
	_, err = s.resolve(t, s.archived.id, ActionApprove, nil, 1)
	must(t, err)
	return s
}

// refuses checks that do fails with the code and the text, and that everything is as before.
func (s *shelf) refuses(t *testing.T, name, code, text string, do func() error) {
	t.Helper()
	state, events := s.e.where(t, s.running), len(s.e.events())
	err := do()
	if codeOf(err) != code || err == nil || !strings.Contains(err.Error(), text) {
		t.Errorf("%s: %v (%s), want %s with %q", name, err, codeOf(err), code, text)
	}
	if n := len(s.e.events()); n != events {
		t.Errorf("%s: %d events were written", name, n-events)
	}
	if now := s.e.where(t, s.running); now != state {
		t.Errorf("%s: changed from\n%s\nto\n%s", name, state, now)
	}
}

func (s *shelf) version(t *testing.T, id string) int64 {
	return int64(s.queryInt(t, `SELECT version FROM review_items WHERE id = ?`, id))
}

func TestRequestsRefused(t *testing.T) {
	s := newShelf(t)
	ctx := context.Background()
	none := strings.Repeat("0", 64)
	resolve := func(id, action string, version int64) func() error {
		return func() error { _, err := s.resolve(t, id, action, nil, version); return err }
	}
	undo := func(target string) func() error {
		return func() error { _, err := s.undo(t, target); return err }
	}
	trash := func(op, id string, version int64) func() error {
		return func() error { return s.trash(op, id, version) }
	}
	restore := func(id string, version int64) func() error { return func() error { return s.restore(id, version) } }
	confirm := func(id string) func() error {
		return func() error {
			_, err := s.ConfirmFile(ctx, id, s.seqOf(t, id), ConfirmValues{Category: "rechnung", Issuer: "A", Date: "2026-10-01"}, "pc:TEST")
			return err
		}
	}
	const conflict, notFound, badRequest = control.CodeConflict, control.CodeNotFound, control.CodeBadRequest
	unfiled, trashed := s.version(t, s.unfiled.id), s.version(t, s.trashed.id)
	for _, c := range []struct {
		name, code, text string
		do               func() error
	}{
		{"resolve an unknown item", notFound, "unknown review item", resolve("rv-999999", ActionApprove, 1)},
		{"resolve an old version", conflict, "This item changed", resolve(s.open.id, ActionUnfile, 2)},
		{"another action", badRequest, "unknown action", resolve(s.open.id, "burn", 1)},
		{"approve what was left unfiled", conflict, "the item is unfiled", resolve(s.unfiled.id, ActionApprove, unfiled)},
		{"leave it unfiled again", conflict, "the item is unfiled", resolve(s.unfiled.id, ActionUnfile, unfiled)},
		{"reopen an open item", conflict, "the item is open", resolve(s.open.id, ActionReopen, 1)},
		{"file without values", "fields", "", resolve(s.open.id, ActionFile, 1)},
		{"undo of an unknown event", notFound, "no file event", undo("999999")},
		{"undo of an event without a file", notFound, "no file event", undo("1")},
		{"undo of an unknown file", notFound, "unknown file", undo(none)},
		{"undo of a file in review", conflict, "the file is review, not archived", undo(s.open.fileID)},
		{"undo of a file in the trash", conflict, "not archived", undo(s.trashed.fileID)},
		{"delete an unknown item", notFound, "unknown review item", trash(executor.OpDelete, "rv-999999", 1)},
		{"delete an old version", conflict, "This item changed", trash(executor.OpDelete, s.open.id, 2)},
		{"another operation", badRequest, "unknown action", trash(executor.OpUndo, s.open.id, 1)},
		{"delete twice", conflict, "the item is", trash(executor.OpDelete, s.trashed.id, trashed)},
		{"return what is in the archive", conflict, "the item is resolved", trash(executor.OpReturn, s.archived.id, s.version(t, s.archived.id))},
		{"restore an unknown file", notFound, "unknown file", restore(none, 1)},
		{"restore what is in review", conflict, "not in the trash", restore(s.open.fileID, s.seqOf(t, s.open.fileID))},
		{"restore an old version", conflict, "This document changed", restore(s.trashed.fileID, s.seqOf(t, s.trashed.fileID)-1)},
		{"confirm a file in review", conflict, "not in the archive", confirm(s.open.fileID)},
		{"confirm a known document", conflict, "already knows", confirm(s.archived.fileID)},
		{"correct an old version", conflict, "This file changed", func() error {
			_, err := s.CorrectFile(ctx, s.archived.fileID, 1, "pc:TEST")
			return err
		}},
		{"correct an unknown file", notFound, "unknown file", func() error {
			_, err := s.CorrectFile(ctx, none, 1, "pc:TEST")
			return err
		}},
		{"approve nothing", badRequest, "1–50 ids", func() error { _, err := s.BulkApproveItems(ctx, nil, nil, "pc:TEST"); return err }},
		{"approve too many", badRequest, "1–50 ids", func() error {
			_, err := s.BulkApproveItems(ctx, make([]string, MaxBulkApprove+1), make([]int64, MaxBulkApprove+1), "pc:TEST")
			return err
		}},
		{"approve without versions", badRequest, "one version each", func() error {
			_, err := s.BulkApproveItems(ctx, []string{s.open.id}, nil, "pc:TEST")
			return err
		}},
	} {
		s.refuses(t, c.name, c.code, c.text, c.do)
	}
}

// moves are the requests that move a document, each of which would work.
func (s *shelf) moves(t *testing.T) map[string]func() error {
	return map[string]func() error{
		"approve": func() error { _, err := s.resolve(t, s.open.id, ActionApprove, nil, 1); return err },
		"undo":    func() error { _, err := s.undo(t, s.archived.fileID); return err },
		"delete":  func() error { return s.trash(executor.OpDelete, s.open.id, 1) },
		"restore": func() error { return s.restore(s.trashed.fileID, s.seqOf(t, s.trashed.fileID)) },
	}
}

// TestMovesRefusedByState: nothing moves in a dry run, while TidySafe is halted, or with the kill switch (I8, I7).
func TestMovesRefusedByState(t *testing.T) {
	s := newShelf(t)
	empty := func() error {
		_, err := s.EmptyTrash(context.Background(), 1<<40, "pc:TEST")
		return err
	}
	confirm := func() error {
		_, err := s.ConfirmFile(context.Background(), s.tracked, s.seqOf(t, s.tracked), ConfirmValues{Category: "rechnung", Issuer: "A", Date: "2026-10-01"}, "pc:TEST")
		return err
	}
	all := func(why, code, text string) {
		for name, do := range s.moves(t) {
			s.refuses(t, name+", "+why, code, text, do)
		}
	}
	mode := s.cfg.Policy.Runtime.Mode
	s.do(func() { s.cfg.Policy.Runtime.Mode = config.ModeDryRun })
	all("dry run", control.CodeConflict, "dry run: nothing moves")
	s.refuses(t, "empty the trash, dry run", control.CodeConflict, "dry run: nothing is removed", empty)
	s.do(func() { s.cfg.Policy.Runtime.Mode = mode })

	s.e.setKillSwitch(true)
	all("kill switch", control.CodeKillSwitch, "kill switch present")
	s.refuses(t, "empty the trash, kill switch", control.CodeKillSwitch, "kill switch present", empty)
	s.refuses(t, "confirm, kill switch", control.CodeKillSwitch, "kill switch present", confirm)
	s.e.setKillSwitch(false)

	s.do(func() { s.halt(HaltCircuitBreaker, "test") })
	all("halted", control.CodeHalted, "halted")
	s.refuses(t, "empty the trash, halted", control.CodeHalted, "halted", empty)
	s.refuses(t, "confirm, halted", control.CodeHalted, "halted", confirm)
}

// TestMovesRefusedByFile: a file that is not the document any more is not moved (§12.7).
func TestMovesRefusedByFile(t *testing.T) {
	s := newShelf(t)
	place := func(root, fileID string) string {
		return filepath.Join(s.e.root, root, filepath.FromSlash(s.queryStr(t, `SELECT rel_path FROM files WHERE file_id = ?`, fileID)))
	}
	files := map[string]string{"approve": place("review", s.open.fileID), "delete": place("review", s.open.fileID),
		"undo": place("archive", s.archived.fileID), "restore": place("review/"+executor.TrashDir, s.trashed.fileID)}
	const gone, changed = "no longer where the index has it", "the file changed"
	for why, c := range map[string]struct {
		text     string
		do, undo func(p string) error
	}{
		"moved away": {gone, func(p string) error { return os.Rename(p, p+".away") }, func(p string) error { return os.Rename(p+".away", p) }},
		"a folder": {gone, func(p string) error { return errors.Join(os.Rename(p, p+".away"), os.Mkdir(p, 0o750)) },
			func(p string) error { return errors.Join(os.Remove(p), os.Rename(p+".away", p)) }},
		"a second link": {gone, func(p string) error { return os.Link(p, p+".link") }, func(p string) error { return os.Remove(p + ".link") }},
		"other content": {changed, func(p string) error { return errors.Join(os.Rename(p, p+".away"), os.WriteFile(p, []byte("x"), 0o640)) },
			func(p string) error { return errors.Join(os.Remove(p), os.Rename(p+".away", p)) }},
	} {
		for name, do := range s.moves(t) {
			must(t, c.do(files[name]))
			s.refuses(t, name+", "+why, control.CodeConflict, c.text, do)
			must(t, c.undo(files[name]))
		}
	}
	for name, do := range s.moves(t) {
		if name == "delete" { // the document was approved or not, in any order
			continue
		}
		if err := do(); err != nil {
			t.Errorf("%s: refused although everything is as before: %v", name, err)
		}
	}
}

// TestTrackedFileRefused: Confirm reads the file in the archive; what cannot be read teaches nothing.
func TestTrackedFileRefused(t *testing.T) {
	s := newShelf(t)
	p := filepath.Join(s.e.root, "archive", "Alt", "Strom.pdf")
	confirm := func() error {
		_, err := s.ConfirmFile(context.Background(), s.tracked, s.seqOf(t, s.tracked), ConfirmValues{Category: "rechnung", Issuer: "A", Date: "2026-10-01"}, "pc:TEST")
		return err
	}
	must(t, os.Rename(p, p+".away"))
	s.refuses(t, "moved away", control.CodeConflict, "no longer where the index has it", confirm)
	must(t, os.WriteFile(p, []byte("%PDF-other"), 0o640))
	s.refuses(t, "other content", control.CodeConflict, "the file changed", confirm)
	must(t, errors.Join(os.Remove(p), os.Rename(p+".away", p)))
	size := s.cfg.Policy.Runtime.MaxFileSizeMB
	s.do(func() { s.cfg.Policy.Runtime.MaxFileSizeMB = 0 })
	s.refuses(t, "too large", control.CodeConflict, "cannot be read as a document", confirm)
	s.do(func() { s.cfg.Policy.Runtime.MaxFileSizeMB = size })
	if err := confirm(); err != nil {
		t.Errorf("refused although everything is as before: %v", err)
	}
}

// TestDocumentNotShown: the interface gets a document only from its place and as it was.
func TestDocumentNotShown(t *testing.T) {
	s := newShelf(t)
	ctx := context.Background()
	for id, want := range map[string]string{s.open.fileID: "open.pdf", s.trashed.fileID: "trashed.pdf", s.tracked: "Strom.pdf"} {
		f, name, err := s.OpenDocument(id)
		if err != nil || name != want {
			t.Errorf("%s: %q %v", want, name, err)
			continue
		}
		if b, err := io.ReadAll(f); err != nil || len(b) < 100 {
			t.Errorf("%s: %d bytes, %v", want, len(b), err)
		}
		f.Close()
	}
	set := func(col, value string) {
		s.do(func() {
			if _, err := s.ix.DB().Exec(`UPDATE files SET `+col+` = ? WHERE file_id = ?`, value, s.tracked); err != nil {
				t.Error(err)
			}
		})
	}
	for _, c := range []struct{ name, col, value, was string }{
		{"no such place", "root", "nowhere", "archive_root"}, {"a path that leaves", "rel_path", "../inbox/x.pdf", "Alt/Strom.pdf"},
		{"a missing folder", "rel_path", "Neu/Strom.pdf", "Alt/Strom.pdf"},
	} {
		set(c.col, c.value)
		if f, _, err := s.OpenDocument(s.tracked); !errors.Is(err, ErrNoDocument) || f != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if _, err := s.Preview(ctx, s.tracked, 1); !errors.Is(err, ErrNoDocument) {
			t.Errorf("preview, %s: %v", c.name, err)
		}
		set(c.col, c.was)
	}

	// Pages: only those there are, rendered once; a folder for them that cannot be made is an error of its own.
	must(t, os.WriteFile(filepath.Join(s.e.root, "state", "cache", "preview"), nil, 0o600))
	if _, err := s.Preview(ctx, s.tracked, 1); err == nil || errors.Is(err, ErrNoDocument) {
		t.Errorf("no folder for the pages: %v", err)
	}
	must(t, os.Remove(filepath.Join(s.e.root, "state", "cache", "preview")))
	if _, err := s.Preview(ctx, s.tracked, 2); !errors.Is(err, ErrNoDocument) {
		t.Errorf("page 2 of 1: %v", err)
	}
	if b, err := s.Preview(ctx, s.tracked, 1); err != nil || len(b) < 100 {
		t.Errorf("page 1: %d bytes, %v", len(b), err)
	}
	size := s.cfg.Policy.Runtime.MaxFileSizeMB
	s.do(func() { s.cfg.Policy.Runtime.MaxFileSizeMB = 0 })
	if _, err := s.Preview(ctx, s.open.fileID, 1); !errors.Is(err, ErrNoDocument) {
		t.Errorf("too large: %v", err)
	}
	s.do(func() { s.cfg.Policy.Runtime.MaxFileSizeMB = size })
	tmp := filepath.Join(s.e.root, "state", "tmp")
	must(t, os.Rename(tmp, tmp+".away"))
	if _, err := s.Preview(ctx, s.open.fileID, 1); err == nil || errors.Is(err, ErrNoDocument) {
		t.Errorf("no temporary folder: %v", err)
	}
	must(t, os.Rename(tmp+".away", tmp))
	if _, err := s.Preview(ctx, s.open.fileID, 1); err != nil {
		t.Errorf("after all that: %v", err)
	}
}
