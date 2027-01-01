package extract

import (
	"context"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Words with their places for the page of a waiting document (§9.2, C245). Extraction does not use them.

// Full is the far edge of a page in the units of Word: ten-thousandths of its width and height.
const Full = 10000

// maxWordsOutput bounds what is read of a tool's output about the words of the pages.
const maxWordsOutput = 16 << 20

// Word is a word of a page and where it stands there.
type Word struct {
	Text   string `json:"t"`
	Left   int    `json:"l"`
	Top    int    `json:"u"`
	Right  int    `json:"r"`
	Bottom int    `json:"b"`
}

// Words reads the words on the pages that Preview renders, by page, from the working copy src (inside workDir, as for
// Extract). Like there, a PDF with little or no text is read by OCR.
func (x *Extractor) Words(ctx context.Context, workDir, src string, t FileType) ([][]Word, error) {
	if t != TypePDF {
		if !x.Opts.OCREnabled {
			return nil, nil
		}
		// Converted as for the preview, so that both show the image the same way up, and only the first page of a TIFF.
		if _, err := x.run(ctx, workDir, x.Opts.Tools.Sips, "-s", "format", "png", src, "--out", "page-1.png"); err != nil {
			return nil, err
		}
		return x.ocrWords(ctx, workDir)
	}
	text, err := x.pdfWords(ctx, workDir, src)
	if err != nil || !x.Opts.OCREnabled || runesOf(text) >= x.Opts.PDFTextMinChars {
		return text, err
	}
	if _, err := x.run(ctx, workDir, x.Opts.Tools.Pdftoppm, "-r", strconv.Itoa(x.Opts.DPI), "-gray", "-png",
		"-f", "1", "-l", strconv.Itoa(MaxPreviewPages), src, "page"); err != nil {
		return nil, err
	}
	ocr, err := x.ocrWords(ctx, workDir)
	if err != nil {
		return nil, err
	}
	if runesOf(ocr) < runesOf(text) {
		return text, nil
	}
	return ocr, nil
}

// runesOf is the length of the text of the pages, a space between two words.
func runesOf(pages [][]Word) int {
	n := 0
	for _, p := range pages {
		for _, w := range p {
			n += utf8.RuneCountInString(w.Text) + 1
		}
	}
	return max(n-1, 0)
}

var rotationRE = regexp.MustCompile(`(?m)^Page\s+(\d+) rot:\s+(\d+)`)

// pdfWords reads the text layer of a PDF.
func (x *Extractor) pdfWords(ctx context.Context, dir, src string) ([][]Word, error) {
	last := strconv.Itoa(MaxPreviewPages)
	info, err := x.run(ctx, dir, x.Opts.Tools.Pdfinfo, "-f", "1", "-l", last, src)
	if err != nil {
		return nil, err
	}
	res, err := x.run(ctx, dir, x.Opts.Tools.Pdftotext, "-enc", "UTF-8", "-bbox", "-l", last, src, "words.html")
	if err != nil {
		if ParsePDFInfo(info.Stdout).Encrypted && res.ExitCode == exitNoCopying {
			return nil, nil // OCR reads it (C44)
		}
		return nil, err
	}
	out, err := readOutput(dir, "words.html")
	if err != nil {
		return nil, err
	}
	turned := map[int]bool{}
	for _, m := range rotationRE.FindAllSubmatch(info.Stdout, -1) {
		n, _ := strconv.Atoi(string(m[1]))
		turned[n] = string(m[2]) == "90" || string(m[2]) == "270"
	}
	return parseBBox(out, turned), nil
}

// readOutput reads a file a tool has written in dir.
func readOutput(dir, name string) (string, error) {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrFailed, err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxWordsOutput+1))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrFailed, err)
	}
	if len(b) > maxWordsOutput {
		return "", fmt.Errorf("%w: %s is too large", ErrFailed, name)
	}
	return string(b), nil
}

var bboxRE = regexp.MustCompile(`<page width="([^"]*)" height="([^"]*)">|<word xMin="([^"]*)" yMin="([^"]*)" xMax="([^"]*)" yMax="([^"]*)">([^<]*)</word>`)

// parseBBox reads the output of `pdftotext -bbox`. Of a page that is turned by 90° or 270° it has the size before
// turning, but the words as they stand after it.
func parseBBox(out string, turned map[int]bool) [][]Word {
	var pages [][]Word
	var width, height float64
	for _, m := range bboxRE.FindAllStringSubmatch(out, -1) {
		if m[1] != "" || m[2] != "" {
			if len(pages) == MaxPreviewPages {
				break
			}
			width, height = number(m[1]), number(m[2])
			pages = append(pages, nil)
			if turned[len(pages)] {
				width, height = height, width
			}
			continue
		}
		if n := len(pages); n > 0 {
			pages[n-1] = appendWord(pages[n-1], html.UnescapeString(m[7]), number(m[3]), number(m[4]), number(m[5]), number(m[6]), width, height)
		}
	}
	return pages
}

// ocrWords runs tesseract on the page images in dir.
func (x *Extractor) ocrWords(ctx context.Context, dir string) ([][]Word, error) {
	images, err := pageImages(dir)
	if err != nil {
		return nil, err
	}
	pages := make([][]Word, 0, len(images))
	for i, img := range images {
		base := "words-" + strconv.Itoa(i+1)
		if _, err := x.run(ctx, dir, x.Opts.Tools.Tesseract, img, base, "-l", strings.Join(x.Opts.Languages, "+"), "--psm", "3", "tsv"); err != nil {
			return nil, err
		}
		out, err := readOutput(dir, base+".tsv")
		if err != nil {
			return nil, err
		}
		pages = append(pages, parseTSV(out))
	}
	return pages, nil
}

// parseTSV reads tesseract's table of one image: level 1 has the size of the page, level 5 is a word.
func parseTSV(out string) []Word {
	var words []Word
	var width, height float64
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if len(f) != 12 {
			continue
		}
		left, top, w, h := number(f[6]), number(f[7]), number(f[8]), number(f[9])
		switch f[0] {
		case "1":
			width, height = w, h
		case "5":
			words = appendWord(words, f[11], left, top, left+w, top+h, width, height)
		}
	}
	return words
}

// number reads a number of a tool, 0 if it is none.
func number(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return v
}

// appendWord adds a word in the units of Word. One without a text or beside the page is left out.
func appendWord(words []Word, text string, left, top, right, bottom, width, height float64) []Word {
	part := func(v, size, round float64) int { // rounded to the outside, so that the word stays inside
		if v = v/size*Full + round; v > 0 { // false for what is no number
			return int(min(v, Full))
		}
		return 0
	}
	if !(width > 0 && height > 0) {
		return words
	}
	const up = 1 - 1e-6
	w := Word{Text: Normalize(text), Left: part(left, width, 0), Top: part(top, height, 0), Right: part(right, width, up), Bottom: part(bottom, height, up)}
	if w.Text == "" || w.Left >= w.Right || w.Top >= w.Bottom {
		return words
	}
	return append(words, w)
}
