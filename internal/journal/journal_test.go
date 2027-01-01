package journal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
)

var t0 = time.Date(2026, 12, 3, 6, 0, 12, 431_000_000, time.UTC)

func openT(t *testing.T, dir string, clk clock.Clock) *Journal {
	t.Helper()
	j, _, err := Open(dir, clk)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { j.Close() })
	return j
}

func appendN(t *testing.T, j *Journal, clk *clock.Fake, n int) []Record {
	t.Helper()
	var out []Record
	for i := 0; i < n; i++ {
		r, err := j.Append(Event{Event: "run_started", Actor: ActorDaemon, RunID: "01JEXAMPLE",
			Data: map[string]any{"trigger": "timer", "n": i}})
		if err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
		out = append(out, r)
		clk.Advance(time.Second)
	}
	return out
}

func TestAppendChainAndReopen(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	clk := clock.NewFake(t0)
	j := openT(t, dir, clk)
	recs := appendN(t, j, clk, 5)
	if recs[0].Seq != 1 || recs[0].PrevHash != GenesisHash {
		t.Fatalf("first record: %+v", recs[0])
	}
	for i := 1; i < len(recs); i++ {
		if recs[i].PrevHash != recs[i-1].Hash || recs[i].Seq != int64(i+1) {
			t.Fatalf("chain broken at %d", i)
		}
	}
	seq, hash := j.Tail()
	j.Close()

	j2 := openT(t, dir, clk)
	s2, h2 := j2.Tail()
	if s2 != seq || h2 != hash {
		t.Fatalf("tail after reopen = %d %s, want %d %s", s2, h2, seq, hash)
	}
	res, err := Verify(dir, "", nil)
	if err != nil || res.Records != 5 || res.LastHash != hash {
		t.Fatalf("verify: %+v %v", res, err)
	}
}

func TestLineFormat(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	clk := clock.NewFake(t0)
	j := openT(t, dir, clk)
	if _, err := j.Append(Event{Event: "file_detected", Actor: ActorDaemon,
		FileID: strings.Repeat("ab", 32),
		Data:   map[string]any{"original_name": "Rechnung <März>.pdf", "size": 182311, "type": "pdf"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "2026-12.jsonl"))
	line := string(b)
	for _, want := range []string{
		`{"actor":"daemon","actor_id":null,"data":{"original_name":"Rechnung <März>.pdf","size":182311,"type":"pdf"},"event":"file_detected",`,
		`"run_id":null,"seq":1,"ts":"2026-12-03T06:00:12.431Z","v":1}` + "\n",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("line %q does not contain %q", line, want)
		}
	}
}

func TestRejectsFloatsAndBadInput(t *testing.T) {
	requireUnix(t)
	j := openT(t, t.TempDir(), clock.NewFake(t0))
	cases := []Event{
		{Event: "x_y", Actor: ActorDaemon, Data: map[string]any{"f": 0.5}},
		{Event: "x_y", Actor: "root"},
		{Event: "Bad Name", Actor: ActorDaemon},
		{Event: "x_y", Actor: ActorDaemon, FileID: "nothex"},
		{Event: "x_y", Actor: ActorDaemon, Data: []int{1}},
		{Event: "x_y", Actor: ActorDaemon, Data: map[string]any{"n": int64(1) << 60}},
	}
	for i, ev := range cases {
		if _, err := j.Append(ev); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
	// Invalid input must not break the journal.
	if _, err := j.Append(Event{Event: "x_y", Actor: ActorDaemon}); err != nil {
		t.Fatalf("append after invalid input: %v", err)
	}
}

func TestSecondOpenIsLocked(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	openT(t, dir, clock.NewFake(t0))
	if _, _, err := Open(dir, clock.NewFake(t0)); !errors.Is(err, ErrLocked) {
		t.Fatalf("second open: %v, want ErrLocked", err)
	}
}

func TestWriteFailureBreaksJournal(t *testing.T) {
	requireUnix(t)
	clk := clock.NewFake(t0)
	j := openT(t, t.TempDir(), clk)
	appendN(t, j, clk, 1)
	j.syncFile = func(*os.File) error { return errors.New("disk on fire") }
	if _, err := j.Append(Event{Event: "x_y", Actor: ActorDaemon}); err == nil {
		t.Fatal("expected write error")
	}
	j.syncFile = (*os.File).Sync
	if _, err := j.Append(Event{Event: "x_y", Actor: ActorDaemon}); !errors.Is(err, ErrBroken) {
		t.Fatalf("got %v, want ErrBroken", err)
	}
}

func TestMonthRollover(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	clk := clock.NewFake(time.Date(2026, 11, 30, 23, 59, 59, 0, time.UTC))
	j := openT(t, dir, clk)
	appendN(t, j, clk, 3)
	files, _ := monthFiles(dir)
	if len(files) != 2 {
		t.Fatalf("files = %v", files)
	}
	if _, err := Verify(dir, "", nil); err != nil {
		t.Fatal(err)
	}
	if res, err := Verify(dir, "2026-12", nil); err != nil || res.FirstSeq != 2 {
		t.Fatalf("from-month verify: %+v %v", res, err)
	}
}

// After the clock was set back over the end of a month, the journal can still be read, continued and
// verified (C159).
func TestClockSetBackOverAMonth(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	clk := clock.NewFake(time.Date(2027, 1, 1, 0, 0, 1, 0, time.UTC))
	j := openT(t, dir, clk)
	recs := appendN(t, j, clk, 2)
	clk.Advance(-time.Minute)
	recs = append(recs, appendN(t, j, clk, 2)...)
	j.Close()
	j = openT(t, dir, clk) // also after a start with the wrong clock
	recs = append(recs, appendN(t, j, clk, 1)...)
	clk.Advance(40 * 24 * time.Hour)
	recs = append(recs, appendN(t, j, clk, 1)...)
	j.Close()

	files, _ := monthFiles(dir)
	if len(files) != 2 || filepath.Base(files[0]) != "2027-01.jsonl" || filepath.Base(files[1]) != "2027-02.jsonl" {
		t.Fatalf("files = %v", files)
	}
	if res, err := Verify(dir, "", nil); err != nil || res.Records != 6 {
		t.Errorf("verify: %+v %v", res, err)
	}
	n := 0
	if err := Replay(dir, 0, func(r Record) error {
		if r.Hash != recs[n].Hash || r.TS != recs[n].TS {
			t.Errorf("record %d is another one", n+1)
		}
		n++
		return nil
	}); err != nil || n != len(recs) {
		t.Errorf("replay: %d records, %v", n, err)
	}
	if r, err := Find(dir, 4); err != nil || r.TS[:7] != "2026-12" {
		t.Errorf("find: %v %v", r.TS, err)
	}
}

// The first record of a file belongs to its month, and no record to an earlier file.
func TestVerifyWrongMonth(t *testing.T) {
	requireUnix(t)
	for name, want := range map[string]string{"2026-11.jsonl": "wrong", "2027-01.jsonl": "wrong", "2026-12.jsonl": ""} {
		dir := t.TempDir()
		clk := clock.NewFake(t0)
		j := openT(t, dir, clk)
		appendN(t, j, clk, 2)
		j.Close()
		if err := os.Rename(filepath.Join(dir, "2026-12.jsonl"), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		if _, err := Verify(dir, "", nil); (err != nil) != (want != "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Nothing is written once the lock is given back: another process may write by then.
func TestNoAppendAfterClose(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	clk := clock.NewFake(t0)
	j := openT(t, dir, clk)
	appendN(t, j, clk, 1)
	j.Close()
	if _, err := j.Append(Event{Event: "run_started", Actor: ActorDaemon}); !errors.Is(err, ErrBroken) {
		t.Errorf("append after close: %v", err)
	}
	if res, err := Verify(dir, "", nil); err != nil || res.Records != 1 {
		t.Errorf("verify: %+v %v", res, err)
	}
}

func TestTornTailRepair(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	clk := clock.NewFake(t0)
	j, _, _ := Open(dir, clk)
	appendN(t, j, clk, 3)
	_, hashBefore := j.Tail()
	j.Close()

	path := filepath.Join(dir, "2026-12.jsonl")
	f, _ := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	f.WriteString(`{"actor":"daemon","data":{"tru`)
	f.Close()

	j2, rep, err := Open(dir, clk)
	if err != nil {
		t.Fatal(err)
	}
	defer j2.Close()
	if rep == nil || rep.Bytes != len(`{"actor":"daemon","data":{"tru`) {
		t.Fatalf("repair = %+v", rep)
	}
	if _, err := os.Stat(rep.SavedAs); err != nil {
		t.Fatalf("torn bytes not saved: %v", err)
	}
	seq, _ := j2.Tail()
	if seq != 4 { // 3 + journal_repaired
		t.Fatalf("seq = %d", seq)
	}
	recs, _ := readFileRecords(path)
	if recs[3].Event != "journal_repaired" || recs[3].PrevHash != hashBefore {
		t.Fatalf("repair record: %+v", recs[3])
	}
	if _, err := Verify(dir, "", nil); err != nil {
		t.Fatal(err)
	}
}

func TestCorruptMiddleRefusesOpen(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	clk := clock.NewFake(t0)
	j, _, _ := Open(dir, clk)
	appendN(t, j, clk, 3)
	j.Close()
	path := filepath.Join(dir, "2026-12.jsonl")
	b, _ := os.ReadFile(path)
	lines := strings.SplitAfter(string(b), "\n")
	lines[1] = strings.Replace(lines[1], `"timer"`, `"tamper"`, 1)
	os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600)

	if _, _, err := Open(dir, clk); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("open: %v, want ErrCorrupt", err)
	}
	var ve *VerifyError
	if _, err := Verify(dir, "", nil); !errors.As(err, &ve) {
		t.Fatalf("verify: %v", err)
	}
}

func TestTamperWithRecomputedHashIsCaughtByChain(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	clk := clock.NewFake(t0)
	j, _, _ := Open(dir, clk)
	recs := appendN(t, j, clk, 3)
	j.Close()

	// Rewrite record 2 consistently (valid hash) — the chain to record 3 must break.
	r := recs[1]
	r.Data = map[string]any{"trigger": "forged"}
	h, _ := computeHash(r)
	r.Hash = h
	line, _ := encodeLine(r)
	path := filepath.Join(dir, "2026-12.jsonl")
	b, _ := os.ReadFile(path)
	ls := strings.SplitAfter(string(b), "\n")
	ls[1] = string(line)
	os.WriteFile(path, []byte(strings.Join(ls, "")), 0o600)

	_, err := Verify(dir, "", nil)
	var ve *VerifyError
	if !errors.As(err, &ve) || ve.BadSeq != 3 {
		t.Fatalf("verify: %v", err)
	}
}

func TestAnchors(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	clk := clock.NewFake(t0)
	j := openT(t, dir, clk)
	recs := appendN(t, j, clk, 4)

	if res, err := Verify(dir, "", []Anchor{{2, recs[1].Hash}, {4, recs[3].Hash}}); err != nil || res.Anchors != 2 {
		t.Fatalf("good anchors: %+v %v", res, err)
	}
	if _, err := Verify(dir, "", []Anchor{{2, recs[2].Hash}}); err == nil {
		t.Fatal("expected anchor mismatch")
	}
	if _, err := Verify(dir, "", []Anchor{{9, recs[0].Hash}}); err == nil {
		t.Fatal("expected truncation error")
	}
	// The PC noted the tail twice, before and after somebody rewrote it: the second anchor must not hide the first
	// (C249). The same anchor twice is one.
	for _, as := range [][]Anchor{{{4, recs[2].Hash}, {4, recs[3].Hash}}, {{4, recs[3].Hash}, {4, recs[2].Hash}}} {
		var ve *VerifyError
		if _, err := Verify(dir, "", as); !errors.As(err, &ve) || ve.BadSeq != 4 {
			t.Errorf("two hashes for one record: %v", err)
		}
	}
	if res, err := Verify(dir, "", []Anchor{{4, recs[3].Hash}, {4, recs[3].Hash}}); err != nil || res.Anchors != 1 {
		t.Errorf("the same anchor twice: %+v %v", res, err)
	}
	h, err := HashAt(dir, 3)
	if err != nil || h != recs[2].Hash {
		t.Fatalf("HashAt: %s %v", h, err)
	}

	in := "\ufeff2026-12-03T07:00:00+01:00 2 " + recs[1].Hash + "\n\n# comment\n2026-12-04T07:00:00+01:00 4 " + strings.ToUpper(recs[3].Hash) + "\n"
	as, err := ParseAnchorsFile(strings.NewReader(in))
	if err != nil || len(as) != 2 || as[1].Hash != recs[3].Hash {
		t.Fatalf("anchors file: %+v %v", as, err)
	}
	if _, err := ParseAnchor("3:" + recs[2].Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseAnchor("x:y"); err == nil {
		t.Fatal("expected parse error")
	}
}
