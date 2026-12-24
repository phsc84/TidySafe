package executor

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/journal"
)

var errDisk = errors.New("injected: the disk is full")

// copies are the places of the documents with the content, relative to the installation.
func (e *env) copies(content string) (found []string) {
	e.t.Helper()
	filepath.WalkDir(e.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			e.t.Error(err)
			return nil
		}
		if d.Type().IsRegular() && filepath.Ext(p) == ".pdf" {
			if b, _ := os.ReadFile(p); string(b) == content {
				rel, _ := filepath.Rel(e.root, p)
				found = append(found, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	return found
}

// TestEveryStepCanFail: in every operation, every record of the journal and every sync of a folder can
// fail. The error is reported, the document is there exactly once and unchanged, and after the recovery
// the same operation works or has taken place (I2, I7, §12.5).
func TestEveryStepCanFail(t *testing.T) {
	const content = "%PDF-1.4 the only copy"
	for _, op := range []string{OpFile, OpToReview, OpToDuplicates, OpResolve, OpUndo, OpDelete, OpReturn, OpRestore} {
		t.Run(op, func(t *testing.T) {
			for fail := 1; ; fail++ {
				e := newEnv(t)
				os.Mkdir(e.roots[RootTrash], 0o750)
				if op == OpDelete || op == OpReturn {
					os.Remove(e.roots[RootTrash]) // made with the first document
				}
				src, id, fid := e.put(allowed[op][0], "scan.pdf", content)
				req := MoveRequest{Op: op, FileID: fid, Src: src, Expect: id, Names: []string{"new.pdf", "new_2.pdf"}, Mode: "live", Actor: journal.ActorDaemon}
				if allowed[op][1] == RootArchive {
					req.DstDir = "Rechnungen/2026"
				}
				left := fail
				step := func() error {
					if left--; left == 0 {
						return errDisk
					}
					return nil
				}
				sync := e.x.SyncDir
				e.x.Append = func(ev journal.Event) (journal.Record, error) {
					if err := step(); err != nil {
						return journal.Record{}, err
					}
					return e.j.Append(ev)
				}
				e.x.SyncDir = func(dir string) error {
					if err := step(); err != nil {
						return err
					}
					return sync(dir)
				}
				res, err := e.x.Move(req)
				if left > 0 {
					if err != nil || res.Status != StatusOK || fail < 5 {
						t.Fatalf("%d steps: %+v %v", fail-1, res, err)
					}
					return
				}
				if !errors.Is(err, errDisk) || res != (MoveResult{}) {
					t.Fatalf("step %d failed, but the answer is %+v, %v", fail, res, err)
				}
				if c := e.copies(content); len(c) != 1 {
					t.Fatalf("step %d failed: the document is at %v", fail, c)
				}

				// The daemon halts and starts again.
				e.x.Append, e.x.SyncDir = e.j.Append, sync
				pending, err := PendingIntents(e.events())
				if err != nil || (e.x.Unfinished() != 0) != (len(pending) == 1) {
					t.Fatalf("step %d: unfinished %d, pending %d, %v", fail, e.x.Unfinished(), len(pending), err)
				}
				rec, err := e.x.Recover(pending)
				if err != nil {
					t.Fatalf("step %d: recovery: %v", fail, err)
				}
				if len(rec) == 1 && rec[0].Status == StatusRecoveredOK {
					if !strings.HasSuffix(e.copies(content)[0], "new.pdf") {
						t.Errorf("step %d: recorded as moved, but at %v", fail, e.copies(content))
					}
					continue
				}
				if res, err := e.x.Move(req); err != nil || res.Status != StatusOK {
					t.Errorf("step %d: again: %+v %v", fail, res, err)
				}
			}
		})
	}
}

// TestPurgeSteps: the same for the removal from the trash.
func TestPurgeSteps(t *testing.T) {
	for fail := 1; fail <= 2; fail++ {
		e := newEnv(t)
		os.Mkdir(e.roots[RootTrash], 0o750)
		_, _, fid := e.put(RootTrash, "a.pdf", "doc")
		n := 0
		e.x.Append = func(ev journal.Event) (journal.Record, error) {
			if n++; n == fail {
				return journal.Record{}, errDisk
			}
			return e.j.Append(ev)
		}
		if res, err := e.x.Purge(fid, "a.pdf", journal.ActorDaemon, ""); !errors.Is(err, errDisk) {
			t.Fatalf("step %d: %+v %v", fail, res, err)
		}
		if there := len(e.copies("doc")) == 1; there != (fail == 1) { // nothing is removed before it is journaled
			t.Errorf("step %d: still there: %v", fail, there)
		}
		if (e.x.Unfinished() != 0) != (fail == 2) {
			t.Errorf("step %d: unfinished %d", fail, e.x.Unfinished())
		}
	}

	e := newEnv(t)
	if res, err := e.x.Purge("", "../a.pdf", journal.ActorDaemon, ""); err == nil {
		t.Errorf("a path instead of a name: %+v", res)
	}
	os.WriteFile(e.roots[RootTrash], nil, 0o600) // no folder
	if res, err := e.x.Purge("", "a.pdf", journal.ActorDaemon, ""); err != nil || res.Status != StatusRejected || res.Reason != ReasonActionFailed {
		t.Errorf("the trash is a file: %+v %v", res, err)
	}
	os.Remove(e.roots[RootTrash])
	os.Mkdir(e.roots[RootTrash], 0o750)
	_, _, fid := e.put(RootTrash, "a.pdf", "doc")
	os.Chmod(e.roots[RootTrash], 0o550)
	defer os.Chmod(e.roots[RootTrash], 0o750)
	res, err := e.x.Purge(fid, "a.pdf", journal.ActorUser, "ui:admin")
	last := e.events()[len(e.events())-1]
	if err != nil || res.Status != StatusFailed || len(e.copies("doc")) != 1 || last.Data["status"] != StatusFailed || e.x.Unfinished() != 0 {
		t.Errorf("the trash is read-only: %+v %v, %v", res, err, last.Data)
	}
}

// TestSomebodyIsFaster: between the look into the folder and the rename, somebody puts a file at the target.
func TestSomebodyIsFaster(t *testing.T) {
	for _, c := range []struct {
		times  int // how often somebody is faster
		status string
		reason string
		name   string
	}{{1, StatusOK, "", "b.pdf"}, {2, StatusOK, "", "c.pdf"}, {3, StatusFailed, ReasonActionFailed, ""}} {
		e := newEnv(t)
		src, id, fid := e.put(RootInbox, "scan.pdf", "mine")
		left := c.times
		e.x.Append = func(ev journal.Event) (journal.Record, error) {
			rec, err := e.j.Append(ev)
			if rec.Event == "action_intent" && left > 0 {
				left--
				dst := rec.Data["dst"].(map[string]any)["path"].(string)
				e.put(RootArchive, dst, "of somebody else")
			}
			return rec, err
		}
		res, err := e.x.Move(MoveRequest{Op: OpFile, FileID: fid, Src: src, Expect: id, Names: []string{"a.pdf", "b.pdf", "c.pdf", "d.pdf"}, Mode: "live"})
		if err != nil || res.Status != c.status || res.Reason != c.reason || res.Dst.Path != c.name {
			t.Errorf("%d times: %+v %v", c.times, res, err)
		}
		if n := len(e.copies("of somebody else")); n != c.times {
			t.Errorf("%d of %d files of somebody else are left", n, c.times)
		}
		if n := len(e.copies("mine")); n != 1 {
			t.Errorf("the document is there %d times", n)
		}
		if pending, _ := PendingIntents(e.events()); len(pending) != 0 {
			t.Errorf("%d intents without a result", len(pending))
		}
	}
}

// TestFailsDuringTheMove: something changes after the intent was journaled.
func TestFailsDuringTheMove(t *testing.T) {
	during := func(e *env, do func()) {
		e.x.Append = func(ev journal.Event) (journal.Record, error) {
			rec, err := e.j.Append(ev)
			if rec.Event == "action_intent" {
				do()
			}
			return rec, err
		}
	}
	e := newEnv(t)
	src, id, fid := e.put(RootInbox, "scan.pdf", "doc")
	during(e, func() { os.Remove(filepath.Join(e.roots[RootInbox], "scan.pdf")) })
	res, err := e.x.Move(fileReq(src, id, fid, "live"))
	last := e.events()[len(e.events())-1]
	if err != nil || res.Status != StatusFailed || res.Reason != ReasonActionFailed || res.IntentSeq != last.Seq-1 {
		t.Errorf("the document is gone: %+v %v", res, err)
	}
	if f, _ := last.Data["error"].(map[string]any); f["code"] != "rename" {
		t.Errorf("result %v", last.Data)
	}

	// The result of a failed rename, of a collision and of a failed check cannot be journaled either.
	for name, do := range map[string]func(e *env){
		"rename":    func(e *env) { os.Remove(filepath.Join(e.roots[RootInbox], "scan.pdf")) },
		"collision": func(e *env) { e.put(RootArchive, "a.pdf", "x") },
		"verify": func(e *env) {
			os.WriteFile(filepath.Join(e.roots[RootInbox], "scan.pdf"), []byte("DOC"), 0o640)
		},
		"dry run": func(*env) {},
	} {
		e := newEnv(t)
		src, id, fid := e.put(RootInbox, "scan.pdf", "doc")
		n := 0
		e.x.Append = func(ev journal.Event) (journal.Record, error) {
			if n++; n == 2 {
				return journal.Record{}, errDisk
			}
			rec, err := e.j.Append(ev)
			do(e)
			return rec, err
		}
		mode := "live"
		if name == "dry run" {
			mode = "dry_run"
		}
		if res, err := e.x.Move(MoveRequest{Op: OpFile, FileID: fid, Src: src, Expect: id, Names: []string{"a.pdf", "b.pdf"}, Mode: mode}); !errors.Is(err, errDisk) || e.x.Unfinished() == 0 {
			t.Errorf("%s: %+v %v, unfinished %d", name, res, err, e.x.Unfinished())
		}
	}
}

// TestRefusedPlaces: requests that lead out of the folders, or into one that cannot be made.
func TestRefusedPlaces(t *testing.T) {
	e := newEnv(t)
	src, id, fid := e.put(RootInbox, "scan.pdf", "doc")
	req := fileReq(src, id, fid, "live")
	yes := func(Loc) bool { return true }
	for name, change := range map[string]func(r *MoveRequest){
		"no names":           func(r *MoveRequest) { r.Names = nil },
		"source outside":     func(r *MoveRequest) { r.Src.Path = "../scan.pdf" },
		"target outside":     func(r *MoveRequest) { r.DstDir = "../x"; r.Wanted = yes },
		"name leads outside": func(r *MoveRequest) { r.DstDir = ""; r.Names = []string{"../../x.pdf"} },
	} {
		r := req
		change(&r)
		if res, err := e.x.Move(r); err == nil || res != (MoveResult{}) {
			t.Errorf("%s: %+v %v", name, res, err)
		}
	}
	calls := 0
	r := req
	r.Wanted = func(Loc) bool { calls++; return calls == 1 } // the name is taken meanwhile, the next one is another place
	if res, err := e.x.Move(r); err != nil || res.Status != StatusRejected || res.Reason != ReasonNotWanted || calls != 2 {
		t.Errorf("another place than the user saw: %+v %v after %d questions", res, err, calls)
	}
	for _, root := range []string{RootArchive, RootReview} {
		os.Chmod(e.roots[root], 0o550)
	}
	defer func() {
		for _, root := range []string{RootArchive, RootReview} {
			os.Chmod(e.roots[root], 0o750)
		}
	}()
	r = req
	r.DstDir = "Neu/2026"
	if res, err := e.x.Move(r); err != nil || res.Status != StatusRejected || res.Reason != ReasonActionFailed {
		t.Errorf("the folder cannot be made: %+v %v", res, err)
	}
	os.Chmod(e.roots[RootReview], 0o750)
	w, wid, wfid := e.put(RootReview, "w.pdf", "waits")
	os.Chmod(e.roots[RootReview], 0o550)
	if res, err := e.x.Move(MoveRequest{Op: OpDelete, FileID: wfid, Src: w, Expect: wid, Names: []string{"w.pdf"}, Mode: "live"}); err != nil || res.Status != StatusRejected {
		t.Errorf("the trash cannot be made: %+v %v", res, err)
	}
	if len(e.copies("doc")) != 1 || len(e.copies("waits")) != 1 {
		t.Error("a document moved")
	}
	delete(e.x.Roots, RootInbox)
	e.x.CheckVolume = func() error { return nil }
	if _, err := e.x.Move(req); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("unknown root: %v", err)
	}
}

func TestPendingIntentsForms(t *testing.T) {
	user, id := "ui:admin", "f1"
	rec := func(seq int64, event string, data map[string]any) journal.Record {
		return journal.Record{Seq: seq, Event: event, Actor: journal.ActorUser, ActorID: &user, FileID: &id, Data: data}
	}
	got, err := PendingIntents([]journal.Record{
		rec(1, "action_intent", map[string]any{"op": OpResolve}),
		rec(2, "action_intent", map[string]any{"op": OpUndo}),
		rec(3, "action_result", map[string]any{"intent_seq": 1.0}), // read without json.Number
		rec(4, "action_result", nil),
	})
	if err != nil || len(got) != 1 || got[0].Seq != 2 || got[0].Op != OpUndo || got[0].ActorID != user || got[0].Actor != journal.ActorUser || got[0].FileID != id {
		t.Errorf("%+v, %v", got, err)
	}
	if _, err := PendingIntents([]journal.Record{rec(7, "action_intent", map[string]any{"op": 5})}); err == nil || !strings.Contains(err.Error(), "seq 7") {
		t.Errorf("a damaged intent: %v", err)
	}
}

// TestRecoverStrangeIntents: a place that does not exist holds nothing; what cannot be read is no answer.
func TestRecoverStrangeIntents(t *testing.T) {
	e := newEnv(t)
	outside := Loc{Root: "elsewhere", Path: "a.pdf"}
	in := Intent{Seq: 1}
	in.Op, in.Src, in.Dst = OpFile, outside, &outside
	if res, err := e.x.Recover([]Intent{in}); !errors.Is(err, ErrRecoveryHalt) || len(res) != 1 || res[0].Status != StatusRecoveredMissing {
		t.Errorf("unknown places: %+v %v", res, err)
	}

	src, id, fid := e.put(RootInbox, "a.pdf", "doc")
	p := filepath.Join(e.roots[RootInbox], "a.pdf")
	in = Intent{Seq: 2, FileID: fid}
	in.Op, in.Src, in.Dst, in.Expect = OpFile, src, &Loc{Root: RootArchive, Path: "a.pdf"}, identityData(id)
	in.Expect.Dev++ // mounted again: the content decides, and it cannot be read
	os.Chmod(p, 0)
	missing := in
	missing.Seq, missing.Src, missing.Dst = 1, Loc{Root: RootInbox, Path: "none.pdf"}, nil
	n := len(e.events())
	if res, err := e.x.Recover([]Intent{in}); err == nil || errors.Is(err, ErrRecoveryHalt) || len(res) != 0 || len(e.events()) != n {
		t.Errorf("unreadable: %+v %v", res, err)
	}
	if res, err := e.x.Recover([]Intent{missing, in}); !errors.Is(err, ErrRecoveryHalt) || len(res) != 1 { // the user looks into that one first
		t.Errorf("missing, then unreadable: %+v %v", res, err)
	}
	os.Chmod(p, 0o640)
	e.x.Append = func(journal.Event) (journal.Record, error) { return journal.Record{}, errDisk }
	if res, err := e.x.Recover([]Intent{in}); !errors.Is(err, errDisk) || len(res) != 0 {
		t.Errorf("the result cannot be journaled: %+v %v", res, err)
	}
}

func TestNamesWithoutRoom(t *testing.T) {
	long := errors.New("too long")
	got, err := Names(func(s string) (string, error) {
		if len(s) > 2 {
			return "", long
		}
		return "a" + s, nil
	})
	if err != nil || len(got) != 9 || got[8] != "a_9" {
		t.Errorf("%v, %v", got, err)
	}
	if got, err := Names(func(string) (string, error) { return "", long }); !errors.Is(err, long) || got != nil {
		t.Errorf("%v, %v", got, err)
	}
}

func TestProbe(t *testing.T) {
	requireDarwin(t)
	if err := Probe(t.TempDir()); err != nil {
		t.Error(err)
	}
	if err := Probe(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("a missing folder passed the probe")
	}
	if _, err := FileSHA256(t.TempDir()); err == nil {
		t.Error("a folder has a hash")
	}
}
