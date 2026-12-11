// Package docgen generates synthetic documents for tests (SPEC §23.2): text PDFs, scanned PDFs
// (rasterized with the real tools, then re-embedded as images), PNG, JPEG, TIFF and HEIC, and a
// corpus of adversarial documents. Every value in them is fictitious (I14); IBANs come from the
// allowlist (bank code 99999).
//
// The PDF writer is deliberately small (C27): PDF 1.4, one or more pages, the standard Helvetica
// font (not embedded, WinAnsiEncoding) with a ToUnicode map for characters outside WinAnsi, or a
// DeviceGray image per page. That is enough for pdfinfo, pdftotext, pdftoppm and the OCR path.
// docgen runs no tools itself: os/exec stays in extract (§5.1), callers pass an Exec.
package docgen

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"strings"
	"unicode/utf16"
)

// pdfWriter assembles objects and the xref table.
type pdfWriter struct {
	buf     bytes.Buffer
	offsets []int
}

func newPDF() *pdfWriter {
	w := &pdfWriter{}
	w.buf.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	return w
}

func (w *pdfWriter) obj(body string) int {
	w.offsets = append(w.offsets, w.buf.Len())
	n := len(w.offsets)
	fmt.Fprintf(&w.buf, "%d 0 obj\n%s\nendobj\n", n, body)
	return n
}

func (w *pdfWriter) streamObj(dict string, data []byte) int {
	w.offsets = append(w.offsets, w.buf.Len())
	n := len(w.offsets)
	fmt.Fprintf(&w.buf, "%d 0 obj\n<< %s /Length %d >>\nstream\n", n, dict, len(data))
	w.buf.Write(data)
	w.buf.WriteString("\nendstream\nendobj\n")
	return n
}

// reserve allocates an object number to be written later with fill.
func (w *pdfWriter) reserve() int {
	w.offsets = append(w.offsets, -1)
	return len(w.offsets)
}

func (w *pdfWriter) fill(n int, body string) {
	w.offsets[n-1] = w.buf.Len()
	fmt.Fprintf(&w.buf, "%d 0 obj\n%s\nendobj\n", n, body)
}

func (w *pdfWriter) finish(root int) []byte {
	xref := w.buf.Len()
	fmt.Fprintf(&w.buf, "xref\n0 %d\n0000000000 65535 f \n", len(w.offsets)+1)
	for _, off := range w.offsets {
		fmt.Fprintf(&w.buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&w.buf, "trailer\n<< /Size %d /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(w.offsets)+1, root, xref)
	return w.buf.Bytes()
}

// pageTree writes the page tree and the catalog for the given page objects.
func (w *pdfWriter) pageTree(catalog, pagesObj int, pages []int) {
	kids := make([]string, len(pages))
	for i, p := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", p)
	}
	w.fill(pagesObj, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids)))
	w.fill(catalog, fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesObj))
}

// winAnsiHigh holds the WinAnsiEncoding codes 0x80–0x9F; 0xA0–0xFF equal Latin-1.
var winAnsiHigh = map[rune]byte{
	'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87, 'ˆ': 0x88,
	'‰': 0x89, 'Š': 0x8A, '‹': 0x8B, 'Œ': 0x8C, 'Ž': 0x8E, '‘': 0x91, '’': 0x92, '“': 0x93,
	'”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97, '˜': 0x98, '™': 0x99, 'š': 0x9A, '›': 0x9B,
	'œ': 0x9C, 'ž': 0x9E, 'Ÿ': 0x9F,
}

// freeCodes are byte codes WinAnsiEncoding leaves unused; they carry the characters outside
// WinAnsi (zero-width, bidi, Cyrillic, …) through the ToUnicode map. Helvetica has no glyph for
// them, so they are invisible on the page but present in the text layer.
var freeCodes = []byte{
	0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0B, 0x0C, 0x0E, 0x0F, 0x10, 0x11,
	0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1A, 0x1B, 0x1C, 0x1D, 0x1E, 0x1F,
	0x7F, 0x81, 0x8D, 0x8F, 0x90, 0x9D,
}

// MaxExtraRunes is the number of distinct characters outside WinAnsi one text PDF can carry;
// further ones are written as "?".
var MaxExtraRunes = len(freeCodes)

// fontEncoder maps text to single-byte codes of the document's one font.
type fontEncoder struct {
	extra map[rune]byte
	order []rune
}

func (e *fontEncoder) code(r rune) byte {
	switch {
	case r >= 0x20 && r < 0x7F, r >= 0xA0 && r <= 0xFF:
		return byte(r)
	case r < 0x20 || (r >= 0x7F && r < 0xA0):
		return ' ' // control characters: tabs and the like become spaces
	}
	if c, ok := winAnsiHigh[r]; ok {
		return c
	}
	if c, ok := e.extra[r]; ok {
		return c
	}
	if len(e.order) == len(freeCodes) {
		return '?'
	}
	if e.extra == nil {
		e.extra = map[rune]byte{}
	}
	c := freeCodes[len(e.order)]
	e.extra[r] = c
	e.order = append(e.order, r)
	return c
}

// literal returns s as the content of a PDF literal string.
func (e *fontEncoder) literal(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch c := e.code(r); {
		case c == '(' || c == ')' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20 || c >= 0x7F:
			fmt.Fprintf(&b, `\%03o`, c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// toUnicode returns the ToUnicode CMap for the extra codes (Poppler merges it with the
// encoding, so WinAnsi codes need no entry).
func (e *fontEncoder) toUnicode() []byte {
	var b bytes.Buffer
	b.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
		"/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n" +
		"1 begincodespacerange\n<00> <FF>\nendcodespacerange\n")
	fmt.Fprintf(&b, "%d beginbfchar\n", len(e.order)) // at most 35 < 100 entries per block
	for _, r := range e.order {
		fmt.Fprintf(&b, "<%02X> <", e.extra[r])
		for _, u := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&b, "%04X", u)
		}
		b.WriteString(">\n")
	}
	b.WriteString("endbfchar\nendcmap\nCMapName currentdict /CMap defineresource pop\nend\nend")
	return b.Bytes()
}

// Page layout of TextPDF: A4, 11 pt Helvetica, 14 pt leading from y = 780.
const (
	LinesPerPage = 52 // lines down to the bottom margin
	LineRunes    = 90 // longer lines are wrapped, so nothing runs off the page
)

// wrap splits text into lines at "\n" and wraps lines longer than LineRunes at the last space
// in their second half, or hard when there is none.
func wrap(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		r := []rune(line)
		for len(r) > LineRunes {
			cut, skip := LineRunes, 0
			for i := LineRunes; i > LineRunes/2; i-- {
				if r[i] == ' ' {
					cut, skip = i, 1
					break
				}
			}
			out = append(out, string(r[:cut]))
			r = r[cut+skip:]
		}
		out = append(out, string(r))
	}
	return out
}

// TextPDF returns a PDF with at least one page per element of pages: the text is split into
// lines at "\n", wrapped at LineRunes and set in Helvetica from the top left; after
// LinesPerPage lines it continues on a new page. Characters outside WinAnsi (up to
// MaxExtraRunes distinct ones) reach the text layer through a ToUnicode map.
func TextPDF(pages ...string) []byte {
	w := newPDF()
	catalog := w.reserve()
	pagesObj := w.reserve()
	font := w.reserve()
	enc := &fontEncoder{}
	var sheets [][]string
	for _, text := range pages {
		lines := wrap(text)
		for len(lines) > LinesPerPage {
			sheets = append(sheets, lines[:LinesPerPage])
			lines = lines[LinesPerPage:]
		}
		sheets = append(sheets, lines)
	}
	var kids []int
	for _, lines := range sheets {
		var cs strings.Builder
		cs.WriteString("BT /F1 11 Tf 14 TL 56 780 Td\n")
		for _, line := range lines {
			fmt.Fprintf(&cs, "(%s) Tj T*\n", enc.literal(line))
		}
		cs.WriteString("ET")
		content := w.streamObj("", []byte(cs.String()))
		kids = append(kids, w.obj(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 %d 0 R >> >> /Contents %d 0 R >>",
			pagesObj, font, content)))
	}
	toUni := ""
	if len(enc.order) > 0 {
		toUni = fmt.Sprintf(" /ToUnicode %d 0 R", w.streamObj("", enc.toUnicode()))
	}
	w.fill(font, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding"+toUni+" >>")
	w.pageTree(catalog, pagesObj, kids)
	return w.finish(catalog)
}

// ImagePDF returns a "scanned" PDF: one page per image, each page showing only that image
// (DeviceGray, 8 bit, Flate), sized for dpi. It has no text layer, so extraction needs OCR.
func ImagePDF(dpi int, pages ...*image.Gray) []byte {
	w := newPDF()
	catalog := w.reserve()
	pagesObj := w.reserve()
	var kids []int
	for _, img := range pages {
		b := img.Bounds()
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		for y := 0; y < b.Dy(); y++ {
			zw.Write(img.Pix[y*img.Stride : y*img.Stride+b.Dx()])
		}
		zw.Close()
		xo := w.streamObj(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /FlateDecode",
			b.Dx(), b.Dy()), z.Bytes())
		wPt, hPt := float64(b.Dx())*72/float64(dpi), float64(b.Dy())*72/float64(dpi)
		content := w.streamObj("", []byte(fmt.Sprintf("q %.2f 0 0 %.2f 0 0 cm /Im1 Do Q", wPt, hPt)))
		kids = append(kids, w.obj(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /XObject << /Im1 %d 0 R >> >> /Contents %d 0 R >>",
			pagesObj, wPt, hPt, xo, content)))
	}
	w.pageTree(catalog, pagesObj, kids)
	return w.finish(catalog)
}
