package executor

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
)

const archiveID = "00000000-0000-4000-8000-000000000001"

var t0 = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

func requireDarwin(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the executor needs macOS (renamex_np, APFS; SPEC D7); run on the Mac")
	}
}

// env is a temp installation with the four roots, the archive marker and a journal.
type env struct {
	t     *testing.T
	root  string
	roots map[string]string
	audit string
	j     *journal.Journal
	x     *Executor
	gate  string
	clk   *clock.Fake
}

func newEnv(t *testing.T) *env {
	t.Helper()
	requireDarwin(t)
	root, _ := filepath.EvalSymlinks(t.TempDir())
	return setupEnv(t, root)
}

func setupEnv(t *testing.T, root string) *env {
	t.Helper()
	e := &env{t: t, root: root, roots: map[string]string{}, audit: filepath.Join(root, "audit"), clk: clock.NewFake(t0)}
	for name, dir := range map[string]string{RootInbox: "inbox", RootReview: "review", RootDuplicates: "duplicates", RootArchive: "archive"} {
		e.roots[name] = filepath.Join(root, dir)
		os.MkdirAll(e.roots[name], 0o750)
	}
	e.roots[RootTrash] = filepath.Join(e.roots[RootReview], TrashDir) // made with the first document
	os.WriteFile(filepath.Join(e.roots[RootArchive], fsx.MarkerName), []byte(archiveID+"\n"), 0o640)
	j, _, err := journal.Open(e.audit, e.clk)
	if err != nil {
		t.Fatal(err)
	}
	e.j = j
	t.Cleanup(func() { e.j.Close() })
	e.x = New(e.roots, archiveID, 1, 60, j.Append, func() string { return e.gate }, e.clk)
	return e
}

// put writes a file into a root and returns its location, identity and file_id.
func (e *env) put(root, name, content string) (Loc, fsx.Identity, string) {
	e.t.Helper()
	p := filepath.Join(e.roots[root], name)
	if err := os.WriteFile(p, []byte(content), 0o640); err != nil {
		e.t.Fatal(err)
	}
	info, err := fsx.Lstat(p)
	if err != nil {
		e.t.Fatal(err)
	}
	sum, _ := FileSHA256(p)
	return Loc{Root: root, Path: name}, info.Identity, sum
}

func (e *env) events() []journal.Record {
	e.t.Helper()
	var out []journal.Record
	journal.Replay(e.audit, 0, func(r journal.Record) error { out = append(out, r); return nil })
	return out
}

func names(recs []journal.Record) string {
	var s []string
	for _, r := range recs {
		s = append(s, r.Event)
	}
	return strings.Join(s, ",")
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func fileReq(src Loc, id fsx.Identity, fileID, mode string) MoveRequest {
	return MoveRequest{Op: OpFile, FileID: fileID, Src: src, Expect: id, DstDir: "Rechnungen/2026",
		Names: []string{"2026-11-03_Muster_Rechnung.pdf", "2026-11-03_Muster_Rechnung_2.pdf"}, Mode: mode}
}

func TestMoveLive(t *testing.T) {
	e := newEnv(t)
	src, id, fid := e.put(RootInbox, "scan.pdf", "%PDF-1.4 invoice")
	res, err := e.x.Move(fileReq(src, id, fid, "live"))
	if err != nil || res.Status != StatusOK || res.Dst.Path != "Rechnungen/2026/2026-11-03_Muster_Rechnung.pdf" {
		t.Fatalf("%+v %v", res, err)
	}
	dst := filepath.Join(e.roots[RootArchive], "Rechnungen", "2026", "2026-11-03_Muster_Rechnung.pdf")
	if exists(filepath.Join(e.roots[RootInbox], "scan.pdf")) || !exists(dst) {
		t.Error("not moved")
	}
	if got, _ := os.ReadFile(dst); string(got) != "%PDF-1.4 invoice" {
		t.Error("content changed (I2)")
	}
	// I7: the intent precedes the move's result, mkdirs are logged.
	if got := names(e.events()); got != "mkdir,mkdir,action_intent,action_result" {
		t.Errorf("events = %s", got)
	}
	r := e.events()[3]
	if r.Data["status"] != StatusOK || r.Data["rehash_ok"] != true {
		t.Errorf("result: %v", r.Data)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	e := newEnv(t)
	src, id, fid := e.put(RootInbox, "scan.pdf", "dry")
	res, err := e.x.Move(fileReq(src, id, fid, "dry_run"))
	if err != nil || res.Status != StatusDryRun || res.Dst.Path != "Rechnungen/2026/2026-11-03_Muster_Rechnung.pdf" {
		t.Fatalf("%+v %v", res, err)
	}
	if !exists(filepath.Join(e.roots[RootInbox], "scan.pdf")) || exists(filepath.Join(e.roots[RootArchive], "Rechnungen")) {
		t.Error("dry run moved a file or created a folder")
	}
	if got := names(e.events()); got != "action_intent,action_result" || e.events()[1].Data["status"] != StatusDryRun {
		t.Errorf("events = %s", got)
	}
}

func TestPreconditionsWriteNothing(t *testing.T) {
	e := newEnv(t)
	src, id, fid := e.put(RootInbox, "scan.pdf", "x")
	check := func(name, want string) {
		t.Helper()
		res, err := e.x.Move(fileReq(src, id, fid, "live"))
		if err != nil || res.Status != StatusDeferred || res.Reason != want {
			t.Errorf("%s: %+v %v, want deferred/%s", name, res, err, want)
		}
	}
	e.gate = ReasonHalted
	check("halted", ReasonHalted)
	e.gate = ReasonKillSwitch
	check("kill switch", ReasonKillSwitch)
	e.gate = ""
	e.x.FreeMB = func() (uint64, error) { return 0, nil }
	check("disk", ReasonDiskLow)
	e.x.FreeMB = func() (uint64, error) { return 0, errors.New("statfs: no such file or directory") }
	check("free space unreadable: a missing volume, not a full disk (C101)", ReasonArchiveUnavailable)
	e.x.FreeMB = func() (uint64, error) { return 100000, nil }
	os.WriteFile(filepath.Join(e.roots[RootArchive], fsx.MarkerName), []byte("other"), 0o640)
	check("marker", ReasonArchiveUnavailable)
	if len(e.events()) != 0 {
		t.Errorf("a refused precondition wrote %s", names(e.events()))
	}
	if !exists(filepath.Join(e.roots[RootInbox], "scan.pdf")) {
		t.Error("file moved")
	}
}

func TestRateLimit(t *testing.T) {
	e := newEnv(t)
	e.x.Rate = NewRateLimiter(1)
	a, ida, fa := e.put(RootInbox, "a.pdf", "a")
	b, idb, fb := e.put(RootInbox, "b.pdf", "b")
	if res, _ := e.x.Move(fileReq(a, ida, fa, "live")); res.Status != StatusOK {
		t.Fatalf("first: %+v", res)
	}
	if res, _ := e.x.Move(fileReq(b, idb, fb, "dry_run")); res.Status != StatusDryRun {
		t.Errorf("dry run is not rate-limited: %+v", res)
	}
	if res, _ := e.x.Move(fileReq(b, idb, fb, "live")); res.Status != StatusDeferred || res.Reason != ReasonRateLimited {
		t.Errorf("second in the hour: %+v", res)
	}
	e.clk.Advance(61 * time.Minute)
	if res, _ := e.x.Move(fileReq(b, idb, fb, "live")); res.Status != StatusOK {
		t.Errorf("after an hour: %+v", res)
	}
}

func TestSourceCheck(t *testing.T) {
	e := newEnv(t)
	src, id, fid := e.put(RootInbox, "scan.pdf", "old")
	os.WriteFile(filepath.Join(e.roots[RootInbox], "scan.pdf"), []byte("new content"), 0o640)
	if res, _ := e.x.Move(fileReq(src, id, fid, "live")); res.Status != StatusRejected || res.Reason != ReasonContentChanged {
		t.Errorf("changed inbox file: %+v", res)
	}
	src, id, fid = e.put(RootInbox, "linked.pdf", "x")
	os.Link(filepath.Join(e.roots[RootInbox], "linked.pdf"), filepath.Join(e.root, "other-link"))
	if res, _ := e.x.Move(fileReq(src, id, fid, "live")); res.Status != StatusRejected {
		t.Errorf("hard-linked file: %+v (I3)", res)
	}
	rsrc, rid, rfid := e.put(RootReview, "rv.pdf", "r")
	rid.Size++
	req := MoveRequest{Op: OpResolve, FileID: rfid, Src: rsrc, Expect: rid, DstDir: "R", Names: []string{"x.pdf"}, Mode: "live", Actor: journal.ActorUser, ActorID: "ui:admin"}
	if res, _ := e.x.Move(req); res.Status != StatusRejected || res.Reason != ReasonActionFailed {
		t.Errorf("user op with a changed file: %+v", res)
	}
	if len(e.events()) != 0 {
		t.Errorf("rejected moves wrote %s", names(e.events()))
	}
}

// TestClosedActionSet: only the five ops with their roots exist (I1).
func TestClosedActionSet(t *testing.T) {
	e := newEnv(t)
	src, id, fid := e.put(RootReview, "x.pdf", "x")
	for _, req := range []MoveRequest{
		{Op: OpFile, Src: src},                    // file must come from the inbox
		{Op: "delete", Src: Loc{Root: RootInbox}}, // no such op
		{Op: OpUndo, Src: Loc{Root: RootInbox}},   // undo comes from the archive
		{Op: OpToDuplicates, Src: Loc{Root: RootArchive}},
	} {
		req.Expect, req.FileID, req.Names, req.Mode = id, fid, []string{"y.pdf"}, "live"
		if _, err := e.x.Move(req); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("%s from %s: %v, want ErrNotAllowed", req.Op, req.Src.Root, err)
		}
	}
	if _, err := e.x.Move(MoveRequest{Op: OpResolve, Src: Loc{Root: RootReview, Path: "../inbox/x.pdf"}, Names: []string{"y.pdf"}, Expect: id}); err == nil {
		t.Error("a path leaving its root was accepted (I3)")
	}
}

func TestCollisionsNeverOverwrite(t *testing.T) {
	e := newEnv(t)
	os.MkdirAll(filepath.Join(e.roots[RootArchive], "Rechnungen", "2026"), 0o750)
	existing := filepath.Join(e.roots[RootArchive], "Rechnungen", "2026", "2026-11-03_MUSTER_Rechnung.PDF") // differs only in case
	os.WriteFile(existing, []byte("keep me"), 0o640)
	src, id, fid := e.put(RootInbox, "scan.pdf", "new")
	res, err := e.x.Move(fileReq(src, id, fid, "live"))
	if err != nil || res.Status != StatusOK || !strings.HasSuffix(res.Dst.Path, "_Rechnung_2.pdf") {
		t.Fatalf("%+v %v", res, err)
	}
	if b, _ := os.ReadFile(existing); string(b) != "keep me" {
		t.Error("existing file overwritten (I2)")
	}
	src2, id2, fid2 := e.put(RootInbox, "scan2.pdf", "third")
	if res, _ := e.x.Move(fileReq(src2, id2, fid2, "live")); res.Status != StatusFailed || res.Reason != ReasonNameExhausted {
		t.Errorf("all names taken: %+v", res)
	}
	if !exists(filepath.Join(e.roots[RootInbox], "scan2.pdf")) {
		t.Error("file moved although no name was free")
	}
}

// TestIdenticalFileAtTarget: §11 "same key and identical hash → duplicate flow", also when the
// identical file holds a later candidate; nothing is written and nothing moves.
func TestIdenticalFileAtTarget(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.roots[RootArchive], "Rechnungen", "2026")
	os.MkdirAll(dir, 0o750)
	os.WriteFile(filepath.Join(dir, "2026-11-03_Muster_Rechnung.pdf"), []byte("other"), 0o640)
	os.WriteFile(filepath.Join(dir, "2026-11-03_MUSTER_Rechnung_2.PDF"), []byte("same"), 0o640)
	src, id, fid := e.put(RootInbox, "scan.pdf", "same")
	for _, mode := range []string{"dry_run", "live"} {
		res, err := e.x.Move(fileReq(src, id, fid, mode))
		if err != nil || res.Status != StatusDuplicate {
			t.Errorf("%s: %+v %v, want duplicate", mode, res, err)
		}
	}
	if len(e.events()) != 0 || !exists(filepath.Join(e.roots[RootInbox], "scan.pdf")) {
		t.Errorf("duplicate flow wrote %s or moved the file", names(e.events()))
	}
	// Into review/ and duplicates/ the names carry the file_id: no content check there.
	os.WriteFile(filepath.Join(e.roots[RootReview], "r.pdf"), []byte("same"), 0o640)
	req := MoveRequest{Op: OpToReview, FileID: fid, Src: src, Expect: id, Names: []string{"r.pdf", "r_2.pdf"}, Mode: "live"}
	if res, err := e.x.Move(req); err != nil || res.Status != StatusOK || res.Dst.Path != "r_2.pdf" {
		t.Errorf("to_review: %+v %v", res, err)
	}
}

func TestPrecheck(t *testing.T) {
	e := newEnv(t)
	e.x.Rate = NewRateLimiter(1)
	e.x.Rate.Record(e.clk.Now())
	for _, tc := range []struct{ op, mode, want string }{
		{OpFile, "live", ReasonRateLimited},
		{OpToReview, "supervised", ReasonRateLimited},
		{OpFile, "dry_run", ""}, // dry runs are not rate-limited
		{OpResolve, "live", ""}, // user ops are not rate-limited
	} {
		if got := e.x.Precheck(tc.op, tc.mode); got != tc.want {
			t.Errorf("%s/%s: %q, want %q", tc.op, tc.mode, got, tc.want)
		}
	}
	e.gate = ReasonHalted
	if got := e.x.Precheck(OpFile, "dry_run"); got != ReasonHalted {
		t.Errorf("halted: %q", got)
	}
}

func TestVerifyFailure(t *testing.T) {
	e := newEnv(t)
	src, id, _ := e.put(RootInbox, "scan.pdf", "content")
	res, err := e.x.Move(fileReq(src, id, strings.Repeat("0", 64), "live")) // wrong file_id
	if !errors.Is(err, ErrVerify) || res.Status != StatusFailed {
		t.Fatalf("%+v %v", res, err)
	}
	last := e.events()[len(e.events())-1]
	if last.Event != "action_result" || last.Data["status"] != StatusFailed {
		t.Errorf("last event %s %v", last.Event, last.Data)
	}
	if !exists(filepath.Join(e.roots[RootArchive], filepath.FromSlash(res.Dst.Path))) {
		t.Error("the file must stay where it is for inspection")
	}
}

func TestRecover(t *testing.T) {
	e := newEnv(t)
	intent := func(name string, srcRoot, dstRoot string) (Loc, Loc, fsx.Identity, string) {
		src, id, fid := e.put(srcRoot, name, "doc "+name)
		dst := Loc{Root: dstRoot, Path: name}
		e.j.Append(journal.Event{Event: "action_intent", Actor: "daemon", FileID: fid,
			Data: map[string]any{"op": OpFile, "src": src, "dst": dst, "mode": "live", "expect": identityData(id)}})
		return src, dst, id, fid
	}
	move := func(a, b Loc) {
		pa, _ := e.x.abs(a)
		pb, _ := e.x.abs(b)
		os.Rename(pa, pb)
	}
	// ok: moved, result missing
	s1, d1, _, _ := intent("ok.pdf", RootInbox, RootArchive)
	move(s1, d1)
	// not moved
	intent("stay.pdf", RootInbox, RootArchive)
	// conflict: the file is in both places
	s3, d3, _, _ := intent("both.pdf", RootInbox, RootArchive)
	p3, _ := e.x.abs(s3)
	q3, _ := e.x.abs(d3)
	b, _ := os.ReadFile(p3)
	os.WriteFile(q3, b, 0o640)
	// missing: neither
	s4, _, _, _ := intent("gone.pdf", RootInbox, RootArchive)
	p4, _ := e.x.abs(s4)
	os.Remove(p4)
	// a finished intent is not pending
	s5, id5, f5 := e.put(RootInbox, "done.pdf", "done")
	e.x.Move(fileReq(s5, id5, f5, "dry_run"))

	pending, err := PendingIntents(e.events())
	if err != nil || len(pending) != 4 {
		t.Fatalf("pending = %d, %v", len(pending), err)
	}
	res, err := e.x.Recover(pending)
	if !errors.Is(err, ErrRecoveryHalt) || !strings.Contains(err.Error(), StatusRecoveredConflict) {
		t.Errorf("err = %v, want halt with the first halting status", err)
	}
	var got []string
	for _, r := range res {
		got = append(got, r.Status)
	}
	if strings.Join(got, ",") != "recovered_ok,recovered_not_moved,recovered_conflict,recovered_missing" {
		t.Errorf("statuses = %v", got)
	}
	if again, _ := PendingIntents(e.events()); len(again) != 0 {
		t.Errorf("still pending after recovery: %d", len(again))
	}
}

// The device number changes when the disk is mounted again, e.g. after a power failure in the middle
// of a move (§12.5, §12.7): a file that is still in its place is no reason to halt (C120).
func TestRecoverAfterRemount(t *testing.T) {
	e := newEnv(t)
	for name, content := range map[string]string{"stay.pdf": "doc", "other.pdf": "xyz"} {
		src, id, fid := e.put(RootInbox, name, "doc")
		id.Dev++
		e.j.Append(journal.Event{Event: "action_intent", Actor: "daemon", FileID: fid,
			Data: map[string]any{"op": OpFile, "src": src, "dst": Loc{Root: RootArchive, Path: name}, "mode": "live", "expect": identityData(id)}})
		p, _ := e.x.abs(src)
		os.WriteFile(p, []byte(content), 0o640)
	}
	pending, err := PendingIntents(e.events())
	if err != nil || len(pending) != 2 {
		t.Fatalf("pending = %d, %v", len(pending), err)
	}
	res, _ := e.x.Recover(pending)
	for _, r := range res {
		want := StatusRecoveredNotMoved
		if r.Intent.Src.Path == "other.pdf" { // other content of the same size: not the file of the intent
			want = StatusRecoveredMissing
		}
		if r.Status != want {
			t.Errorf("%s: %s, want %s", r.Intent.Src.Path, r.Status, want)
		}
	}
}

func TestNames(t *testing.T) {
	ns, err := Names(func(s string) (string, error) { return "a" + s + ".pdf", nil })
	if err != nil || len(ns) != 99 || ns[0] != "a.pdf" || ns[1] != "a_2.pdf" || ns[98] != "a_99.pdf" {
		t.Errorf("%v %v", ns[:3], err)
	}
	r := NewRateLimiter(2)
	r.Seed([]time.Time{t0.Add(-59 * time.Minute), t0.Add(-70 * time.Minute)})
	if !r.Allow(t0) {
		t.Error("one move in the last hour, limit 2")
	}
	r.Record(t0)
	if r.Allow(t0) {
		t.Error("limit reached")
	}
	if r = NewRateLimiter(1); !r.Allow(t0) {
		t.Error("none so far")
	}
	r.Record(t0)
	if back := t0.Add(-24 * time.Hour); r.Allow(back) || r.Allow(back.Add(59*time.Minute)) || !r.Allow(back.Add(time.Hour)) {
		t.Error("the clock was set back: the move has to count for an hour from then on (C166)")
	}
}

func TestDestinationOutsideArchiveFolders(t *testing.T) {
	e := newEnv(t)
	e.x.CheckVolume = func() error { return nil }
	e.x.InArchive = func(dir string) bool { return dir == "Bank" }
	src, id, fid := e.put(RootInbox, "a.pdf", "x")
	req := MoveRequest{Op: OpFile, FileID: fid, Src: src, Expect: id, DstDir: "Privat", Names: []string{"a.pdf"}, Mode: "live"}
	if r, err := e.x.Move(req); err != nil || r.Status != StatusRejected {
		t.Errorf("outside: %+v %v", r, err)
	}
	if _, err := os.Lstat(filepath.Join(e.roots[RootArchive], "Privat")); err == nil {
		t.Error("folder created outside the archive folders")
	}
	req.DstDir = "Bank"
	if r, err := e.x.Move(req); err != nil || r.Status != StatusOK {
		t.Errorf("inside: %+v %v", r, err)
	}
}

// The user saw where the document goes: it goes there, or nothing is written, not even a folder (C137).
func TestWantedPlace(t *testing.T) {
	e := newEnv(t)
	e.x.CheckVolume = func() error { return nil }
	src, id, fid := e.put(RootInbox, "a.pdf", "x")
	req := fileReq(src, id, fid, "live")
	var asked []string
	req.Wanted = func(dst Loc) bool { asked = append(asked, dst.Path); return false }
	if r, err := e.x.Move(req); err != nil || r.Status != StatusRejected || r.Reason != ReasonNotWanted {
		t.Errorf("another place: %+v %v", r, err)
	}
	if got := names(e.events()); got != "" || exists(filepath.Join(e.roots[RootArchive], "Rechnungen")) || len(asked) != 1 {
		t.Errorf("something was written: %q, asked for %v", got, asked)
	}
	// The name was free on the screen, but another document has it now.
	os.MkdirAll(filepath.Join(e.roots[RootArchive], "Rechnungen", "2026"), 0o750)
	e.put(RootArchive, "Rechnungen/2026/2026-11-03_Muster_Rechnung.pdf", "other")
	req.Wanted = func(dst Loc) bool { return dst.Path == "Rechnungen/2026/2026-11-03_Muster_Rechnung.pdf" }
	if r, err := e.x.Move(req); err != nil || r.Reason != ReasonNotWanted || len(e.events()) != 0 {
		t.Errorf("name taken: %+v %v %s", r, err, names(e.events()))
	}
	req.Wanted = func(dst Loc) bool { return dst.Path == "Rechnungen/2026/2026-11-03_Muster_Rechnung_2.pdf" }
	if r, err := e.x.Move(req); err != nil || r.Status != StatusOK {
		t.Errorf("the place on the screen: %+v %v", r, err)
	}
}

// The trash (C143): only from review and back, and only its files are ever removed (I1, I2).
func TestTrash(t *testing.T) {
	e := newEnv(t)
	src, id, fid := e.put(RootReview, "a.pdf", "%PDF-1.4 private")
	req := MoveRequest{Op: OpDelete, FileID: fid, Src: src, Expect: id, Names: []string{"a.pdf", "a_2.pdf"}, Mode: "supervised", Actor: journal.ActorUser, ActorID: "pc:x"}
	for _, root := range []string{RootInbox, RootArchive, RootDuplicates, RootTrash} {
		bad := req
		bad.Src.Root = root
		if _, err := e.x.Move(bad); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("delete from %s: %v", root, err)
		}
	}
	res, err := e.x.Move(req)
	if err != nil || res.Status != StatusOK || res.Dst != (Loc{Root: RootTrash, Path: "a.pdf"}) || exists(filepath.Join(e.roots[RootReview], "a.pdf")) ||
		!exists(filepath.Join(e.roots[RootReview], TrashDir, "a.pdf")) {
		t.Fatalf("delete: %+v %v", res, err)
	}
	if got := names(e.events()); got != "mkdir,action_intent,action_result" {
		t.Errorf("events: %s", got)
	}
	// The same document again gets another name.
	_, req.Expect, _ = e.put(RootReview, "a.pdf", "%PDF-1.4 private")
	if res, err := e.x.Move(req); err != nil || res.Dst.Path != "a_2.pdf" {
		t.Fatalf("again: %+v %v", res, err)
	}
	info, _ := fsx.Lstat(filepath.Join(e.roots[RootTrash], "a_2.pdf"))
	back := MoveRequest{Op: OpRestore, FileID: fid, Src: Loc{Root: RootTrash, Path: "a_2.pdf"}, Expect: info.Identity, Names: []string{"a.pdf"}, Mode: "supervised", Actor: journal.ActorUser}
	if res, err := e.x.Move(back); err != nil || res.Dst != (Loc{Root: RootReview, Path: "a.pdf"}) {
		t.Fatalf("restore: %+v %v", res, err)
	}

	purge := func(name, id string) string {
		t.Helper()
		res, err := e.x.Purge(id, name, journal.ActorUser, "pc:x")
		if err != nil {
			return "error"
		}
		return res.Status
	}
	in := func(name string) bool { return exists(filepath.Join(e.roots[RootTrash], name)) }
	n := len(e.events())
	for _, name := range []string{"../a.pdf", "x/../../a.pdf", "", "..", "/etc/hosts"} {
		if s := purge(name, fid); s != "error" && s != StatusRejected {
			t.Errorf("purge %q: %s", name, s)
		}
	}
	if s := purge("a.pdf", strings.Repeat("0", 64)); s != StatusRejected || !in("a.pdf") {
		t.Errorf("another content: %s", s)
	}
	os.Symlink(filepath.Join(e.roots[RootReview], "a.pdf"), filepath.Join(e.roots[RootTrash], "link.pdf"))
	if s := purge("link.pdf", fid); s != StatusRejected {
		t.Errorf("symlink: %s", s)
	}
	e.gate = ReasonKillSwitch
	if s := purge("a.pdf", fid); s != StatusDeferred || !in("a.pdf") {
		t.Errorf("kill switch: %s", s)
	}
	e.gate = ""
	check := e.x.CheckVolume
	e.x.CheckVolume = func() error { return errors.New("not mounted") }
	if s := purge("a.pdf", fid); s != StatusDeferred {
		t.Errorf("no volume: %s", s)
	}
	e.x.CheckVolume = check
	if len(e.events()) != n {
		t.Error("a refused purge was journaled")
	}
	if s := purge("a.pdf", fid); s != StatusOK || in("a.pdf") || !exists(filepath.Join(e.roots[RootReview], "a.pdf")) {
		t.Errorf("purge: %s", s)
	}
	if s := purge("a.pdf", fid); s != StatusOK { // already gone
		t.Errorf("purge again: %s", s)
	}
	if got := names(e.events()[n:]); got != "action_intent,action_result,action_intent,action_result" {
		t.Errorf("I7: %s", got)
	}
}

// A purge that was broken off is finished or repeated, never a reason to halt.
func TestRecoverPurge(t *testing.T) {
	e := newEnv(t)
	os.Mkdir(e.roots[RootTrash], 0o750)
	for _, name := range []string{"done.pdf", "open.pdf"} {
		src, id, fid := e.put(RootTrash, name, name)
		e.j.Append(journal.Event{Event: "action_intent", Actor: "daemon", FileID: fid,
			Data: map[string]any{"op": OpPurge, "src": src, "dst": nil, "mode": "", "expect": identityData(id)}})
	}
	os.Remove(filepath.Join(e.roots[RootTrash], "done.pdf"))
	pending, _ := PendingIntents(e.events())
	check := e.x.CheckVolume
	e.x.CheckVolume = func() error { return errors.New("not mounted") } // a missing file says nothing then (C175)
	if res, err := e.x.Recover(pending); err == nil || errors.Is(err, ErrRecoveryHalt) || len(res) != 0 {
		t.Errorf("without the volume: %+v %v", res, err)
	}
	e.x.CheckVolume = check
	res, err := e.x.Recover(pending)
	if err != nil || len(res) != 2 || res[0].Status != StatusRecoveredOK || res[1].Status != StatusRecoveredNotMoved {
		t.Fatalf("%+v %v", res, err)
	}
}

// "Cannot be read" is not "not there": the intent stays open until its places can be read (C151).
func TestRecoverCannotRead(t *testing.T) {
	e := newEnv(t)
	src, id, fid := e.put(RootInbox, "a.pdf", "doc")
	dst := Loc{Root: RootArchive, Path: "R/a.pdf"}
	e.j.Append(journal.Event{Event: "action_intent", Actor: "daemon", FileID: fid,
		Data: map[string]any{"op": OpFile, "src": src, "dst": dst, "mode": "live", "expect": identityData(id)}})
	from, _ := e.x.abs(src)
	to, _ := e.x.abs(dst)
	os.Mkdir(filepath.Dir(to), 0o750)
	os.Rename(from, to)
	pending, _ := PendingIntents(e.events())
	n := len(e.events())

	os.Chmod(filepath.Dir(to), 0)
	t.Cleanup(func() { os.Chmod(filepath.Dir(to), 0o750) })
	if res, err := e.x.Recover(pending); err == nil || errors.Is(err, ErrRecoveryHalt) || len(res) != 0 {
		t.Errorf("unreadable: %+v %v", res, err)
	}
	os.Chmod(filepath.Dir(to), 0o750)

	sync := e.x.SyncDir
	e.x.SyncDir = func(string) error { return errors.New("I/O error") }
	if res, err := e.x.Recover(pending); err == nil || len(res) != 0 {
		t.Errorf("not durable: %+v %v", res, err)
	}
	if len(e.events()) != n {
		t.Error("a result was journaled")
	}
	var synced []string
	e.x.SyncDir = func(dir string) error { synced = append(synced, filepath.Base(dir)); return sync(dir) }
	if res, err := e.x.Recover(pending); err != nil || len(res) != 1 || res[0].Status != StatusRecoveredOK {
		t.Errorf("readable again: %+v %v", res, err)
	}
	if strings.Join(synced, ",") != "inbox,R" {
		t.Errorf("synced %v", synced)
	}
}

// A removal that may not last has no result (§12.8, C151).
func TestPurgeNotDurable(t *testing.T) {
	e := newEnv(t)
	os.Mkdir(e.roots[RootTrash], 0o750)
	_, _, fid := e.put(RootTrash, "a.pdf", "doc")
	sync := e.x.SyncDir
	e.x.SyncDir = func(string) error { return errors.New("I/O error") }
	if res, err := e.x.Purge(fid, "a.pdf", journal.ActorDaemon, ""); err == nil || e.x.Unfinished() == 0 {
		t.Errorf("%+v %v, unfinished %d", res, err, e.x.Unfinished())
	}
	e.x.SyncDir = sync
	pending, _ := PendingIntents(e.events())
	res, err := e.x.Recover(pending)
	if err != nil || len(res) != 1 || res[0].Status != StatusRecoveredOK || e.x.Unfinished() != 0 {
		t.Errorf("recovery: %+v %v", res, err)
	}
}

// The disk goes away before the file is looked for: that does not mean that it is gone (C172).
func TestPurgeDiskGoesAway(t *testing.T) {
	e := newEnv(t)
	os.Mkdir(e.roots[RootTrash], 0o750)
	_, _, fid := e.put(RootTrash, "a.pdf", "doc")
	calls := 0
	e.x.CheckVolume = func() error {
		if calls++; calls > 1 {
			return errors.New("not mounted")
		}
		return os.Rename(filepath.Join(e.roots[RootTrash], "a.pdf"), filepath.Join(e.roots[RootInbox], "away"))
	}
	n := len(e.events())
	if res, err := e.x.Purge(fid, "a.pdf", journal.ActorDaemon, ""); err != nil || res.Status != StatusDeferred || len(e.events()) != n {
		t.Errorf("%+v %v, %d new events", res, err, len(e.events())-n)
	}
}

// A target folder that cannot be listed is not an empty one.
func TestTargetCannotBeListed(t *testing.T) {
	e := newEnv(t)
	src, id, fid := e.put(RootInbox, "a.pdf", "doc")
	dir := filepath.Join(e.roots[RootArchive], "Rechnungen", "2026")
	os.MkdirAll(dir, 0o750)
	os.Chmod(dir, 0o300)
	t.Cleanup(func() { os.Chmod(dir, 0o750) })
	n := len(e.events())
	res, err := e.x.Move(fileReq(src, id, fid, "live"))
	if err != nil || res.Status != StatusRejected || res.Reason != ReasonActionFailed || len(e.events()) != n {
		t.Errorf("%+v %v", res, err)
	}
	if !exists(filepath.Join(e.roots[RootInbox], "a.pdf")) {
		t.Error("the file moved")
	}
}

// The place of a document is recorded as its folders are spelled on the disk (§12.3, C250): a folder "rechnungen"
// is found for "Rechnungen", and what the user saw is the spelling of the policy.
func TestFolderSpelling(t *testing.T) {
	e := newEnv(t)
	if err := os.MkdirAll(filepath.Join(e.roots[RootArchive], "rechnungen", "2026"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, dir, want string }{
		{"a.pdf", "Rechnungen/2026", "rechnungen/2026/a.pdf"},
		{"b.pdf", "RECHNUNGEN/2027", "rechnungen/2027/b.pdf"},
		{"c.pdf", "Neu/2026", "Neu/2026/c.pdf"},
		{"d.pdf", "", "d.pdf"},
	} {
		src, id, sum := e.put(RootInbox, c.name, "content of "+c.name)
		saw := ""
		res, err := e.x.Move(MoveRequest{Op: OpFile, FileID: sum, Src: src, Expect: id, DstDir: c.dir, Names: []string{c.name}, Mode: "live",
			Wanted: func(l Loc) bool { saw = l.Path; return true }})
		if err != nil || res.Status != StatusOK || res.Dst.Path != c.want {
			t.Errorf("%s: %+v %v, want %s", c.dir, res, err, c.want)
		}
		if want := strings.TrimPrefix(c.dir+"/"+c.name, "/"); saw != want {
			t.Errorf("%s: compared with what the user saw as %q, want %q", c.dir, saw, want)
		}
		if got := names(e.events()); !strings.HasSuffix(got, "action_result") {
			t.Errorf("%s: %s", c.dir, got)
		}
	}
}
