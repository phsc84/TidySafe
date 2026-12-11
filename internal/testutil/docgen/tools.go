package docgen

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Exec runs tool with args in dir and returns an error when it fails. Tests on the Mac pass a
// wrapper around extract.Runner, so os/exec stays in extract (§5.1).
type Exec func(ctx context.Context, dir, tool string, args ...string) error

// Tools produce the fixtures that need the real tools (§23.2): scans rasterized with pdftoppm
// (the scanner substitute) and HEIC written by sips.
type Tools struct {
	Exec     Exec
	Pdftoppm string // e.g. /opt/homebrew/bin/pdftoppm
	Sips     string // /usr/bin/sips
}

// work runs fn in a fresh temporary directory and removes it afterwards.
func work[T any](fn func(dir string) (T, error)) (T, error) {
	dir, err := os.MkdirTemp("", "docgen-")
	if err != nil {
		var zero T
		return zero, err
	}
	defer os.RemoveAll(dir)
	return fn(dir)
}

// Rasterize renders every page of pdf to an 8-bit gray image at dpi.
func (t Tools) Rasterize(ctx context.Context, pdf []byte, dpi int) ([]*image.Gray, error) {
	return work(func(dir string) ([]*image.Gray, error) {
		if err := os.WriteFile(filepath.Join(dir, "src.pdf"), pdf, 0o600); err != nil {
			return nil, err
		}
		if err := t.Exec(ctx, dir, t.Pdftoppm, "-r", fmt.Sprint(dpi), "-gray", "-png", "src.pdf", "page"); err != nil {
			return nil, fmt.Errorf("docgen: pdftoppm: %w", err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		var names []string
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "page-") && strings.HasSuffix(e.Name(), ".png") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names) // pdftoppm pads the page numbers to the same width
		if len(names) == 0 {
			return nil, fmt.Errorf("docgen: pdftoppm wrote no pages")
		}
		var out []*image.Gray
		for _, n := range names {
			raw, err := os.ReadFile(filepath.Join(dir, n))
			if err != nil {
				return nil, err
			}
			img, err := png.Decode(bytes.NewReader(raw))
			if err != nil {
				return nil, fmt.Errorf("docgen: %s: %w", n, err)
			}
			out = append(out, toGray(img))
		}
		return out, nil
	})
}

// toGray converts img to 8-bit gray (Poppler may write -gray pages as RGBA).
func toGray(img image.Image) *image.Gray {
	if g, ok := img.(*image.Gray); ok && g.Rect.Min == (image.Point{}) {
		return g
	}
	g := image.NewGray(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(g, g.Bounds(), img, img.Bounds().Min, draw.Src)
	return g
}

// ScannedPDF returns a scanned PDF of the text pages: TextPDF, rasterized at dpi, re-embedded as
// images without a text layer (§23.2).
func (t Tools) ScannedPDF(ctx context.Context, dpi int, pages ...string) ([]byte, error) {
	imgs, err := t.Rasterize(ctx, TextPDF(pages...), dpi)
	if err != nil {
		return nil, err
	}
	return ImagePDF(dpi, imgs...), nil
}

// Image returns a photo-like image of text (its first page) in format f at dpi; HEIC is
// converted from PNG with sips.
func (t Tools) Image(ctx context.Context, f Format, dpi int, text string) ([]byte, error) {
	imgs, err := t.Rasterize(ctx, TextPDF(text), dpi)
	if err != nil {
		return nil, err
	}
	if f != HEIC {
		return Encode(f, imgs[0], dpi)
	}
	pngBytes, err := Encode(PNG, imgs[0], dpi)
	if err != nil {
		return nil, err
	}
	return t.HEIC(ctx, pngBytes)
}

// HEIC converts a PNG or JPEG to HEIC with sips.
func (t Tools) HEIC(ctx context.Context, src []byte) ([]byte, error) {
	return work(func(dir string) ([]byte, error) {
		if err := os.WriteFile(filepath.Join(dir, "in.png"), src, 0o600); err != nil {
			return nil, err
		}
		if err := t.Exec(ctx, dir, t.Sips, "-s", "format", "heic", "in.png", "--out", "out.heic"); err != nil {
			return nil, fmt.Errorf("docgen: sips: %w", err)
		}
		return os.ReadFile(filepath.Join(dir, "out.heic"))
	})
}
