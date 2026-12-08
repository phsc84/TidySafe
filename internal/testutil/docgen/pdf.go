// Package docgen generates synthetic documents for tests (SPEC §23.2): text PDFs, scanned PDFs
// (an image per page) and, together with the real tools on the Mac, raster images. Every value
// in them is fictitious (I14); IBANs come from the allowlist (bank code 99999).
//
// The PDF writer is deliberately small: PDF 1.4, one or more pages, the standard Helvetica font
// (not embedded, WinAnsiEncoding), or a DeviceGray image per page. That is enough for pdfinfo,
// pdftotext, pdftoppm and the OCR path.
package docgen

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"strings"
)

// pdfWriter assembles objects and the xref table.
type pdfWriter struct {
	buf     bytes.Buffer
	offsets []int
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

// winAnsi encodes text for a PDF string in WinAnsiEncoding: Latin-1 range as is, a few
// typographic characters mapped, everything else "?"; ( ) \ escaped.
func winAnsi(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '(' || r == ')' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '€':
			b.WriteString(`\200`)
		case r == '–':
			b.WriteString(`\226`)
		case r < 0x20:
			b.WriteByte(' ')
		case r < 0x80:
			b.WriteRune(r)
		case r <= 0xFF:
			fmt.Fprintf(&b, `\%03o`, r)
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}

// TextPDF returns a PDF with one page per element of pages; each page's text is split into lines
// at "\n" and set in 11 pt Helvetica from the top left.
func TextPDF(pages ...string) []byte {
	w := &pdfWriter{}
	w.buf.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	catalog := w.reserve()
	pagesObj := w.reserve()
	font := w.obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	var kids []string
	for _, text := range pages {
		var cs strings.Builder
		cs.WriteString("BT /F1 11 Tf 14 TL 56 780 Td\n")
		for _, line := range strings.Split(text, "\n") {
			fmt.Fprintf(&cs, "(%s) Tj T*\n", winAnsi(line))
		}
		cs.WriteString("ET")
		content := w.streamObj("", []byte(cs.String()))
		page := w.obj(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 %d 0 R >> >> /Contents %d 0 R >>",
			pagesObj, font, content))
		kids = append(kids, fmt.Sprintf("%d 0 R", page))
	}
	w.fill(pagesObj, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids)))
	w.fill(catalog, fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesObj))
	return w.finish(catalog)
}

// ImagePDF returns a "scanned" PDF: one page per image, each page showing only that image
// (DeviceGray, 8 bit, Flate), sized for dpi. It has no text layer, so extraction needs OCR.
func ImagePDF(dpi int, pages ...*image.Gray) []byte {
	w := &pdfWriter{}
	w.buf.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	catalog := w.reserve()
	pagesObj := w.reserve()
	var kids []string
	for _, img := range pages {
		b := img.Bounds()
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			zw.Write(img.Pix[(y-b.Min.Y)*img.Stride : (y-b.Min.Y)*img.Stride+b.Dx()])
		}
		zw.Close()
		xo := w.streamObj(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /FlateDecode",
			b.Dx(), b.Dy()), z.Bytes())
		wPt, hPt := float64(b.Dx())*72/float64(dpi), float64(b.Dy())*72/float64(dpi)
		content := w.streamObj("", []byte(fmt.Sprintf("q %.2f 0 0 %.2f 0 0 cm /Im1 Do Q", wPt, hPt)))
		page := w.obj(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /XObject << /Im1 %d 0 R >> >> /Contents %d 0 R >>",
			pagesObj, wPt, hPt, xo, content))
		kids = append(kids, fmt.Sprintf("%d 0 R", page))
	}
	w.fill(pagesObj, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids)))
	w.fill(catalog, fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesObj))
	return w.finish(catalog)
}
