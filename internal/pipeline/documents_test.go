package pipeline

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// The document for the interface (M2.8, §18.2): download, page images, and the UI's commands.

func TestDocumentsForUI(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	data := docgen.TextPDF(invoiceText, "Seite 2", "3", "4", "5", "6")
	e.inbox("Rechnung März.pdf", data)
	d.settle(t, e)
	it := d.items(t)[0]
	ctx := context.Background()

	if !strings.Contains(d.Text(it.fileID), "Musterwerk") || d.Text("../../secrets") != "" {
		t.Error("cached text")
	}
	open := func() (string, error) {
		f, name, err := d.OpenDocument(it.fileID)
		if err != nil {
			return "", err
		}
		defer f.Close()
		if b, _ := io.ReadAll(f); !bytes.Equal(b, data) {
			t.Error("not the original")
		}
		return name, nil
	}
	if name, err := open(); err != nil || name != "Rechnung März.pdf" {
		t.Errorf("in review: %q %v", name, err)
	}

	before := len(e.events())
	for n, ok := range map[int]bool{0: false, 1: true, 5: true, 6: false} { // 6 pages, 5 shown
		b, err := d.Preview(ctx, it.fileID, n)
		if !ok {
			if !errors.Is(err, ErrNoDocument) {
				t.Errorf("page %d: %v", n, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("page %d: %v", n, err)
		}
		if img, err := png.Decode(bytes.NewReader(b)); err != nil || max(img.Bounds().Dx(), img.Bounds().Dy()) != 1400 {
			t.Errorf("page %d: %v", n, err)
		}
	}
	if got := len(e.events()); got != before {
		t.Error("a preview is no event")
	}
	if left, _ := filepath.Glob(filepath.Join(e.root, "state", "tmp", "preview-*")); len(left) != 0 {
		t.Errorf("left in tmp: %v", left)
	}
	if fi, err := os.Stat(filepath.Join(e.root, "state", "cache", "preview", it.fileID)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("preview cache: %v %v", fi, err)
	}

	// The commands of the UI, with its actor.
	if _, err := d.ResolveItem(ctx, it.id, ActionApprove, nil, 9, "ui:admin"); code(err) != control.CodeConflict {
		t.Errorf("stale version: %v", err)
	}
	res, err := d.BulkApproveItems(ctx, []BulkItem{{ID: it.id, Version: 1}}, "ui:admin")
	if err != nil || len(res.Done) != 1 || res.Failed != "" {
		t.Fatalf("bulk: %+v %v", res, err)
	}
	if rr := eventsNamed(e.events(), "review_resolved"); len(rr) != 1 || rr[0].ActorID == nil || *rr[0].ActorID != "ui:admin" {
		t.Errorf("actor: %+v", rr)
	}
	if name, err := open(); err != nil || name != "2026-11-03_Musterwerk_Rechnung.pdf" {
		t.Errorf("in the archive: %q %v", name, err)
	}

	// Another content, a link or no file at the place of the index: not served.
	p := filepath.Join(e.root, "archive", filepath.FromSlash(res.Done[0].Target))
	os.Rename(p, p+".away")
	if _, err := open(); !errors.Is(err, ErrNoDocument) {
		t.Errorf("missing file: %v", err)
	}
	os.Symlink(p+".away", p)
	if _, err := open(); !errors.Is(err, ErrNoDocument) {
		t.Errorf("symlink: %v", err)
	}
	os.Remove(p)
	os.WriteFile(p, []byte("%PDF-other"), 0o640)
	if _, err := open(); !errors.Is(err, ErrNoDocument) {
		t.Errorf("other content: %v", err)
	}
	for _, id := range []string{"", "../x", strings.Repeat("0", 64)} {
		if _, _, err := d.OpenDocument(id); !errors.Is(err, ErrNoDocument) {
			t.Errorf("%q: %v", id, err)
		}
	}
}

func TestPreviewFailures(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	e.inbox("kaputt.pdf", []byte("%PDF-1.4\nnothing useful\n%%EOF\n"))
	e.inbox("notiz.txt", []byte("kein Dokument"))
	d.settle(t, e)
	it := d.items(t)
	if len(it) != 2 {
		t.Fatalf("items: %+v", it)
	}
	for _, i := range it {
		if _, err := d.Preview(context.Background(), i.fileID, 1); !errors.Is(err, ErrNoDocument) {
			t.Errorf("%s: %v", i.reason, err)
		}
	}
	// The tools ran once for the broken PDF and never for the text file.
	var n int
	d.do(func() { n = len(d.run.noPreview) })
	if n != 1 {
		t.Errorf("remembered failures: %d", n)
	}

	// A window that gives up does not stop the worker.
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	if _, err := d.Preview(ctx, it[0].fileID, 1); err == nil {
		t.Error("preview after the timeout")
	}
	d.do(func() {})
}
