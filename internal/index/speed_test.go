package index_test

import (
	"path/filepath"
	"testing"

	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/testutil/corpus"
)

// BenchmarkApplyAll projects the records of 500 documents, as a rebuild does.
func BenchmarkApplyAll(b *testing.B) {
	recs, err := corpus.Records(500)
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		ix, err := index.Open(filepath.Join(b.TempDir(), "bench.db"))
		if err != nil {
			b.Fatal(err)
		}
		if err := ix.ApplyAll(recs); err != nil {
			b.Fatal(err)
		}
		ix.Close()
	}
}

// All records of a batch are applied, or none.
func TestApplyAllIsAtomic(t *testing.T) {
	recs, err := corpus.Records(3)
	if err != nil {
		t.Fatal(err)
	}
	ix, err := index.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	if err := ix.ApplyAll(recs[:5]); err != nil {
		t.Fatal(err)
	}
	if err := ix.ApplyAll(append(recs[5:8:8], recs[9])); err == nil {
		t.Error("a gap was applied")
	}
	if seq, _, err := ix.Tail(); err != nil || seq != 5 {
		t.Errorf("tail %d, %v", seq, err)
	}
	if err := ix.ApplyAll(recs[5:]); err != nil {
		t.Error(err)
	}
}
