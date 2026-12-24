package index

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/journal"
)

func requireUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the journal needs unix file locking (SPEC D7); run on the Mac")
	}
}

// writeJournal appends n deterministic events to a new journal in a temp dir. The same
// (n, variant) always gives the same records, so journals can share a prefix.
func writeJournal(t *testing.T, n int, variant string) (dir string, recs []journal.Record) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "audit")
	clk := clock.NewFake(t0)
	j, _, err := journal.Open(dir, clk)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	for i := 0; i < n; i++ {
		r, err := j.Append(journal.Event{Event: "run_started", Actor: journal.ActorDaemon, Data: map[string]any{"trigger": variant, "i": i}})
		if err != nil {
			t.Fatal(err)
		}
		recs = append(recs, r)
		clk.Advance(time.Minute)
	}
	return dir, recs
}

// openJournalTail returns the tail as the daemon sees it after journal.Open.
func openJournalTail(t *testing.T, dir string) (int64, string) {
	t.Helper()
	j, _, err := journal.Open(dir, clock.NewFake(t0))
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	return j.Tail()
}

func mismatchDetail(err error) string {
	var me *MismatchError
	if errors.As(err, &me) {
		return me.Detail
	}
	return ""
}

func TestSyncInStepAndBehind(t *testing.T) {
	requireUnix(t)
	dir, recs := writeJournal(t, 50, "a")
	seq, hash := openJournalTail(t, dir)

	ix := openT(t)
	res, err := ix.SyncWithJournal(dir, seq, hash) // empty index: full replay
	if err != nil || res.Replayed != 50 || res.IndexSeqBefore != 0 {
		t.Fatalf("empty index: %+v %v", res, err)
	}
	res, err = ix.SyncWithJournal(dir, seq, hash) // in step: nothing to do
	if err != nil || res.Replayed != 0 {
		t.Fatalf("in step: %+v %v", res, err)
	}

	behind := openT(t)
	applyAll(t, behind, recs[:30])
	res, err = behind.SyncWithJournal(dir, seq, hash)
	if err != nil || res.Replayed != 20 || res.IndexSeqBefore != 30 {
		t.Fatalf("behind: %+v %v", res, err)
	}
	if s, h, _ := behind.Tail(); s != seq || h != hash {
		t.Errorf("tail after catch-up = %d %s", s, h)
	}

	emptyDir := filepath.Join(t.TempDir(), "empty")
	s0, h0 := openJournalTail(t, emptyDir)
	if _, err := openT(t).SyncWithJournal(emptyDir, s0, h0); err != nil {
		t.Errorf("empty journal and index: %v", err)
	}
}

// An index an older version made is built again, so that it is as if this version had made it (C169). One
// that disagrees with the journal is still reported.
func TestSyncRenewsAnOldIndex(t *testing.T) {
	requireUnix(t)
	dir, recs := writeJournal(t, 30, "a")
	seq, hash := openJournalTail(t, dir)
	want := openT(t)
	applyAll(t, want, recs)
	for _, old := range []string{`DELETE FROM meta WHERE key = 'projection'`, `UPDATE meta SET value = '0' WHERE key = 'projection'`} {
		for _, n := range []int{30, 20} {
			ix := openT(t)
			applyAll(t, ix, recs[:n])
			for _, q := range []string{old, `UPDATE events SET notable = 7`} {
				if _, err := ix.db.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			if res, err := ix.SyncWithJournal(dir, seq, hash); err != nil || res.Replayed != 30 {
				t.Fatalf("%d records: %+v %v", n, res, err)
			}
			if got := dump(t, ix); got != dump(t, want) {
				t.Errorf("%d records: not the index of this version:\n%s", n, got)
			}
		}
	}
	other, _ := writeJournal(t, 30, "b")
	oseq, ohash := openJournalTail(t, other)
	ix := openT(t)
	applyAll(t, ix, recs)
	ix.db.Exec(`DELETE FROM meta WHERE key = 'projection'`)
	if _, err := ix.SyncWithJournal(other, oseq, ohash); mismatchDetail(err) != MismatchHashDiffers {
		t.Errorf("another journal: %v", err)
	}
	if n, _, _ := ix.Tail(); n != 30 {
		t.Errorf("another journal: the index was changed (%d)", n)
	}
}

func TestSyncMismatch(t *testing.T) {
	requireUnix(t)
	longDir, longRecs := writeJournal(t, 60, "a")
	shortDir, _ := writeJournal(t, 50, "a") // same events: a prefix of longDir
	_, otherRecs := writeJournal(t, 50, "b")
	if longRecs[49].Hash != otherRecs[49].Hash && longRecs[0].Hash == otherRecs[0].Hash {
		t.Fatal("variants must differ from the first record")
	}

	tests := []struct {
		name    string
		indexed []journal.Record
		dir     string
		want    string
	}{
		{"index ahead", longRecs, shortDir, MismatchIndexAhead},
		{"same length, other journal", otherRecs, shortDir, MismatchHashDiffers},
		{"behind, other journal", otherRecs[:40], longDir, MismatchHashDiffers},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ix := openT(t)
			applyAll(t, ix, tc.indexed)
			seqBefore, _, _ := ix.Tail()
			seq, hash := openJournalTail(t, tc.dir)
			_, err := ix.SyncWithJournal(tc.dir, seq, hash)
			if !errors.Is(err, ErrChainMismatch) || mismatchDetail(err) != tc.want {
				t.Fatalf("err = %v, want chain_mismatch (%s)", err, tc.want)
			}
			if s, _, _ := ix.Tail(); s != seqBefore {
				t.Errorf("index changed on mismatch: %d -> %d", seqBefore, s)
			}
		})
	}
}

// TestSyncCorruptOutsideTailWindow: journal.Open checks only the last 1000 records; a break
// further back is found when the index has to replay across it.
func TestSyncCorruptOutsideTailWindow(t *testing.T) {
	requireUnix(t)
	dir, _ := writeJournal(t, 1100, "a")
	seq, hash := openJournalTail(t, dir)
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if len(files) != 1 {
		t.Fatalf("want one month file, got %v", files)
	}
	b, _ := os.ReadFile(files[0])
	lines := bytes.SplitAfter(b, []byte("\n"))
	broken := append(append([]byte{}, bytes.Join(lines[:10], nil)...), bytes.Join(lines[11:], nil)...) // drop seq 11
	if err := os.WriteFile(files[0], broken, 0o600); err != nil {
		t.Fatal(err)
	}
	if s, h := openJournalTail(t, dir); s != seq || h != hash {
		t.Fatalf("journal.Open should still accept the tail: %d", s)
	}
	_, err := openT(t).SyncWithJournal(dir, seq, hash)
	if mismatchDetail(err) != MismatchJournalCorrupt || !errors.Is(err, journal.ErrCorrupt) {
		t.Fatalf("err = %v, want chain_mismatch (journal_corrupt) wrapping journal.ErrCorrupt", err)
	}
}

// TestCheckReadOnly: doctor compares index and journal without changing either (S7).
func TestCheckReadOnly(t *testing.T) {
	requireUnix(t)
	dir, recs := writeJournal(t, 20, "a")
	_, other := writeJournal(t, 20, "b")
	db := func(recs []journal.Record, damage string) string {
		p := filepath.Join(t.TempDir(), "tidysafe.db")
		ix, err := Open(p, withSynchronousOff())
		if err != nil {
			t.Fatal(err)
		}
		defer ix.Close()
		applyAll(t, ix, recs)
		if damage != "" {
			if _, err := ix.DB().Exec(damage); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	if _, _, err := CheckReadOnly(filepath.Join(t.TempDir(), "none.db"), dir); !errors.Is(err, ErrNoIndex) {
		t.Errorf("no index: %v", err)
	}
	for _, c := range []struct {
		name    string
		recs    []journal.Record
		journal string
		index   int64
		inJ     int64
		want    string
	}{
		{"in step", recs, dir, 20, 20, ""},
		{"the daemon is just writing", recs[:18], dir, 18, 20, ""},
		{"new index", nil, dir, 0, 20, ""},
		{"journal lost", recs, t.TempDir(), 20, 0, MismatchIndexAhead},
		{"other journal", other[:18], dir, 18, 20, MismatchHashDiffers},
	} {
		iseq, jseq, err := CheckReadOnly(db(c.recs, ""), c.journal)
		if iseq != c.index || jseq != c.inJ || mismatchDetail(err) != c.want || (err == nil) != (c.want == "") {
			t.Errorf("%s: %d, %d, %v", c.name, iseq, jseq, err)
		}
		if err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: the message does not say why: %v", c.name, err)
		}
	}
	for _, damage := range []string{`UPDATE meta SET value = 'x' WHERE key = 'last_seq'`, `DROP TABLE meta`} {
		if _, _, err := CheckReadOnly(db(recs, damage), dir); err == nil || errors.Is(err, ErrChainMismatch) {
			t.Errorf("%s: %v", damage, err)
		}
	}

	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	b, _ := os.ReadFile(files[0])
	lines := bytes.SplitAfter(b, []byte("\n"))
	if err := os.WriteFile(files[0], bytes.Join(append(lines[:5:5], lines[6:]...), nil), 0o600); err != nil {
		t.Fatal(err)
	}
	path := db(recs, "")
	_, _, err := CheckReadOnly(path, dir)
	if mismatchDetail(err) != MismatchJournalCorrupt || !strings.Contains(err.Error(), "chain break") {
		t.Errorf("a record is missing in the journal: %v", err)
	}
	if ix, err := Rebuild(path, dir, t0); err == nil {
		ix.Close()
		t.Error("Rebuild from a damaged journal")
	}
}
