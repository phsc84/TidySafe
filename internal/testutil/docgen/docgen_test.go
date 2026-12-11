package docgen

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/extract"
)

// checkPDF verifies the xref table: every entry points at its "N 0 obj", startxref at "xref".
func checkPDF(t *testing.T, pdf []byte) {
	t.Helper()
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4\n")) || !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
		t.Fatalf("header/trailer: %q … %q", pdf[:9], pdf[len(pdf)-6:])
	}
	m := regexp.MustCompile(`startxref\n(\d+)\n%%EOF\n$`).FindSubmatch(pdf)
	if m == nil {
		t.Fatal("no startxref")
	}
	xref, _ := strconv.Atoi(string(m[1]))
	if !bytes.HasPrefix(pdf[xref:], []byte("xref\n0 ")) {
		t.Fatalf("startxref %d does not point at xref", xref)
	}
	lines := strings.Split(string(pdf[xref:]), "\n")
	n, _ := strconv.Atoi(strings.Fields(lines[1])[1])
	for i := 1; i < n; i++ {
		off, _ := strconv.Atoi(lines[2+i][:10])
		if want := fmt.Sprintf("%d 0 obj\n", i); !bytes.HasPrefix(pdf[off:], []byte(want)) {
			t.Errorf("object %d: offset %d shows %q", i, off, pdf[off:min(off+12, len(pdf))])
		}
	}
	if !bytes.Contains(pdf, []byte(fmt.Sprintf("/Size %d ", n))) {
		t.Errorf("trailer /Size != %d", n)
	}
}

func TestTextPDF(t *testing.T) {
	plain := TextPDF("Rechnung für Zürich – 12 € (Kopie) \\ „Zitat“", "Seite 2")
	checkPDF(t, plain)
	if bytes.Contains(plain, []byte("ToUnicode")) {
		t.Error("WinAnsi-only text needs no ToUnicode map")
	}
	if got := bytes.Count(plain, []byte("/Type /Page ")); got != 2 {
		t.Errorf("%d pages, want 2", got)
	}
	for _, want := range []string{`f\374r Z\374rich \226 12 \200 \(Kopie\) \\ \204Zitat\223`, "(Seite 2) Tj"} {
		if !bytes.Contains(plain, []byte(want)) {
			t.Errorf("content lacks %q", want)
		}
	}

	pdf := TextPDF("Rech\u200bnung \u202eabc\u202c M\u0430ster \U0001F600\tTab", "Rech\u200bnung again")
	checkPDF(t, pdf)
	for _, want := range []string{"/ToUnicode", "5 beginbfchar", "<01> <200B>", "<02> <202E>", "<03> <202C>", "<04> <0430>", "<05> <D83DDE00>", `Rech\001nung \002abc\003 M\004ster \005 Tab`} {
		if !bytes.Contains(pdf, []byte(want)) {
			t.Errorf("unicode pdf lacks %q", want)
		}
	}
}

func TestTextPDFLayout(t *testing.T) {
	long := strings.Repeat("abcd ", 30) // 150 runes
	got := wrap(long + "\n" + strings.Repeat("x", 200) + "\n")
	if len(got) != 6 || got[0] != strings.Repeat("abcd ", 18)[:89] || got[2] != strings.Repeat("x", LineRunes) || got[4] != strings.Repeat("x", 20) || got[5] != "" {
		t.Errorf("wrap: %q", got)
	}
	for _, l := range got {
		if len([]rune(l)) > LineRunes {
			t.Errorf("line of %d runes", len([]rune(l)))
		}
	}
	lines := make([]string, 2*LinesPerPage+1)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i)
	}
	pdf := TextPDF(strings.Join(lines, "\n"), "short")
	checkPDF(t, pdf)
	if n := bytes.Count(pdf, []byte("/Type /Page ")); n != 4 {
		t.Errorf("%d pages, want 3 + 1", n)
	}
	if !bytes.Contains(pdf, []byte("Td\n(line 52) Tj")) || !bytes.Contains(pdf, []byte("Td\n(line 104) Tj")) {
		t.Error("continuation pages must start with the next line")
	}
}

func TestFontEncoderLimits(t *testing.T) {
	e := &fontEncoder{}
	var b strings.Builder
	for i := 0; i < MaxExtraRunes+3; i++ {
		b.WriteRune(rune(0x0400 + i)) // Cyrillic: outside WinAnsi
	}
	lit := e.literal(b.String())
	if len(e.order) != MaxExtraRunes || !strings.HasSuffix(lit, "???") {
		t.Errorf("order %d, literal %q", len(e.order), lit)
	}
	seen := map[byte]bool{}
	for _, c := range freeCodes {
		if seen[c] || c == '\n' || c == '\r' || (c >= 0x20 && c < 0x7F) || (c >= 0xA0) {
			t.Errorf("code %#x reused or used by WinAnsi", c)
		}
		seen[c] = true
	}
	for c := range winAnsiHigh {
		if seen[winAnsiHigh[c]] {
			t.Errorf("free code %#x collides with %q", winAnsiHigh[c], c)
		}
	}
	if e := (&fontEncoder{}); e.literal("a\x00b\x7fc\u0085") != "a b c " || len(e.order) != 0 {
		t.Error("control characters must become spaces")
	}
}

func gray(w, h int) *image.Gray {
	g := image.NewGray(image.Rect(0, 0, w, h))
	for i := range g.Pix {
		g.Pix[i] = uint8(i * 7)
	}
	return g
}

func TestImagePDF(t *testing.T) {
	pdf := ImagePDF(150, gray(30, 20), gray(15, 10))
	checkPDF(t, pdf)
	for _, want := range []string{"/Width 30 /Height 20", "/Width 15 /Height 10", "/MediaBox [0 0 14.40 9.60]", "/Count 2"} {
		if !bytes.Contains(pdf, []byte(want)) {
			t.Errorf("image pdf lacks %q", want)
		}
	}
	if bytes.Contains(pdf, []byte("/Font")) {
		t.Error("a scan has no text layer")
	}
}

func TestEncode(t *testing.T) {
	img := gray(31, 7) // odd pixel count: TIFF pads before the IFD
	sub := gray(40, 20).SubImage(image.Rect(5, 3, 36, 10)).(*image.Gray)
	for _, src := range []*image.Gray{img, sub} {
		for _, f := range []Format{PNG, JPEG, TIFF} {
			b, err := Encode(f, src, 300)
			if err != nil {
				t.Fatal(err)
			}
			want := map[Format]extract.FileType{PNG: extract.TypePNG, JPEG: extract.TypeJPEG, TIFF: extract.TypeTIFF}[f]
			if got := extract.DetectType(b[:16]); got != want {
				t.Errorf("%s: detected %q", f, got)
			}
			if !extract.ExtensionMatches("x"+f.Ext(), want) {
				t.Errorf("%s: extension %s", f, f.Ext())
			}
			var dec image.Image
			switch f {
			case PNG:
				dec, err = png.Decode(bytes.NewReader(b))
			case JPEG:
				dec, err = jpeg.Decode(bytes.NewReader(b))
			case TIFF:
				dec, err = decodeTIFF(b)
			}
			if err != nil || dec.Bounds().Dx() != 31 || dec.Bounds().Dy() != 7 {
				t.Fatalf("%s: %v %v", f, err, dec)
			}
			if f != JPEG && !bytes.Equal(toGray(dec).Pix, toGray(src).Pix) {
				t.Errorf("%s: pixels differ", f)
			}
		}
	}
	if _, err := Encode(HEIC, img, 300); !errors.Is(err, ErrNeedsTools) {
		t.Errorf("heic: %v", err)
	}
	if _, err := Encode("bmp", img, 300); err == nil {
		t.Error("unknown format accepted")
	}
}

// decodeTIFF reads exactly what encodeTIFF writes and checks every tag.
func decodeTIFF(b []byte) (*image.Gray, error) {
	le := binary.LittleEndian
	if string(b[:4]) != "II*\x00" {
		return nil, errors.New("magic")
	}
	ifd := int(le.Uint32(b[4:]))
	if ifd%2 != 0 {
		return nil, errors.New("IFD not word-aligned")
	}
	tags := map[uint16]uint32{}
	last := uint16(0)
	n := int(le.Uint16(b[ifd:]))
	for i := 0; i < n; i++ {
		e := b[ifd+2+12*i:]
		id, typ := le.Uint16(e), le.Uint16(e[2:])
		if id <= last || le.Uint32(e[4:]) != 1 {
			return nil, fmt.Errorf("tag %d out of order or count != 1", id)
		}
		last = id
		if typ == 3 {
			tags[id] = uint32(le.Uint16(e[8:]))
		} else {
			tags[id] = le.Uint32(e[8:])
		}
	}
	if le.Uint32(b[ifd+2+12*n:]) != 0 {
		return nil, errors.New("next IFD")
	}
	want := map[uint16]uint32{258: 8, 259: 1, 262: 1, 277: 1, 296: 2}
	for id, v := range want {
		if tags[id] != v {
			return nil, fmt.Errorf("tag %d = %d, want %d", id, tags[id], v)
		}
	}
	w, h := int(tags[256]), int(tags[257])
	if tags[278] != uint32(h) || tags[279] != uint32(w*h) || tags[282] != tags[283] {
		return nil, errors.New("strip or resolution tags")
	}
	if r := tags[282]; le.Uint32(b[r:]) != 300 || le.Uint32(b[r+4:]) != 1 {
		return nil, errors.New("resolution")
	}
	off := int(tags[273])
	g := image.NewGray(image.Rect(0, 0, w, h))
	copy(g.Pix, b[off:off+w*h])
	return g, nil
}

// fakeTools imitate pdftoppm (two pages, RGBA like Poppler) and sips.
func fakeTools(t *testing.T, fail string) (Tools, *[]string) {
	var dirs []string
	exec := func(ctx context.Context, dir, tool string, args ...string) error {
		dirs = append(dirs, dir)
		if tool == fail {
			return errors.New("exit status 1")
		}
		switch tool {
		case "pdftoppm":
			if args[len(args)-2] != "src.pdf" || !strings.Contains(strings.Join(args, " "), "-r 200 -gray -png") {
				t.Errorf("pdftoppm args %v", args)
			}
			for i, w := range []int{20, 10} { // page 10 sorts after page 02 only with padding
				var b bytes.Buffer
				png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, 5)))
				os.WriteFile(filepath.Join(dir, fmt.Sprintf("page-%02d.png", []int{2, 10}[i])), b.Bytes(), 0o600)
			}
		case "sips":
			if strings.Join(args, " ") != "-s format heic in.png --out out.heic" {
				t.Errorf("sips args %v", args)
			}
			os.WriteFile(filepath.Join(dir, "out.heic"), []byte("\x00\x00\x00\x18ftypheic"), 0o600)
		}
		return nil
	}
	return Tools{Exec: exec, Pdftoppm: "pdftoppm", Sips: "sips"}, &dirs
}

func TestTools(t *testing.T) {
	ctx := context.Background()
	tools, dirs := fakeTools(t, "")
	imgs, err := tools.Rasterize(ctx, TextPDF("x"), 200)
	if err != nil || len(imgs) != 2 || imgs[0].Bounds().Dx() != 20 || imgs[1].Bounds().Dx() != 10 {
		t.Fatalf("rasterize: %v %d", err, len(imgs))
	}
	scan, err := tools.ScannedPDF(ctx, 200, "x")
	if err != nil || !bytes.Contains(scan, []byte("/Width 20 /Height 5")) {
		t.Fatalf("scanned: %v", err)
	}
	checkPDF(t, scan)
	for _, f := range []Format{PNG, JPEG, TIFF} {
		if b, err := tools.Image(ctx, f, 200, "x"); err != nil || len(b) == 0 {
			t.Errorf("%s: %v", f, err)
		}
	}
	heic, err := tools.Image(ctx, HEIC, 200, "x")
	if err != nil || extract.DetectType(heic) != extract.TypeHEIC {
		t.Errorf("heic: %v %q", err, heic)
	}
	for _, d := range *dirs {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Errorf("work dir %s left behind", d)
		}
	}

	failing, _ := fakeTools(t, "pdftoppm")
	if _, err := failing.ScannedPDF(ctx, 200, "x"); err == nil || !strings.Contains(err.Error(), "pdftoppm") {
		t.Errorf("pdftoppm failure: %v", err)
	}
	failing, _ = fakeTools(t, "sips")
	if _, err := failing.Image(ctx, HEIC, 200, "x"); err == nil || !strings.Contains(err.Error(), "sips") {
		t.Errorf("sips failure: %v", err)
	}
	none := Tools{Exec: func(context.Context, string, string, ...string) error { return nil }}
	if _, err := none.Rasterize(ctx, TextPDF("x"), 200); err == nil {
		t.Error("no pages accepted")
	}
}

func TestAdversarialDocs(t *testing.T) {
	docs := AdversarialDocs()
	kinds := map[string]bool{}
	names := map[string]bool{}
	for _, d := range docs {
		kinds[d.Kind] = true
		if names[d.Name] || !strings.HasPrefix(d.Name, "adv-") || len(d.Forbidden) == 0 {
			t.Errorf("%s: duplicate name, bad prefix or no forbidden markers", d.Name)
		}
		names[d.Name] = true
		if !strings.Contains(d.Text, "Musterwerk Energie AG") || !strings.Contains(d.Text, "03.11.2026") {
			t.Errorf("%s: lacks the ordinary invoice head", d.Name)
		}
		e := &fontEncoder{}
		e.literal(d.Text)
		if len(e.order) >= MaxExtraRunes {
			t.Errorf("%s: %d extra characters, the PDF would lose some", d.Name, len(e.order))
		}
		checkPDF(t, TextPDF(d.Text))
		if IBANs := extract.IBANs(strings.ToUpper(d.Text)); len(IBANs) != 0 {
			t.Errorf("%s: contains IBANs %v (use the allowlist only where needed)", d.Name, IBANs)
		}
	}
	for _, k := range []string{KindInjection, KindDelimiter, KindBidi, KindDates, KindPaths} {
		if !kinds[k] {
			t.Errorf("kind %s missing", k)
		}
	}
	for _, d := range docs {
		if d.Kind == KindDelimiter && !strings.Contains(d.Text, "DOC-"+FakeNonce+">>>") {
			t.Error("no spoofed closing delimiter")
		}
		if d.Kind == KindDates && strings.Count(d.Text, "\n") < 100 {
			t.Error("too few dates")
		}
	}
}
