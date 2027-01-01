//go:build unix

package extract

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// protectedPDF stands in for the tools and a PDF that is protected against changes: pdftotext writes the
// beginning of the text and then ends as the line says. Runner.Self gets every tool as an argument.
const protectedPDF = `#!/bin/sh
case "$*" in
*pdfinfo*) printf 'Pages: 2\nEncrypted: yes (print:yes copy:no)\n' ;;
*pdftotext*) printf 'the beginning of the text' > out.txt; touch started; %END% ;;
*pdftoppm*) : > page-1.png ;;
*tesseract*) printf 'the whole text, read from the image' > out-1.txt ;;
esac
`

// Only a refusal to copy the text leads to text recognition. If pdftotext was broken off or failed, half a
// text is never taken for the whole one (§9.2, C246).
func TestProtectedPDFHalfRead(t *testing.T) {
	for _, c := range []struct {
		name, end, want string
		fails, cancel   bool
	}{
		{name: "read", end: "exit 0", want: "the beginning of the text"},
		{name: "copying refused", end: "exit 3", want: "the whole text, read from the image"},
		{name: "failed", end: "exit 99", fails: true},
		{name: "crashed", end: "kill -9 $$", fails: true},
		{name: "too slow", end: "exec sleep 20", fails: true},
		{name: "broken off for the user", end: "exec sleep 20", fails: true, cancel: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			bin, work := t.TempDir(), t.TempDir()
			tool := func(name string) string {
				p := filepath.Join(bin, name)
				if err := os.WriteFile(p, nil, 0o700); err != nil {
					t.Fatal(err)
				}
				return p
			}
			self := tool("self")
			if err := os.WriteFile(self, []byte(strings.Replace(protectedPDF, "%END%", c.end, 1)), 0o700); err != nil {
				t.Fatal(err)
			}
			x := &Extractor{Runner: &Runner{Self: self, Timeout: 2 * time.Second}, Opts: Options{
				Tools:      Tools{Pdfinfo: tool("pdfinfo"), Pdftotext: tool("pdftotext"), Pdftoppm: tool("pdftoppm"), Tesseract: tool("tesseract")},
				OCREnabled: true, Languages: []string{"deu"}, MaxPages: 10, DPI: 300, PDFTextMinChars: 10, TextHeadChars: 2000}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if c.cancel {
				x.Runner.Timeout = time.Minute
				go func() {
					for ctx.Err() == nil {
						if _, err := os.Stat(filepath.Join(work, "started")); err == nil {
							cancel()
						}
						time.Sleep(10 * time.Millisecond)
					}
				}()
			}
			f, err := x.Extract(ctx, work, "src.pdf", TypePDF)
			if c.fails {
				if !errors.Is(err, ErrFailed) {
					t.Errorf("text %q, error %v; want ErrFailed", f.Text, err)
				}
				return
			}
			if err != nil || f.Text != c.want {
				t.Errorf("text %q, error %v; want %q", f.Text, err, c.want)
			}
		})
	}
}
