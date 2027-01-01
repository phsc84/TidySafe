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
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/scan"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Files that change while TidySafe works on them (§8.3, §12.7), and the parts of a run.

// entry is a file in the inbox as a scan sees it now.
func (s *shelf) entry(t *testing.T, name string) (scan.Entry, string) {
	t.Helper()
	p := filepath.Join(s.e.root, "inbox", name)
	info, err := fsx.Lstat(p)
	must(t, err)
	return scan.Entry{Name: name, Info: info}, p
}

func (s *shelf) archiveFile(t *testing.T, rel string) archiveFile {
	t.Helper()
	p := filepath.Join(s.e.root, "archive", filepath.FromSlash(rel))
	info, err := fsx.Lstat(p)
	must(t, err)
	return archiveFile{rel: rel, abs: p, info: info}
}

// quietly checks that do writes no event and changes no document.
func (s *shelf) quietly(t *testing.T, name string, do func()) {
	t.Helper()
	state, events := s.e.where(t, s.running), len(s.e.events())
	s.do(do)
	if n := len(s.e.events()); n != events || s.e.where(t, s.running) != state {
		t.Errorf("%s: %d events, or a document changed", name, n-events)
	}
}

// TestFileChangedBeforeItIsRead: the document that the scan saw is not there any more.
func TestFileChangedBeforeItIsRead(t *testing.T) {
	s := newShelf(t)
	s.e.inbox("new.pdf", docgen.TextPDF(letterText))
	e, p := s.entry(t, "new.pdf")
	change := map[string]func() error{
		"replaced": func() error { return errors.Join(os.Rename(p, p+".old"), os.WriteFile(p, []byte("%PDF-1.4 x"), 0o640)) },
		"longer":   func() error { return os.WriteFile(p, []byte("%PDF-1.4 and more"), 0o640) },
		"a folder": func() error { return errors.Join(os.Remove(p), os.Mkdir(p, 0o750)) },
		"gone":     func() error { return os.Remove(p) },
	}
	for _, name := range []string{"replaced", "longer", "a folder", "gone"} {
		must(t, change[name]())
		s.quietly(t, name, func() {
			kind, err := s.handleStable(e, p, false)
			if err == nil || kind != "" || (name == "replaced" || name == "longer") && !errors.Is(err, errChangedSinceScan) {
				t.Errorf("%s: %q %v", name, kind, err)
			}
			if got := s.escalate(e, &failure{}); got != "error" {
				t.Errorf("%s: escalated to %q", name, got)
			}
			if name == "longer" {
				e.Info.Identity.Ino = 0 // no longer what it was either way
			}
		})
	}
	if left, _ := filepath.Glob(filepath.Join(s.e.root, "state", "tmp", "*", "*")); len(left) != 0 {
		t.Errorf("working copies are left: %v", left)
	}
}

// TestCopyAndHash: a working copy of a file, or nothing.
func TestCopyAndHash(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "a.pdf")
	data := []byte("%PDF-1.7 with more than sixteen bytes")
	must(t, os.WriteFile(p, data, 0o600))
	info, err := fsx.Lstat(p)
	must(t, err)
	sum, err := executor.FileSHA256(p)
	must(t, err)
	copied := filepath.Join(dir, "src.pdf")
	for _, keep := range []bool{false, true} {
		id, ftype, err := copyAndHash(p, info, dir, keep)
		if err != nil || id != sum || ftype != "pdf" {
			t.Errorf("%v: %s %s %v", keep, id, ftype, err)
		}
		b, _ := os.ReadFile(copied)
		if string(b) != map[bool]string{true: string(data)}[keep] {
			t.Errorf("%v: the copy is %q", keep, b)
		}
	}
	if id, _, err := copyAndHash(p, info, dir, true); err == nil || id != "" { // its copy is there already
		t.Errorf("over another copy: %q %v", id, err)
	}
	if id, _, err := copyAndHash(p, info, filepath.Join(dir, "none"), true); err == nil || id != "" {
		t.Errorf("no working folder: %q %v", id, err)
	}
	other := info
	other.Identity.Size++
	if id, ftype, err := copyAndHash(p, other, dir, false); !errors.Is(err, errChangedSinceScan) || id != "" || ftype != "" {
		t.Errorf("another size: %q %v", id, err)
	}
	must(t, os.Symlink(p, p+".link"))
	if id, _, err := copyAndHash(p+".link", info, dir, false); err == nil || id != "" {
		t.Errorf("a link: %q %v", id, err)
	}
	must(t, os.WriteFile(p, []byte("short"), 0o600))
	info, err = fsx.Lstat(p)
	must(t, err)
	if id, ftype, err := copyAndHash(p, info, dir, true); err != nil || len(id) != 64 || ftype != "" {
		t.Errorf("5 bytes: %q %q %v", id, ftype, err)
	}
}

// TestImportOfChangedFile: a file of the archive that changes while it is taken in is skipped, not recorded.
func TestImportOfChangedFile(t *testing.T) {
	s := newShelf(t)
	s.e.archive("Neu/a.pdf", docgen.TextPDF(letterText))
	f := s.archiveFile(t, "Neu/a.pdf")
	take := func(name, known string, f archiveFile, want IndexArchiveResult) {
		t.Helper()
		s.quietly(t, name, func() {
			var res IndexArchiveResult
			if err := s.importFile(context.Background(), f, known, nil, "test", &res); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			if res != want {
				t.Errorf("%s: %+v, want %+v", name, res, want)
			}
		})
	}
	other := f
	other.info.Identity.Size++
	take("another size", "", other, IndexArchiveResult{Skipped: 1})
	other = f
	other.abs += ".gone"
	take("gone", "", other, IndexArchiveResult{Skipped: 1})
	take("replaced by another document", s.tracked, f, IndexArchiveResult{Skipped: 1})

	// The same document as one that waits in review is a copy; as one that is gone from there, it was moved.
	doc, err := os.ReadFile(filepath.Join(s.e.root, "review", s.queryStr(t, `SELECT rel_path FROM files WHERE file_id = ?`, s.open.fileID)))
	must(t, err)
	s.e.archive("Neu/copy.pdf", doc)
	place := filepath.Join(s.e.root, "review", s.queryStr(t, `SELECT rel_path FROM files WHERE file_id = ?`, s.open.fileID))
	must(t, os.Rename(place, place+".away"))
	take("moved", "", s.archiveFile(t, "Neu/copy.pdf"), IndexArchiveResult{Hashed: 1, Skipped: 1})
	must(t, os.Rename(place+".away", place))
	s.do(func() {
		var res IndexArchiveResult
		err := s.importFile(context.Background(), s.archiveFile(t, "Neu/copy.pdf"), "", nil, "test", &res)
		if err != nil || res.Added != 1 || res.DuplicatesFound != 1 || res.Imported != 0 {
			t.Errorf("a copy: %+v %v", res, err)
		}
	})
	if at := s.fileRow(t, s.open.fileID); at["status"] != "review" || at["root"] != "review" {
		t.Errorf("the document in review: %v", at)
	}

	// Without a working folder nothing is taken in, and that is an error.
	tmp := filepath.Join(s.e.root, "state", "tmp")
	must(t, os.Rename(tmp, tmp+".away"))
	must(t, os.WriteFile(tmp, nil, 0o600))
	s.quietly(t, "no working folder", func() {
		var res IndexArchiveResult
		if err := s.importFile(context.Background(), f, "", nil, "test", &res); err == nil || res != (IndexArchiveResult{}) {
			t.Errorf("no working folder: %+v %v", res, err)
		}
		if err := s.rekeyFile(t.Context(), archiveFile{}, strings.Repeat("0", 64), &res); err == nil {
			t.Error("no working folder: new keys")
		}
	})
	must(t, errors.Join(os.Remove(tmp), os.Rename(tmp+".away", tmp)))

	// New keys for a document whose text is lost are computed from the file, if it is still that one.
	s.quietly(t, "new keys", func() {
		var res IndexArchiveResult
		if err := s.rekeyFile(t.Context(), f, strings.Repeat("0", 64), &res); err != nil || res.Skipped != 1 || res.Rekeyed != 0 {
			t.Errorf("keys of another document: %+v %v", res, err)
		}
		other := f
		other.info.Identity.Size++
		if err := s.rekeyFile(t.Context(), other, strings.Repeat("0", 64), &res); !errors.Is(err, errChangedSinceScan) {
			t.Errorf("keys of a changed file: %v", err)
		}
	})
}

func TestTrackedElsewhere(t *testing.T) {
	s := newShelf(t)
	s.do(func() {
		for _, c := range []struct {
			name, id, root string
			elsewhere      bool
		}{{"in review", s.open.fileID, "review", true}, {"in the archive", s.archived.fileID, "archive_root", true},
			{"in the trash", s.trashed.fileID, "", false}, {"unknown", strings.Repeat("0", 64), "", false}} {
			at, elsewhere, err := s.trackedElsewhere(c.id)
			if err != nil || elsewhere != c.elsewhere || (at != nil) != (c.root != "") || at != nil && at.Root != c.root {
				t.Errorf("%s: %v %v %v", c.name, at, elsewhere, err)
			}
		}
	})
}

func TestCount(t *testing.T) {
	var c RunCounts
	for outcome, counts := range map[string]bool{"": false, decide.File: true, decide.Review: true, decide.Duplicate: true, decide.Defer: true, "error": true, "other": true} {
		if count(&c, outcome) != counts {
			t.Errorf("%q: %v", outcome, !counts)
		}
	}
	if c != (RunCounts{Filed: 1, Review: 1, Duplicate: 1, Deferred: 1, Errors: 1, Skipped: 1}) {
		t.Errorf("%+v", c)
	}
}

// TestFilesPerRun: a run ends after as many documents as the settings allow, the next one goes on.
func TestFilesPerRun(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	d.do(func() { d.cfg.Policy.Runtime.MaxFilesPerRun = 2 })
	for _, n := range []string{"a", "b", "c"} {
		e.inbox(n+".pdf", docgen.TextPDF(letterText+n))
	}
	d.runOnce(t)
	d.runOnce(t)
	e.clk.Advance(31 * time.Second)
	for i, want := range []int{2, 1, 0} {
		if r := d.runOnce(t); r.Counts.Review != want {
			t.Errorf("run %d: %+v, want %d", i+1, r.Counts, want)
		}
	}
	// A folder that cannot be read is no run.
	in := filepath.Join(e.root, "inbox")
	must(t, os.Rename(in, in+".away"))
	n := len(e.events())
	if r := d.runOnce(t); r != (RunResult{}) || len(e.events()) != n {
		t.Errorf("no inbox: %+v, %d events", r, len(e.events())-n)
	}
	must(t, os.Rename(in+".away", in))
}

// TestRetryRefused: only a blocked document can be tried again (§12.6).
func TestRetryRefused(t *testing.T) {
	s := newShelf(t)
	retry := func(id string) func() error {
		return func() error {
			_, err := s.Handle(context.Background(), control.Command{Name: "retry", Args: &control.RetryArgs{FileID: id}, Peer: control.Peer{UID: 501}})
			return err
		}
	}
	s.refuses(t, "an unknown file", control.CodeNotFound, "unknown file", retry(strings.Repeat("0", 64)))
	s.refuses(t, "a file in review", control.CodeConflict, "the file is review, not blocked", retry(s.open.fileID))
}

// TestRecentMoves: the moves of the last hour count for the limit (§12.4), those before and those of the user don't.
func TestRecentMoves(t *testing.T) {
	s := newShelf(t)
	s.do(func() {
		got, err := s.recentMoves()
		if err != nil || len(got) != 4 { // four documents went to review
			t.Errorf("%v %v", got, err)
		}
		for _, at := range got {
			if d := s.clk.Now().Sub(at); d < 0 || d > time.Hour {
				t.Errorf("a move %s ago", d)
			}
		}
	})
	s.e.clk.Advance(61 * time.Minute)
	s.do(func() {
		if got, err := s.recentMoves(); err != nil || len(got) != 0 {
			t.Errorf("an hour later: %v %v", got, err)
		}
	})
	s.e.clk.Advance(-24 * time.Hour) // the clock was ahead when they moved (C166)
	s.do(func() {
		if got, err := s.recentMoves(); err != nil || len(got) != 0 {
			t.Errorf("moves of tomorrow: %v %v", got, err)
		}
	})
}

func TestImportedIssuerText(t *testing.T) {
	s := newShelf(t)
	s.do(func() {
		for _, c := range []struct{ issuer, text, want string }{
			{"Muster-Co-AG", "Rechnung der Muster & Co. AG vom", "muster & co. ag"}, {"Muster-Co-AG", "Musterco AG", ""},
			{"--", "-- und mehr", ""}, {"", "Text", ""}, {"Ab", "Ab hier", ""}, {"Muster", "Musterwerk", ""}, {"Musterwerk", "bei Musterwerk", "musterwerk"},
		} {
			if got := s.importedIssuerText(c.issuer, c.text); got != c.want {
				t.Errorf("%q in %q: %q, want %q", c.issuer, c.text, got, c.want)
			}
		}
	})
}
