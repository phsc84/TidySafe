package api

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/testutil/corpus"
)

// bigUI is the API with the index of a large archive.
func bigUI(tb testing.TB, documents int) *testUI {
	tb.Helper()
	recs, err := corpus.Records(documents)
	if err != nil {
		tb.Fatal(err)
	}
	ix, err := index.Open(filepath.Join(tb.TempDir(), "big.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { ix.Close() })
	if err := ix.ApplyAll(recs); err != nil {
		tb.Fatal(err)
	}
	u := newUI(tb)
	u.backend.db = ix.DB()
	return u
}

// bigPages are the pages whose work could grow with the archive.
var bigPages = []string{"/v1/dashboard", "/v1/documents", "/v1/documents?sort=name", "/v1/documents?sort=result", "/v1/documents?result=filed", "/v1/documents?q=muster",
	"/v1/log", "/v1/log/technical", "/v1/bin", "/v1/summary?after=0", "/v1/documents/" + corpus.FileID(7)}

func (u *testUI) mustGet(path string) {
	u.t.Helper()
	if w := u.v1("GET", path, nil); w.Code != 200 {
		u.t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
}

func BenchmarkPages(b *testing.B) {
	for _, size := range []struct {
		name      string
		documents int
	}{{"500", 500}, {"2500", 2500}} {
		u := bigUI(b, size.documents)
		for _, path := range bigPages {
			name, _, _ := strings.Cut(path, corpus.FileID(7))
			b.Run(size.name+name, func(b *testing.B) {
				for b.Loop() {
					u.mustGet(path)
				}
			})
		}
	}
}

// Five times the documents take at most about five times as long: no page looks at all documents for
// each document (RF-20).
func TestPagesScale(t *testing.T) {
	const small, factor, slack = 200, 5, 2
	a, b := bigUI(t, small), bigUI(t, small*factor)
	// The clock of Windows is coarse, so quick requests are timed together.
	timed := func(u *testUI, path string) time.Duration {
		start, n, took := time.Now(), 0, time.Duration(0)
		for ; took < 50*time.Millisecond; took = time.Since(start) {
			u.mustGet(path)
			n++
		}
		return took / time.Duration(n)
	}
	for _, path := range bigPages {
		few, many := time.Hour, time.Hour
		tooSlow := func() bool { return many > 20*time.Millisecond && many > few*factor*slack }
		// The best of three, in turns, so that other work on the computer hits both sizes (RF-96). A page that
		// is too slow stays so in every further round.
		for round := 0; round < 3 || round < 10 && tooSlow(); round++ {
			few, many = min(few, timed(a, path)), min(many, timed(b, path))
		}
		if tooSlow() {
			t.Errorf("%s: %s with %d documents, %s with %d", path, few, small, many, small*factor)
		}
	}
}

// The state of a document is found by the document, never by going through the events of all others.
func TestDocStatePlan(t *testing.T) {
	u := newTestUI(t)
	rows, err := u.backend.db.Query("EXPLAIN QUERY PLAN "+docStateQuery, corpus.FileID(1), false)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(detail, "events") || strings.Contains(detail, " e ") {
			seen++
			if !strings.Contains(detail, "idx_events_file") {
				t.Errorf("%s", detail)
			}
		}
	}
	if err := rows.Err(); err != nil || seen < 4 {
		t.Errorf("%d reads of events, %v", seen, err)
	}
}
