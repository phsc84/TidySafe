//go:build unix

package extract

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// wordTools stands in for the tools. Each ends as %NAME% says, after it has written its output.
const wordTools = `#!/bin/sh
case "$*" in
*pdfinfo*) printf 'Pages: 1\nEncrypted: yes (copy:no)\nPage    1 rot:  0\n'; %pdfinfo% ;;
*pdftotext*) printf '<page width="100" height="100"><word xMin="10" yMin="10" xMax="20" yMax="20">%TEXT%</word>' > words.html; %pdftotext% ;;
*pdftoppm*) : > page-1.png; %pdftoppm% ;;
*tesseract*) printf '1\t1\t0\t0\t0\t0\t0\t0\t100\t100\t-1\t\n5\t1\t1\t1\t1\t1\t50\t50\t10\t10\t90\tscanned\n' > words-1.tsv; %tesseract% ;;
esac
`

// What the tools say about the words is used only if each of them has ended well (C245).
func TestWordsWhenAToolFails(t *testing.T) {
	for _, c := range []struct{ name, text, tool, end, want string }{
		{name: "enough text", text: "long enough", want: "long enough"},
		{name: "little text", text: "short", want: "scanned"},
		{name: "little text, less by OCR", text: "nearly ten", want: "nearly ten"},
		{name: "copying refused", text: "long enough", tool: "pdftotext", end: "exit 3", want: "scanned"},
		{name: "no information", text: "long enough", tool: "pdfinfo", end: "exit 1"},
		{name: "text failed", text: "long enough", tool: "pdftotext", end: "exit 99"},
		{name: "text missing", text: "long enough", tool: "pdftotext", end: "rm words.html"},
		{name: "text too large", text: "long enough", tool: "pdftotext", end: fmt.Sprintf("dd if=/dev/zero of=words.html bs=1 count=1 seek=%d 2>/dev/null", maxWordsOutput)},
		{name: "text too slow", text: "long enough", tool: "pdftotext", end: "exec sleep 20"},
		{name: "image failed", text: "short", tool: "pdftoppm", end: "exit 1"},
		{name: "image missing", text: "short", tool: "pdftoppm", end: "rm page-1.png"},
		{name: "OCR failed", text: "short", tool: "tesseract", end: "exit 1"},
		{name: "OCR missing", text: "short", tool: "tesseract", end: "rm words-1.tsv"},
	} {
		t.Run(c.name, func(t *testing.T) {
			bin := t.TempDir()
			tool := func(name string) string {
				p := filepath.Join(bin, name)
				if err := os.WriteFile(p, nil, 0o700); err != nil {
					t.Fatal(err)
				}
				return p
			}
			script := strings.Replace(wordTools, "%TEXT%", c.text, 1)
			for _, name := range []string{"pdfinfo", "pdftotext", "pdftoppm", "tesseract"} {
				end := ":"
				if name == c.tool {
					end = c.end
				}
				script = strings.Replace(script, "%"+name+"%", end, 1)
			}
			self := tool("self")
			if err := os.WriteFile(self, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			minChars := 11
			if c.name == "little text, less by OCR" {
				minChars = 50
			}
			x := &Extractor{Runner: &Runner{Self: self, Timeout: 2 * time.Second}, Opts: Options{
				Tools:      Tools{Pdfinfo: tool("pdfinfo"), Pdftotext: tool("pdftotext"), Pdftoppm: tool("pdftoppm"), Tesseract: tool("tesseract")},
				OCREnabled: true, Languages: []string{"deu"}, DPI: 300, PDFTextMinChars: minChars}}
			pages, err := x.Words(context.Background(), t.TempDir(), "src.pdf", TypePDF)
			if c.want == "" {
				if !errors.Is(err, ErrFailed) || pages != nil {
					t.Errorf("%v, error %v; want ErrFailed", pages, err)
				}
				return
			}
			if err != nil || len(pages) != 1 || len(pages[0]) != 1 || pages[0][0].Text != c.want {
				t.Errorf("%v, error %v; want %q", pages, err, c.want)
			}
		})
	}
}
