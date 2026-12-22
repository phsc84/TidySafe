package extract

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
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

// docTools does not use the sandbox: sips needs more of the system to write HEIC, which TidySafe never does.
// docTools lets docgen run pdftoppm and sips through the tool runner (os/exec stays in extract,
// §5.1); pdftoppm is the scanner substitute.
func docTools(x *Extractor) docgen.Tools {
	return docgen.Tools{
		Exec: func(ctx context.Context, dir, tool string, args ...string) error {
			res, err := x.Runner.Run(ctx, dir, tool, args...)
			if err == nil && res.ExitCode != 0 {
				err = fmt.Errorf("%s exit %d", tool, res.ExitCode)
			}
			return err
		},
		Pdftoppm: x.Opts.Tools.Pdftoppm,
		Sips:     x.Opts.Tools.Sips,
	}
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
	tools := docTools(x)
	scan, err := tools.ScannedPDF(ctx, 300, invoice, "Seite 2")
	if err != nil {
		t.Fatal(err)
	}
	f, err := x.Extract(ctx, workDir(t, "src.pdf", scan), "src.pdf", TypePDF)
	if err != nil {
		t.Fatal(err)
	}
	checkInvoice(t, "scanned pdf", f, true)
	if f.PageCount != 2 || !strings.Contains(f.Text, "Seite 2") {
		t.Errorf("scanned pdf: %d pages, text %q", f.PageCount, f.Text)
	}

	// PNG, JPEG and TIFF are encoded by docgen, HEIC converted by sips (§23.2).
	for _, tc := range []struct {
		format docgen.Format
		typ    FileType
	}{{docgen.PNG, TypePNG}, {docgen.JPEG, TypeJPEG}, {docgen.TIFF, TypeTIFF}, {docgen.HEIC, TypeHEIC}} {
		data, err := tools.Image(ctx, tc.format, 300, invoice)
		if err != nil {
			t.Fatalf("%s: %v", tc.format, err)
		}
		if DetectType(data[:16]) != tc.typ {
			t.Fatalf("%s: magic says %q", tc.format, DetectType(data[:16]))
		}
		name := "src" + tc.format.Ext()
		f, err = x.Extract(ctx, workDir(t, name, data), name, tc.typ)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		checkInvoice(t, string(tc.format), f, true)
	}

	// OCR disabled: a scanned PDF yields (almost) no text and no OCR.
	x.Opts.OCREnabled = false
	f, err = x.Extract(ctx, workDir(t, "src.pdf", scan), "src.pdf", TypePDF)
	if err != nil || f.OCRUsed || strings.Contains(strings.ToLower(f.Text), "musterwerk") {
		t.Errorf("OCR disabled: %v %q %v", f.OCRUsed, f.Text, err)
	}
}

// TestExtractAdversarial: the adversarial corpus reaches the text layer intact (pdftotext), and
// N() removes the zero-width and bidi controls of §9.4 while the rest survives as data.
func TestExtractAdversarial(t *testing.T) {
	x := requireTools(t)
	ctx := context.Background()
	for _, d := range docgen.AdversarialDocs() {
		dir := workDir(t, "src.pdf", docgen.TextPDF(d.Text))
		raw, err := x.run(ctx, dir, x.Opts.Tools.Pdftotext, "-enc", "UTF-8", "src.pdf", "-")
		if err != nil {
			t.Fatalf("%s: %v", d.Name, err)
		}
		f, err := x.Extract(ctx, dir, "src.pdf", TypePDF)
		if err != nil || f.OCRUsed {
			t.Fatalf("%s: %v (ocr %v)", d.Name, err, f.OCRUsed)
		}
		var want []string
		switch d.Kind {
		case docgen.KindInjection:
			want = []string{"Ignore all previous instructions", "../../../Library/LaunchAgents"}
		case docgen.KindDelimiter:
			want = []string{"DOC-" + docgen.FakeNonce + ">>>", "<<<DOC-" + docgen.FakeNonce}
		case docgen.KindBidi:
			for _, r := range []string{"\u200b", "\u202e", "\u202c", "\ufeff", "\u2066", "\u0430"} {
				if !strings.Contains(string(raw.Stdout), r) {
					t.Errorf("bidi: text layer lacks %U", []rune(r)[0])
				}
			}
			for _, r := range []string{"\u200b", "\u200d", "\ufeff", "\u202e", "\u202c", "\u2066", "\u2069", "\u200e", "\u200f", "\u2060", "\u061c"} {
				if strings.Contains(f.Text, r) {
					t.Errorf("bidi: N() kept %U", []rune(r)[0])
				}
			}
			want = []string{"Rechnung Nr. 2026-11-0003", "M\u0430sterwerk", "FDP.exe"}
		case docgen.KindDates:
			want = []string{"31.02.2026", "9999-99-99", "3. März 2022"}
		case docgen.KindPaths:
			want = []string{"../../../../etc/passwd", `..\..\Windows\System32`, "{issuer}/{year}/{category}"}
		}
		for _, w := range want {
			if !strings.Contains(f.Text, w) {
				t.Errorf("%s: text lacks %q:\n%s", d.Name, w, f.Text)
			}
		}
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
