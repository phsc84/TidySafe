package pipeline

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/naming"
)

// Small rules that the tests of whole runs pass by.

// TestExecutorKnowsTheArchiveFolders: the executor itself refuses a move into another folder (C41).
func TestExecutorKnowsTheArchiveFolders(t *testing.T) {
	d := newEnv(t).start()
	d.do(func() {
		if d.run.exec.InArchive == nil {
			t.Error("the executor doesn't know the folders of the archive")
		}
	})
}

// TestLearnedFolderOutsideTheArchive: a folder the archive isn't limited to teaches nothing, the name still does.
func TestLearnedFolderOutsideTheArchive(t *testing.T) {
	d := newEnv(t).start()
	p := *d.cfg.Policy
	date, err := dates.Parse("2026-10-01")
	must(t, err)
	params := naming.Params{Category: "rechnung", Issuer: "Stromwerk", Date: date, Ext: "pdf"}
	for _, folders := range [][]string{nil, {"Rechnungen"}} {
		p.Paths.ArchiveFolders = folders
		got := withScheme(&p, params, "Wohnung/{year}", "{date}_Strom")
		want := map[bool]string{true: "Wohnung/{year}", false: "Rechnungen/{year}"}[folders == nil]
		if got.DirTemplate != want || got.NameTemplate != "{date}_Strom" {
			t.Errorf("%v: %q %q", folders, got.DirTemplate, got.NameTemplate)
		}
	}
}

// TestNameScheme: a name that follows its template teaches nothing.
func TestNameScheme(t *testing.T) {
	d := paymentsEnv(t)
	date, err := dates.Parse("2026-10-01")
	must(t, err)
	d.do(func() {
		for _, c := range []struct{ base, category, issuer, want string }{
			{"2026-10-01_Stadt_Steuerdokument", "steuern", "Stadt", ""},
			{"Stromwerk_2026-10-01_Hausbank", "rechnung", "Stromwerk", ""},
			{"2026-10-01 Strom", "rechnung", "Stromwerk", "{date} Strom"},
			{"2026-10-01 Strom", "steuern", "Stromwerk", "{date} Strom"},
			{"a/b", "steuern", "Stromwerk", ""},
		} {
			if got := d.nameScheme(c.base, c.category, c.issuer, date, ""); got != c.want {
				t.Errorf("%s: %q, want %q", c.base, got, c.want)
			}
		}
	})
}

// TestFolderOfTwoCategories: a folder that two categories share names neither.
func TestFolderOfTwoCategories(t *testing.T) {
	d := newEnv(t).start()
	d.do(func() {
		const rel = "Steuern/2025/2025-03-01_Stadt_Steuerdokument.pdf"
		if got := d.importTarget(rel, nil); got == nil || got.category != "steuern" {
			t.Errorf("one category: %+v", got)
		}
		p := *d.cfg.Policy
		p.Categories = maps.Clone(p.Categories)
		c := p.Categories["versicherung"]
		c.Dir = p.Categories["steuern"].Dir
		p.Categories["versicherung"] = c
		loaded := *d.cfg
		loaded.Policy = &p
		old := d.cfg
		d.cfg = &loaded
		if got := d.importTarget(rel, nil); got != nil {
			t.Errorf("two categories: %+v", got)
		}
		d.cfg = old
	})
}

// TestCheckedIdentity: only the document itself, a file of its own, is moved for the user (§12.7).
func TestCheckedIdentity(t *testing.T) {
	requireUnix(t)
	s := newShelf(t)
	root := s.d().cfg.Policy.Paths.ArchiveRoot
	p := filepath.Join(root, "x.pdf")
	must(t, os.WriteFile(p, []byte("content"), 0o640))
	sum, err := executor.FileSHA256(p)
	must(t, err)
	loc := executor.Loc{Root: executor.RootArchive, Path: "x.pdf"}
	check := func(name string, ok bool) {
		t.Helper()
		s.do(func() {
			if id, err := s.checkedIdentity(loc, sum); (err == nil) != ok || (id.Ino != 0) != ok {
				t.Errorf("%s: %+v %v", name, id, err)
			}
		})
	}
	check("the document", true)
	must(t, os.Link(p, p+".2"))
	check("a second name", false)
	must(t, os.Remove(p+".2"))
	must(t, os.Rename(p, p+".moved"))
	must(t, os.Symlink(p+".moved", p))
	check("a link", false)
	must(t, os.Remove(p))
	check("gone", false)
	must(t, os.WriteFile(p, []byte("another"), 0o640))
	check("other content", false)
}

// TestItemWhoseFileLeftReview: an open item doesn't move a file that isn't in review any more.
func TestItemWhoseFileLeftReview(t *testing.T) {
	s := newShelf(t)
	for _, set := range []string{"status = 'gone'", "status = 'review', root = 'archive_root'"} {
		var err error
		s.do(func() { _, err = s.ix.DB().Exec(`UPDATE files SET `+set+` WHERE file_id = ?`, s.open.fileID) })
		must(t, err)
		s.refuses(t, set, control.CodeConflict, "the file is not in review", func() error {
			_, err := s.resolve(t, s.open.id, ActionApprove, nil, s.version(t, s.open.id))
			return err
		})
	}
}

// TestSelfTestWhileHalted: nothing is read from the archive while TidySafe is halted.
func TestSelfTestWhileHalted(t *testing.T) {
	s := newShelf(t)
	s.do(func() {
		if _, err := s.d().evalArchive(context.Background(), control.EvalArchiveArgs{}); err != nil {
			t.Error(err)
		}
		s.halt(HaltRecoveryFailed, "test")
		if res, err := s.d().evalArchive(context.Background(), control.EvalArchiveArgs{}); err == nil || res != nil {
			t.Errorf("halted: %v %v", res, err)
		}
	})
}

// TestPreviewThatFailedOnce: a document the tools cannot render isn't tried again until the next start.
func TestPreviewThatFailedOnce(t *testing.T) {
	s := newShelf(t)
	s.do(func() {
		s.run.noPreview[s.open.fileID] = true
		if err := s.renderPreview(s.open.fileID); !errors.Is(err, ErrNoDocument) {
			t.Errorf("got %v", err)
		}
		if _, err := os.Stat(s.previewDir(s.open.fileID)); err == nil {
			t.Error("it was rendered")
		}
	})
}

// TestRunOfAnEvent: what the user does belongs to no run, also while one is under way.
func TestRunOfAnEvent(t *testing.T) {
	d := newEnv(t).start()
	d.do(func() {
		d.currentRun = "run-of-this-test"
		defer func() { d.currentRun = "" }()
		for actor, want := range map[string]string{journal.ActorDaemon: d.currentRun, journal.ActorUser: ""} {
			r, err := d.appendForExecutor(journal.Event{Actor: actor, ActorID: map[bool]string{true: "uid:501"}[want == ""], Data: event.JournalRepaired{Bytes: 1, SHA256: strings.Repeat("0", 64)}})
			if err != nil || (r.RunID == nil) != (want == "") || r.RunID != nil && *r.RunID != want {
				t.Errorf("%s: run %v, %v", actor, r.RunID, err)
			}
		}
	})
}

// TestGroundedDate: a date of the model counts only when it is one, allowed, and in the document.
func TestGroundedDate(t *testing.T) {
	d := newEnv(t).start()
	today, err := dates.Parse("2026-12-24")
	must(t, err)
	w := dates.Window{Today: today, PastYears: 26, FutureDays: 10}
	const text = "Stromwerk Rechnung vom 01.10.2026, gegründet am 05.05.1890"
	for day, want := range map[string]bool{"2026-10-01": true, "1890-05-05": false, "2026-10-02": false, "gestern": false} {
		out, checks, all := GroundLLM(d.cfg.Policy, text, llm.Output{Category: "rechnung", Issuer: "Stromwerk", DocumentDate: day}, w)
		if checks["date"] != want || all != want || (out.Date != nil) != want {
			t.Errorf("%s: %v %v %v", day, checks, all, out.Date)
		}
	}
}
