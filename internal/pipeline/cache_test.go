package pipeline

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Text and page images of a document that is gone stay for 30 days, not longer (C149).
func TestCacheOfGoneDocuments(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	ids := map[string]string{}
	add := func(name, text string) {
		e.inbox(name, docgen.TextPDF(text))
		d.settle(t, e)
		ids[name] = d.queryStr(t, `SELECT file_id FROM files WHERE original_name = ?`, name)
	}
	add("kept.pdf", invoiceText)
	add("deleted.pdf", invoiceText+" zwei")
	add("returned.pdf", invoiceText+" drei")
	orphan, temp := strings.Repeat("ab", 32), ".tmp-1"
	text := filepath.Join(e.root, "state", "cache", "text")
	has := func(id string) bool { _, err := os.Stat(filepath.Join(text, id+".txt.gz")); return err == nil }
	os.WriteFile(filepath.Join(text, temp), []byte("half"), 0o600)
	// The clock of the tests is not the one of the file system.
	stamp := func(id string) {
		os.WriteFile(filepath.Join(text, id+".txt.gz"), []byte("x"), 0o600)
		os.Chtimes(filepath.Join(text, id+".txt.gz"), e.clk.Now(), e.clk.Now())
	}
	stamp(orphan)
	for _, id := range ids {
		os.Chtimes(filepath.Join(text, id+".txt.gz"), e.clk.Now(), e.clk.Now())
		os.MkdirAll(filepath.Join(e.root, "state", "cache", "preview", id), 0o700)
		os.Chtimes(filepath.Join(e.root, "state", "cache", "preview", id), e.clk.Now(), e.clk.Now())
	}

	for _, name := range []string{"deleted.pdf", "returned.pdf"} {
		d.do(func() {
			rel := ""
			d.ix.DB().QueryRow(`SELECT rel_path FROM files WHERE file_id = ?`, ids[name]).Scan(&rel)
			d.appendEvent("archive_removed", ids[name], map[string]any{"from": archiveLoc(rel), "was_reference": false})
		})
	}
	check := func(after time.Duration, want map[string]bool) {
		t.Helper()
		e.clk.Advance(after)
		d.do(d.cacheTick)
		for name, id := range ids {
			_, err := os.Stat(d.previewDir(id))
			if has(id) != want[name] || errors.Is(err, os.ErrNotExist) == want[name] {
				t.Errorf("after %v: %s kept: %v, want %v (images: %v)", after, name, has(id), want[name], err)
			}
		}
		if has(orphan) != want["orphan"] {
			t.Errorf("after %v: a text without a document kept: %v", after, has(orphan))
		}
	}
	check(29*24*time.Hour, map[string]bool{"kept.pdf": true, "deleted.pdf": true, "returned.pdf": true, "orphan": true})
	if _, err := os.Stat(filepath.Join(text, temp)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the rest of an interrupted write stays")
	}
	d.do(func() {
		d.appendEvent("archive_added", ids["returned.pdf"], map[string]any{"to": archiveLoc("Zurück/r.pdf"), "size": 1})
	})
	check(2*24*time.Hour, map[string]bool{"kept.pdf": true, "returned.pdf": true})
}

// A document taken out of the inbox before it was filed leaves nothing either, but a missing inbox
// says nothing about its documents.
func TestCacheOfInbox(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t) // dry run: the document stays in the inbox
	e.inbox("a.pdf", docgen.TextPDF(invoiceText))
	d.settle(t, e)
	id := d.queryStr(t, `SELECT file_id FROM files`)
	file := d.textFile(id)
	os.Chtimes(file, e.clk.Now(), e.clk.Now())
	inbox := filepath.Join(e.root, "inbox")
	for _, step := range []struct {
		name string
		do   func() error
		kept bool
	}{
		{"still there", func() error { return nil }, true},
		{"no inbox", func() error { return os.Rename(inbox, inbox+"-away") }, true},
		{"taken out", func() error {
			return errors.Join(os.Rename(inbox+"-away", inbox), os.Remove(filepath.Join(inbox, "a.pdf")))
		}, false},
	} {
		if err := step.do(); err != nil {
			t.Fatal(err)
		}
		e.clk.Advance(31 * 24 * time.Hour)
		d.do(d.cacheTick)
		if _, err := os.Stat(file); (err == nil) != step.kept {
			t.Errorf("%s: %v", step.name, err)
		}
	}
}
