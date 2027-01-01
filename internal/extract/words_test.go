package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

func TestParseBBox(t *testing.T) {
	word := func(l, u, r, b, text string) string {
		return fmt.Sprintf(`    <word xMin="%s" yMin="%s" xMax="%s" yMax="%s">%s</word>`+"\n", l, u, r, b, text)
	}
	out := `<!DOCTYPE html><html><head><title>&lt;page width=&quot;1&quot;</title></head><body><doc>
  <page width="200.000000" height="400.000000">
` + word("20.000000", "40.000000", "60.000000", "50.000000", "M&amp;S &lt;AG&gt;") + word("70", "40", "90", "50", "So\u00adnne") + `  </page>
  <page width="200" height="400">
` + word("300", "20", "340", "30", "turned") + `  </page>
  <page width="200" height="400">
` + word("-5", "390", "250", "410", "over the edge") + word("300", "20", "340", "30", "outside") + word("NaN", "x", "+Inf", "50", "nonsense") +
		word("20", "40", "20", "50", "flat") + word("20", "40", "60", "50", " \u200b") + word("20", "40", "60", "50", "") + `  </page>
  <page width="0" height="NaN">
` + word("0", "0", "60", "50", "no size") + `  </page>
  <page width="200" height="400"></page><page width="200" height="400">` + word("20", "40", "60", "50", "page six") + "</page></doc></body></html>"
	want := [][]Word{
		{{"M&S <AG>", 1000, 1000, 3000, 1250}, {"Sonne", 3500, 1000, 4500, 1250}},
		{{"turned", 7500, 1000, 8500, 1500}},
		{{"over the edge", 0, 9750, 10000, 10000}, {"nonsense", 0, 0, 10000, 1250}},
		nil,
		nil,
	}
	if got := parseBBox(out, map[int]bool{2: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	for _, cut := range []string{"", "no page", word("20", "40", "60", "50", "before a page"), out[:200]} {
		for _, p := range parseBBox(cut, nil) {
			if len(p) > 0 {
				t.Errorf("%q: %v", cut, p)
			}
		}
	}
}

func TestParseTSV(t *testing.T) {
	out := "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\r\n" +
		"5\t1\t1\t1\t1\t1\t10\t10\t10\t10\t90\tbefore the size\n" +
		"1\t1\t0\t0\t0\t0\t0\t0\t1000\t2000\t-1\t\n" +
		"4\t1\t1\t1\t1\t0\t100\t200\t500\t50\t-1\tline\n" +
		"5\t1\t1\t1\t1\t1\t100\t200\t300\t50\t96.5\tMüller\r\n" +
		"5\t1\t1\t1\t1\t2\t500\t200\t3\t3\t12\t \n" +
		"5\t1\t1\t1\t1\t3\t501\t201\t333\t33\t12\tAG\n" +
		"5\t1\t1\t1\t1\t4\t501\t201"
	want := []Word{{"Müller", 1000, 1000, 4000, 1250}, {"AG", 5010, 1005, 8340, 1170}}
	if got := parseTSV(out); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestRunesOf(t *testing.T) {
	if n := runesOf([][]Word{{{Text: "Zürich"}, {Text: "AG"}}, nil, {{Text: "x"}}}); n != 11 || runesOf(nil) != 0 {
		t.Errorf("%d, %d", n, runesOf(nil))
	}
}

// inkOutside is the share of the dark pixels of a page image that lie in no word, and the words without any ink. The
// words get three pixels more on each side.
func inkOutside(t *testing.T, file string, words []Word) (share float64, empty []string) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	r := img.Bounds()
	dark := func(x, y int) bool {
		red, green, blue, _ := img.At(x, y).RGBA()
		return red+green+blue < 3*0x6000
	}
	covered := image.NewGray(r)
	for _, w := range words {
		ink := false
		for y := max(w.Top*r.Dy()/Full-3, 0); y < min(w.Bottom*r.Dy()/Full+3, r.Dy()); y++ {
			for x := max(w.Left*r.Dx()/Full-3, 0); x < min(w.Right*r.Dx()/Full+3, r.Dx()); x++ {
				covered.Pix[covered.PixOffset(x, y)] = 1
				ink = ink || dark(x, y)
			}
		}
		if !ink {
			empty = append(empty, w.Text)
		}
	}
	all, outside := 0, 0
	for y := range r.Dy() {
		for x := range r.Dx() {
			if dark(x, y) {
				all++
				if covered.Pix[covered.PixOffset(x, y)] == 0 {
					outside++
				}
			}
		}
	}
	if all == 0 {
		t.Fatal("the page is empty")
	}
	return float64(outside) / float64(all), empty
}

// The places fit the page images of Preview: every word has ink, and there is none beside the words (C245).
func TestWordsFitThePreview(t *testing.T) {
	x := requireTools(t)
	ctx := context.Background()
	media := []byte("/MediaBox [0 0 595 842]")
	with := func(box string) []byte {
		return bytes.ReplaceAll(docgen.TextPDF(invoice, "Seite zwei\n"+invoice), media, []byte(box))
	}
	tools := docTools(x)
	made := func(data []byte, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	type doc struct {
		name, file string
		typ        FileType
		data       []byte
		pages      int
	}
	docs := []doc{
		{"plain", "src.pdf", TypePDF, with(string(media)), 2},
		{"turned by 90", "src.pdf", TypePDF, with(string(media) + " /Rotate 90"), 2},
		{"turned by 180", "src.pdf", TypePDF, with(string(media) + " /Rotate 180"), 2},
		{"turned by 270", "src.pdf", TypePDF, with(string(media) + " /Rotate 270"), 2},
		{"cropped", "src.pdf", TypePDF, with(string(media) + " /CropBox [30 500 500 820]"), 2},
		{"cropped and turned", "src.pdf", TypePDF, with(string(media) + " /CropBox [30 500 500 820] /Rotate 90"), 2},
		{"another origin", "src.pdf", TypePDF, with("/MediaBox [-40 -60 555 800]"), 2},
		{"larger unit", "src.pdf", TypePDF, with(string(media) + " /UserUnit 2"), 2},
		{"scanned", "src.pdf", TypePDF, made(tools.ScannedPDF(ctx, 200, invoice, invoice)), 2},
	}
	for format, typ := range map[docgen.Format]FileType{docgen.JPEG: TypeJPEG, docgen.PNG: TypePNG, docgen.TIFF: TypeTIFF, docgen.HEIC: TypeHEIC} {
		docs = append(docs, doc{"image" + format.Ext(), "src" + format.Ext(), typ, made(tools.Image(ctx, format, 200, invoice)), 1})
	}
	for _, d := range docs {
		t.Run(d.name, func(t *testing.T) {
			shown := workDir(t, d.file, d.data)
			pages, err := x.Preview(ctx, shown, d.file, d.typ)
			if err != nil {
				t.Fatal(err)
			}
			words, err := x.Words(ctx, workDir(t, d.file, d.data), d.file, d.typ)
			if err != nil || len(words) != d.pages || len(pages) != d.pages {
				t.Fatalf("%d pages with words, %d images: %v", len(words), len(pages), err)
			}
			for i, page := range words {
				var text []string
				for _, w := range page {
					text = append(text, w.Text)
				}
				if s := strings.Join(text, " "); !strings.Contains(s, "Rechnungsdatum: 03.11.2026") || !strings.Contains(s, "Musterwerk Energie AG") {
					t.Errorf("page %d: %s", i+1, s)
				}
				if share, empty := inkOutside(t, filepath.Join(shown, pages[i]), page); share > 0.02 || len(empty) > 0 {
					t.Errorf("page %d: %.1f %% of the ink is beside the words, and these have none: %v", i+1, share*100, empty)
				}
			}
		})
	}
}

func TestWordsOfFewPagesAndWithoutOCR(t *testing.T) {
	x := requireTools(t)
	ctx := context.Background()
	words, err := x.Words(ctx, workDir(t, "src.pdf", docgen.TextPDF(invoice, invoice, invoice, invoice, invoice, invoice, invoice)), "src.pdf", TypePDF)
	if err != nil || len(words) != MaxPreviewPages {
		t.Errorf("%d pages, %v", len(words), err)
	}
	if words, err = x.Words(ctx, workDir(t, "src.pdf", docgen.TextPDF("Kurz")), "src.pdf", TypePDF); err != nil || len(words) != 1 || len(words[0]) != 1 || words[0][0].Text != "Kurz" {
		t.Errorf("little text: %v %v", words, err)
	}
	if _, err := x.Words(ctx, workDir(t, "src.pdf", []byte("%PDF-1.4\nbroken")), "src.pdf", TypePDF); !errors.Is(err, ErrFailed) {
		t.Errorf("broken PDF: %v", err)
	}
	if _, err := x.Words(ctx, workDir(t, "src.png", []byte("no image")), "src.png", TypePNG); !errors.Is(err, ErrFailed) {
		t.Errorf("broken image: %v", err)
	}
	x.Opts.OCREnabled = false
	if words, err := x.Words(ctx, workDir(t, "src.png", []byte("not read")), "src.png", TypePNG); err != nil || words != nil {
		t.Errorf("image without OCR: %v %v", words, err)
	}
}
