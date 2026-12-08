package extract

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

func TestParsePDFInfo(t *testing.T) {
	out := []byte("Title:          x\nPages:          3\nEncrypted:      yes (print:yes copy:no change:no addNotes:no)\nPage size: 595 x 842 pts\n")
	if i := ParsePDFInfo(out); i.Pages != 3 || !i.Encrypted {
		t.Errorf("%+v", i)
	}
	if i := ParsePDFInfo([]byte("Pages: 1\nEncrypted: no\n")); i.Pages != 1 || i.Encrypted {
		t.Errorf("%+v", i)
	}
}

func TestPageImagesOrder(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"page-10.png", "page-02.png", "page-01.png", "page-3.png", "other.png"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o600)
	}
	got, err := pageImages(dir)
	if err != nil || strings.Join(got, ",") != "page-01.png,page-02.png,page-3.png,page-10.png" {
		t.Errorf("%v %v", got, err)
	}
	if _, err := pageImages(t.TempDir()); !errors.Is(err, ErrFailed) {
		t.Errorf("no pages: %v", err)
	}
}

func TestCacheText(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache", "text")
	id := strings.Repeat("ab", 32)
	if err := CacheText(dir, id, "Rechnung Müller"); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(filepath.Join(dir, id+".txt.gz"))
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(zr)
	if string(b) != "Rechnung Müller" {
		t.Errorf("cache = %q", b)
	}
	if err := CacheText(dir, "../escape", "x"); err == nil {
		t.Error("invalid file_id accepted")
	}
}

// --- with the real tools (Mac) ---

const brew = "/opt/homebrew/bin/"

func requireTools(t *testing.T) *Extractor {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("extraction needs Poppler, Tesseract and sips on the Mac (SPEC D7)")
	}
	for _, tool := range []string{"pdfinfo", "pdftotext", "pdftoppm", "tesseract"} {
		if _, err := os.Stat(brew + tool); err != nil {
			t.Fatalf("%s missing: brew install poppler tesseract tesseract-lang (App. J.1 step 1)", brew+tool)
		}
	}
	x := &Extractor{
		Runner: testRunner(t),
		Opts: Options{
			Tools:      Tools{Pdfinfo: brew + "pdfinfo", Pdftotext: brew + "pdftotext", Pdftoppm: brew + "pdftoppm", Tesseract: brew + "tesseract", Sips: "/usr/bin/sips"},
			OCREnabled: true, Languages: []string{"deu", "eng"}, MaxPages: 10, DPI: 300, PDFTextMinChars: 80, TextHeadChars: 2000,
		},
	}
	x.Runner.Timeout = 120e9
	x.Runner.CPUSeconds = 120
	x.Runner.FileSizeBytes = ToolFileSize
	return x
}

var invoice = "Musterwerk Energie AG\nIndustriestrasse 1, 9490 Musterdorf\nRechnung Nr. 2026-11-4711\n" +
	"Rechnungsdatum: 03.11.2026\nStromlieferung Oktober 2026 für Zürich\nTotal zu bezahlen CHF 123.45\n" +
	"Zahlbar bis 03.12.2026 auf IBAN " + spacedIBAN(validIBANs[2])

func spacedIBAN(s string) string {
	var parts []string
	for i := 0; i < len(s); i += 4 {
		parts = append(parts, s[i:min(i+4, len(s))])
	}
	return strings.Join(parts, " ")
}

// workDir writes src into a fresh per-file directory, as the pipeline does.
func workDir(t *testing.T, name string, data []byte) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// rasterize renders a text PDF to a gray page image with pdftoppm (the scanner substitute).
func rasterize(t *testing.T, x *Extractor, pdf []byte) (*image.Gray, []byte) {
	t.Helper()
	dir := workDir(t, "src.pdf", pdf)
	if _, err := x.run(context.Background(), dir, x.Opts.Tools.Pdftoppm, "-r", "300", "-gray", "-png", "-f", "1", "-l", "1", "src.pdf", "page"); err != nil {
		t.Fatal(err)
	}
	pages, err := pageImages(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, pages[0]))
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	// Poppler may write the -gray page as RGBA; convert it to 8-bit gray for ImagePDF.
	g := image.NewGray(img.Bounds())
	draw.Draw(g, g.Bounds(), img, img.Bounds().Min, draw.Src)
	return g, raw
}

func checkInvoice(t *testing.T, name string, f Facts, ocr bool) {
	t.Helper()
	low := strings.ToLower(f.Text)
	for _, want := range []string{"musterwerk", "rechnungsdatum", "03.11.2026", "123.45"} {
		if !strings.Contains(low, want) {
			t.Errorf("%s: text lacks %q:\n%s", name, want, f.Text)
		}
	}
	if f.OCRUsed != ocr {
		t.Errorf("%s: OCRUsed = %v, want %v", name, f.OCRUsed, ocr)
	}
	if len(f.IBANs) != 1 || f.IBANs[0] != validIBANs[2] {
		t.Errorf("%s: IBANs = %v", name, f.IBANs)
	}
	if f.TextHead == "" || len(f.TextHead) > len(f.Text) {
		t.Errorf("%s: text_head %q", name, f.TextHead)
	}
}

func TestExtractTextPDF(t *testing.T) {
	x := requireTools(t)
	dir := workDir(t, "src.pdf", docgen.TextPDF(invoice, "Seite 2"))
	f, err := x.Extract(context.Background(), dir, "src.pdf", TypePDF)
	if err != nil {
		t.Fatal(err)
	}
	checkInvoice(t, "text pdf", f, false)
	if f.PageCount != 2 || !strings.Contains(f.Text, "für Zürich") {
		t.Errorf("pages %d, umlauts: %q", f.PageCount, f.Text)
	}
}

func TestExtractScannedAndImages(t *testing.T) {
	x := requireTools(t)
	ctx := context.Background()
	img, pngBytes := rasterize(t, x, docgen.TextPDF(invoice))

	f, err := x.Extract(ctx, workDir(t, "src.pdf", docgen.ImagePDF(300, img)), "src.pdf", TypePDF)
	if err != nil {
		t.Fatal(err)
	}
	checkInvoice(t, "scanned pdf", f, true)

	f, err = x.Extract(ctx, workDir(t, "src.png", pngBytes), "src.png", TypePNG)
	if err != nil {
		t.Fatal(err)
	}
	checkInvoice(t, "png", f, true)

	var jb bytes.Buffer
	jpeg.Encode(&jb, img, &jpeg.Options{Quality: 90})
	f, err = x.Extract(ctx, workDir(t, "src.jpg", jb.Bytes()), "src.jpg", TypeJPEG)
	if err != nil {
		t.Fatal(err)
	}
	checkInvoice(t, "jpeg", f, true)

	// TIFF and HEIC are produced with sips from the PNG.
	for _, tc := range []struct {
		format, name string
		typ          FileType
	}{{"tiff", "src.tif", TypeTIFF}, {"heic", "src.heic", TypeHEIC}} {
		dir := workDir(t, "in.png", pngBytes)
		if _, err := x.run(ctx, dir, "/usr/bin/sips", "-s", "format", tc.format, "in.png", "--out", tc.name); err != nil {
			t.Fatalf("sips %s: %v", tc.format, err)
		}
		head, _ := os.ReadFile(filepath.Join(dir, tc.name))
		if DetectType(head[:16]) != tc.typ {
			t.Fatalf("%s: magic says %q", tc.name, DetectType(head[:16]))
		}
		f, err = x.Extract(ctx, dir, tc.name, tc.typ)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		checkInvoice(t, tc.format, f, true)
	}

	// OCR disabled: a scanned PDF yields (almost) no text and no OCR.
	x.Opts.OCREnabled = false
	f, err = x.Extract(ctx, workDir(t, "src.pdf", docgen.ImagePDF(300, img)), "src.pdf", TypePDF)
	if err != nil || f.OCRUsed || strings.Contains(strings.ToLower(f.Text), "musterwerk") {
		t.Errorf("OCR disabled: %v %q %v", f.OCRUsed, f.Text, err)
	}
}

func TestExtractFailures(t *testing.T) {
	x := requireTools(t)
	ctx := context.Background()
	_, err := x.Extract(ctx, workDir(t, "src.pdf", []byte("%PDF-1.4\nnot really a pdf\n")), "src.pdf", TypePDF)
	if !errors.Is(err, ErrFailed) {
		t.Errorf("corrupt pdf: %v, want ErrFailed", err)
	}
	_, err = x.Extract(ctx, workDir(t, "src.png", []byte("\x89PNG\r\n\x1a\nbroken")), "src.png", TypePNG)
	if !errors.Is(err, ErrFailed) {
		t.Errorf("corrupt png: %v, want ErrFailed", err)
	}
	v := x.DetectVersions(ctx, t.TempDir())
	if v["pdftotext"] == "unknown" || v["tesseract"] == "unknown" {
		t.Errorf("versions: %v", v)
	}
}
