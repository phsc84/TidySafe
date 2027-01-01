package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/extract"
)

// The words on the page images with their places (C245): read once, kept beside the images, and no event.
func TestWordsForUI(t *testing.T) {
	s := newShelf(t)
	ctx := context.Background()
	folder := func(id string) string { return filepath.Join(s.e.root, "state", "cache", "preview", id) }
	has := func(pages [][]extract.Word, err error, word string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range pages[0] {
			if w.Text == word && w.Left < w.Right && w.Top < w.Bottom && w.Right <= extract.Full && w.Bottom <= extract.Full {
				return
			}
		}
		t.Errorf("%s is missing: %v", word, pages)
	}
	before := len(s.e.events())
	id := s.open.fileID
	pages, err := s.Words(ctx, id)
	has(pages, err, "01.11.2026")
	if _, err := os.Stat(filepath.Join(folder(id), "1.png")); err != nil {
		t.Errorf("the images come first: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(folder(id), "words.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("words: %v %v", fi, err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.e.root, "state", "tmp", "preview-*")); len(left) != 0 {
		t.Errorf("left in tmp: %v", left)
	}
	if n := len(s.e.events()); n != before {
		t.Errorf("%d events for looking at words", n-before)
	}

	// From the cache, without the document; the worker finds them too.
	full := filepath.Join(s.e.root, "review", s.queryStr(t, `SELECT rel_path FROM files WHERE file_id = ?`, id))
	must(t, os.Rename(full, full+".away"))
	pages, err = s.Words(ctx, id)
	has(pages, err, "01.11.2026")
	s.do(func() { pages, err = s.findWords(id) })
	has(pages, err, "01.11.2026")
	must(t, os.Rename(full+".away", full))

	// A damaged file is read again; a failure is remembered.
	must(t, os.WriteFile(filepath.Join(folder(id), "words.json"), []byte(`[[{"t":"01.1`), 0o600))
	pages, err = s.Words(ctx, id)
	has(pages, err, "01.11.2026")
	must(t, os.Remove(filepath.Join(folder(id), "words.json")))
	tool := s.run.extractor.Opts.Tools.Pdftotext
	s.do(func() { s.run.extractor.Opts.Tools.Pdftotext = "/usr/bin/false" })
	for range 2 {
		if _, err := s.Words(ctx, id); !errors.Is(err, ErrNoDocument) {
			t.Errorf("the tool failed: %v", err)
		}
		s.do(func() { s.run.extractor.Opts.Tools.Pdftotext = tool })
	}
	if b, err := s.Preview(ctx, id, 1); err != nil || len(b) < 100 {
		t.Errorf("the images do not depend on the words: %d bytes, %v", len(b), err)
	}
	s.do(func() { delete(s.run.noWords, id) })

	// Without a place for them, the next request tries again.
	block := filepath.Join(folder(id), "words.json")
	must(t, os.MkdirAll(filepath.Join(block, "x"), 0o700))
	if _, err := s.Words(ctx, id); err == nil || errors.Is(err, ErrNoDocument) {
		t.Errorf("words that cannot be kept: %v", err)
	}
	must(t, os.RemoveAll(block))
	pages, err = s.Words(ctx, id)
	has(pages, err, "01.11.2026")

	// They go with the images.
	s.do(func() { s.removeCache(id) })
	if _, err := os.Stat(folder(id)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("still there: %v", err)
	}

	for _, id := range []string{"", "../x", strings.Repeat("0", 64)} {
		if _, err := s.Words(ctx, id); !errors.Is(err, ErrNoDocument) {
			t.Errorf("%q: %v", id, err)
		}
	}
	gone := filepath.Join(s.e.root, "archive", "Alt", "Strom.pdf")
	_, err = s.Preview(ctx, s.tracked, 1)
	must(t, err)
	must(t, os.Remove(gone))
	if _, err := s.Words(ctx, s.tracked); !errors.Is(err, ErrNoDocument) {
		t.Errorf("a document that is gone: %v", err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Words(stopped, s.archived.fileID); err == nil {
		t.Error("words although nobody waits")
	}
}
