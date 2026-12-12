package extract

import (
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

func TestPreview(t *testing.T) {
	x := requireTools(t)
	ctx := context.Background()
	check := func(name, dir string, pages []string, err error, want int) {
		t.Helper()
		if err != nil || len(pages) != want {
			t.Fatalf("%s: %v %v, want %d pages", name, pages, err, want)
		}
		for _, p := range pages {
			f, err := os.Open(filepath.Join(dir, p))
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := png.DecodeConfig(f)
			f.Close()
			if err != nil || max(cfg.Width, cfg.Height) != 1400 {
				t.Errorf("%s %s: %dx%d %v", name, p, cfg.Width, cfg.Height, err)
			}
		}
	}
	var texts []string
	for range 12 { // page numbers get two digits
		texts = append(texts, invoice)
	}
	dir := workDir(t, "src.pdf", docgen.TextPDF(texts...))
	pages, err := x.Preview(ctx, dir, "src.pdf", TypePDF)
	check("pdf", dir, pages, err, MaxPreviewPages)

	tools := docTools(x)
	for _, tc := range []struct {
		format docgen.Format
		typ    FileType
	}{{docgen.PNG, TypePNG}, {docgen.JPEG, TypeJPEG}, {docgen.TIFF, TypeTIFF}, {docgen.HEIC, TypeHEIC}} {
		data, err := tools.Image(ctx, tc.format, 200, invoice)
		if err != nil {
			t.Fatal(err)
		}
		name := "src" + tc.format.Ext()
		dir := workDir(t, name, data)
		pages, err := x.Preview(ctx, dir, name, tc.typ)
		check(name, dir, pages, err, 1)
	}

	if _, err := x.Preview(ctx, workDir(t, "src.pdf", []byte("%PDF-1.4\nbroken")), "src.pdf", TypePDF); !errors.Is(err, ErrFailed) {
		t.Errorf("broken PDF: %v", err)
	}
}
