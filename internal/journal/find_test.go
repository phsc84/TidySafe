package journal_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/testutil/corpus"
)

func writeCorpus(tb testing.TB, documents int) (string, []journal.Record) {
	tb.Helper()
	recs, err := corpus.Records(documents)
	if err != nil {
		tb.Fatal(err)
	}
	dir := tb.TempDir()
	if err := corpus.WriteJournal(dir, recs); err != nil {
		tb.Fatal(err)
	}
	return dir, recs
}

func TestFind(t *testing.T) {
	dir, recs := writeCorpus(t, 1600) // three months
	if res, err := journal.Verify(dir, "", nil); err != nil || res.Files != 3 || res.Records != int64(len(recs)) {
		t.Fatalf("the generated journal: %+v %v", res, err)
	}
	last := recs[len(recs)-1]
	for _, r := range []journal.Record{recs[0], recs[1], recs[len(recs)/2], last} {
		if got, err := journal.Find(dir, r.Seq); err != nil || got.Hash != r.Hash || got.TS != r.TS {
			t.Errorf("seq %d: %+v %v", r.Seq, got, err)
		}
	}
	for _, r := range recs { // around every change of the month
		if r.Seq > 1 && r.TS[:7] != recs[r.Seq-2].TS[:7] {
			for _, seq := range []int64{r.Seq - 1, r.Seq} {
				if h, err := journal.HashAt(dir, seq); err != nil || h != recs[seq-1].Hash {
					t.Errorf("seq %d: %s %v", seq, h, err)
				}
			}
		}
	}
	for _, seq := range []int64{0, last.Seq + 1} {
		if _, err := journal.Find(dir, seq); !errors.Is(err, journal.ErrNotFound) {
			t.Errorf("seq %d: %v", seq, err)
		}
	}
}

// A changed, removed or cut record is an error for every record behind it in its month.
func TestFindInDamagedJournal(t *testing.T) {
	dir, recs := writeCorpus(t, 50)
	path := filepath.Join(dir, "2024-01.jsonl")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(good), "\n")
	for name, bad := range map[string]string{
		"changed": strings.Replace(string(good), "scan 00001.pdf", "scan 00009.pdf", 1),
		"removed": strings.Join(append(append([]string{}, lines[:9]...), lines[10:]...), ""),
		"cut":     string(good[:len(good)-7]),
	} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := journal.Find(dir, recs[len(recs)-1].Seq); !errors.Is(err, journal.ErrCorrupt) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := journal.Find(dir, 1); err != nil {
			t.Errorf("%s: the record before: %v", name, err)
		}
	}
}

func BenchmarkFind(b *testing.B) {
	dir, recs := writeCorpus(b, 2500)
	for name, seq := range map[string]int64{"first": 1, "last": int64(len(recs))} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				if _, err := journal.Find(dir, seq); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	b.Run("replay", func(b *testing.B) {
		for b.Loop() {
			if err := journal.Replay(dir, 0, func(journal.Record) error { return nil }); err != nil {
				b.Fatal(err)
			}
		}
	})
}
