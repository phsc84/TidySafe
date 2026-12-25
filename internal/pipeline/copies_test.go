package pipeline

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Further copies of a document that has its place (§11, row 5 of §10.6): they are put away, and what TidySafe
// knows about the document stays as it is.

// known is everything the index has about a document, without the number of its last event.
func (s *shelf) known(t *testing.T, fileID string) string {
	t.Helper()
	return s.queryStr(t, `SELECT json_array(status, root, rel_path, category, issuer, issuer_text, doc_date, method, payment, dir_pattern, name_pattern)
		FROM files WHERE file_id = ?`, fileID)
}

// The document that newShelf puts into the inbox as the nth one.
func shelfPDF(n string) []byte {
	return docgen.TextPDF(strings.Replace(invoiceText, "03.11.2026", "0"+n+".11.2026", 1))
}

func TestCopiesOfAnArchivedDocument(t *testing.T) {
	s := newShelf(t)
	before := s.known(t, s.archived.fileID)
	if !strings.Contains(before, `"2026-11-04"`) || !strings.Contains(before, `"archived"`) {
		t.Fatalf("archived: %s", before)
	}
	for n := 1; n <= 3; n++ { // always under the same name
		s.e.inbox("again.pdf", shelfPDF("4"))
		s.settle(t, s.e)
		if got := s.known(t, s.archived.fileID); got != before {
			t.Errorf("copy %d changed what is known (C169)\n got %s\nwant %s", n, got, before)
		}
		if got := s.e.files("duplicates"); len(got) != n || len(s.e.files("inbox")) != 0 {
			t.Errorf("copy %d (C171): duplicates %v, inbox %v", n, got, s.e.files("inbox"))
		}
	}
}

// duplicates/ cannot be written. The copy stays in the inbox and the daemon halts in the end; the document
// keeps its place in the index (C171).
func TestCopyThatCannotBePutAway(t *testing.T) {
	s := newShelf(t)
	before := s.known(t, s.archived.fileID)
	dups := filepath.Join(s.e.root, "duplicates")
	must(t, os.Chmod(dups, 0o500))
	defer os.Chmod(dups, 0o750)
	waiting := len(s.items(t))
	s.e.inbox("again.pdf", shelfPDF("4"))
	s.settle(t, s.e)
	for range 8 {
		s.e.clk.Advance(time.Minute)
		s.runOnce(t)
	}
	if got := s.known(t, s.archived.fileID); got != before {
		t.Errorf("what is known\n got %s\nwant %s", got, before)
	}
	if s.haltReason() != HaltCircuitBreaker || len(s.e.files("inbox")) != 1 || len(s.items(t)) != waiting {
		t.Errorf("halted %q, inbox %v, %d items, want %d", s.haltReason(), s.e.files("inbox"), len(s.items(t)), waiting)
	}
}

// A document the user left unfiled and then took out of review/ is gone: the same one again is not a copy of
// it (C170).
func TestUnfiledTakenOut(t *testing.T) {
	s := newShelf(t)
	name := s.queryStr(t, `SELECT rel_path FROM files WHERE file_id = ?`, s.unfiled.fileID)
	must(t, os.Remove(filepath.Join(s.e.root, "review", name)))
	s.e.clk.Advance(time.Minute)
	s.runOnce(t)
	if got := s.queryStr(t, `SELECT status FROM review_items WHERE id = ?`, s.unfiled.id); got != "vanished" {
		t.Errorf("the item is %s", got)
	}
	s.e.inbox("again.pdf", shelfPDF("2"))
	s.settle(t, s.e)
	if len(s.e.files("duplicates")) != 0 || s.queryStr(t, `SELECT status FROM files WHERE file_id = ?`, s.unfiled.fileID) != "review" {
		t.Errorf("duplicates %v, review %v", s.e.files("duplicates"), s.e.files("review"))
	}
}

// The user files a document by hand that also waits in review, and then deletes the one in review: the one in
// the archive is not a copy of anything any more (C173).
func TestCopyOutlivesTheDocumentInReview(t *testing.T) {
	const at = "Rechnungen/2026/2026-11-01_Musterwerk_Rechnung.pdf"
	s := newShelf(t)
	s.e.archive(at, shelfPDF("1"))
	s.sync(t, s.e)
	ofReview := func(r journal.Record) bool { return strings.Contains(fmt.Sprint(r.Data["copy_of"]), "root:review") }
	if n := s.e.count("archive_added", ofReview); n != 1 {
		t.Fatalf("%d copies recorded: %v", n, eventsNamed(s.e.events(), "archive_added"))
	}
	must(t, s.trash(executor.OpDelete, s.open.id, s.version(t, s.open.id)))
	s.sync(t, s.e)
	if got := s.known(t, s.open.fileID); !strings.Contains(got, `"archived","archive_root","`+at+`","rechnung"`) {
		t.Errorf("the document in the archive: %s", got)
	}
	s.e.inbox("again.pdf", shelfPDF("1"))
	s.settle(t, s.e)
	if len(s.e.files("duplicates")) != 1 {
		t.Errorf("the same document again: duplicates %v, review %v", s.e.files("duplicates"), s.e.files("review"))
	}
}

// A second copy may have another name, or be larger than the limit is by now. It is a copy all the same, and
// the document keeps its place and what is known about it (C174).
func TestCopyThatIsNotWanted(t *testing.T) {
	s := newShelf(t)
	s.sync(t, s.e)
	before := map[string]string{}
	for _, id := range []string{s.archived.fileID, s.open.fileID} {
		before[id] = s.known(t, id)
	}
	s.e.inbox("strom.docx", shelfPDF("4"))
	s.e.inbox("offen.txt", shelfPDF("1"))
	s.settle(t, s.e)
	if got := s.e.files("duplicates"); len(got) != 2 {
		t.Errorf("duplicates %v, review %v", got, s.e.files("review"))
	}
	for id, was := range before {
		if got := s.known(t, id); got != was {
			t.Errorf("the document is %s, was %s", got, was)
		}
	}
	if n := s.queryStr(t, `SELECT COUNT(*) FROM review_items WHERE file_id = ?`, s.open.fileID); n != "1" {
		t.Errorf("%s review items for the open document", n)
	}
}

// The document in review/ is taken away, or replaced, while a scan is going on. The one in the inbox is then
// the only one, not a copy (C177).
func TestTwinInReviewGoesDuringAScan(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		s := newShelf(t)
		p := filepath.Join(s.e.root, "review", s.queryStr(t, `SELECT rel_path FROM files WHERE file_id = ?`, s.open.fileID))
		s.e.inbox("again.pdf", shelfPDF("1"))
		s.runOnce(t)
		s.e.clk.Advance(31 * time.Second)
		s.do(func() {
			volume, calls := s.run.exec.CheckVolume, 0
			s.run.exec.CheckVolume = func() error {
				if calls++; calls == 2 { // the first time before review/ is compared, now before the document is
					os.Remove(p)
					if replaced {
						os.WriteFile(p, shelfPDF("9"), 0o640)
					}
				}
				return volume()
			}
		})
		for range 3 {
			s.runOnce(t)
			s.e.clk.Advance(31 * time.Second)
		}
		if got := s.known(t, s.open.fileID); len(s.e.files("duplicates")) != 0 || len(s.e.files("inbox")) != 0 || !strings.Contains(got, `"review","review"`) {
			t.Errorf("replaced %v: duplicates %v, inbox %v, known %s", replaced, s.e.files("duplicates"), s.e.files("inbox"), got)
		}
		if rel := s.queryStr(t, `SELECT rel_path FROM files WHERE file_id = ?`, s.open.fileID); !strings.Contains(rel, "again") {
			t.Errorf("replaced %v: the document waits as %s", replaced, rel)
		}
		if got := s.queryStr(t, `SELECT group_concat(status) FROM (SELECT status FROM review_items WHERE file_id = ? ORDER BY created_seq)`, s.open.fileID); got != "vanished,open" {
			t.Errorf("replaced %v: its items are %s (C185)", replaced, got)
		}
		if _, err := os.Stat(p); (err == nil) != replaced {
			t.Errorf("replaced %v: the file of the user: %v", replaced, err)
		}
	}
}
