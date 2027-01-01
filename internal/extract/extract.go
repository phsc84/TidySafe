package extract

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits of extraction (§9.2, §5.3).
const (
	MaxPDFTextPages = 50      // pdftotext -l 50
	MaxTextBytes    = 1 << 20 // Facts.Text is capped at 1 MiB
	// ToolFileSize is RLIMIT_FSIZE for the tools: generous for page images at 600 dpi,
	// small enough to stop a runaway writer.
	ToolFileSize = 512 << 20
)

var (
	// ErrEncrypted: the PDF is encrypted (§9.2 → extraction_failed, detail encrypted).
	ErrEncrypted = errors.New("extract: encrypted")
	// ErrFailed: a tool failed or produced unusable output (→ extraction_failed).
	ErrFailed = errors.New("extract: extraction failed")
)

// Tools are the absolute tool paths from paths.tools (§7.1).
type Tools struct {
	Pdfinfo, Pdftotext, Pdftoppm, Tesseract, Sips string
}

// Options configure extraction (§7.1 extraction.*).
type Options struct {
	Tools           Tools
	OCREnabled      bool
	Languages       []string // tesseract codes; joined with "+"
	MaxPages        int      // OCR pages
	DPI             int
	PDFTextMinChars int
	TextHeadChars   int
}

// Facts are the data extracted from one file (§5.3). Text is normalized (§9.4).
type Facts struct {
	Type      FileType
	PageCount int
	OCRUsed   bool
	Encrypted bool
	Text      string
	TextHead  string
	IBANs     []string
	Tools     map[string]string
}

// Extractor extracts facts with the tool runner (§9).
type Extractor struct {
	Runner   *Runner
	Opts     Options
	Versions map[string]string // from DetectVersions, recorded in every Facts
}

// Extract reads the working copy src (inside workDir, named src.<ext> by the caller) and returns
// its facts. Tool arguments are only fixed flags and names inside workDir (§9.1, I5).
func (x *Extractor) Extract(ctx context.Context, workDir, src string, t FileType) (Facts, error) {
	f := Facts{Type: t, Tools: x.Versions}
	var raw string
	var err error
	switch t {
	case TypePDF:
		raw, err = x.pdf(ctx, workDir, src, &f)
	case TypeJPEG, TypePNG, TypeTIFF:
		f.PageCount = 1
		raw, err = x.ocrImages(ctx, workDir, []string{src}, &f)
	case TypeHEIC:
		f.PageCount = 1
		raw, err = x.heic(ctx, workDir, src, &f)
	default:
		return f, fmt.Errorf("%w: unsupported type %q", ErrFailed, t)
	}
	if err != nil {
		return f, err
	}
	text := Normalize(raw)
	if len(text) > MaxTextBytes {
		text = strings.ToValidUTF8(text[:MaxTextBytes], "")
	}
	f.Text = text
	f.TextHead = TextHead(text, x.Opts.TextHeadChars)
	f.IBANs = IBANs(text)
	return f, nil
}

func (x *Extractor) run(ctx context.Context, dir, tool string, args ...string) (Result, error) {
	res, err := x.Runner.RunSandboxed(ctx, dir, tool, args...)
	if err != nil {
		return res, fmt.Errorf("%w: %s: %v", ErrFailed, filepath.Base(tool), err)
	}
	if res.ExitCode != 0 {
		return res, fmt.Errorf("%w: %s exit %d", ErrFailed, filepath.Base(tool), res.ExitCode)
	}
	return res, nil
}

// exitNoCopying is how pdftotext ends if the PDF does not allow its text to be copied; OCR then reads it.
const exitNoCopying = 3

// PDFInfo is the part of `pdfinfo` output extraction needs.
type PDFInfo struct {
	Pages     int
	Encrypted bool
}

// ParsePDFInfo reads the "Pages:" and "Encrypted:" lines of pdfinfo's output.
func ParsePDFInfo(out []byte) PDFInfo {
	var info PDFInfo
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch strings.TrimSpace(key) {
		case "Pages":
			info.Pages, _ = strconv.Atoi(val)
		case "Encrypted":
			info.Encrypted = strings.HasPrefix(strings.ToLower(val), "yes")
		}
	}
	return info
}

func (x *Extractor) pdf(ctx context.Context, dir, src string, f *Facts) (string, error) {
	t := x.Opts.Tools
	res, err := x.run(ctx, dir, t.Pdfinfo, src)
	info := ParsePDFInfo(res.Stdout)
	if err != nil {
		if bytes.Contains(bytes.ToLower(res.Stderr), []byte("password")) {
			f.Encrypted = true
			return "", ErrEncrypted
		}
		return "", err
	}
	f.Encrypted = info.Encrypted // only protected against changes: it can be read (C44)
	f.PageCount = info.Pages
	text := ""
	res, err = x.run(ctx, dir, t.Pdftotext, "-enc", "UTF-8", "-eol", "unix", "-layout",
		"-l", strconv.Itoa(MaxPDFTextPages), src, "out.txt")
	switch {
	case err == nil:
		b, err := os.ReadFile(filepath.Join(dir, "out.txt"))
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrFailed, err)
		}
		text = string(b)
	case !info.Encrypted || res.ExitCode != exitNoCopying: // also broken off: half a text is none (C246)
		return "", err
	}
	if !x.Opts.OCREnabled || utf8.RuneCountInString(Normalize(text)) >= x.Opts.PDFTextMinChars {
		return text, nil
	}
	// Little or no text layer: rasterize and OCR (§9.2).
	if _, err := x.run(ctx, dir, t.Pdftoppm, "-r", strconv.Itoa(x.Opts.DPI), "-gray", "-png",
		"-f", "1", "-l", strconv.Itoa(x.Opts.MaxPages), src, "page"); err != nil {
		return "", err
	}
	pages, err := pageImages(dir)
	if err != nil {
		return "", err
	}
	ocr, err := x.ocrImages(ctx, dir, pages, f)
	if err != nil {
		return "", err
	}
	if utf8.RuneCountInString(Normalize(ocr)) < utf8.RuneCountInString(Normalize(text)) {
		return text, nil // keep the better of the two
	}
	return ocr, nil
}

var pageNameRE = regexp.MustCompile(`^page-(\d+)\.png$`)

// pageImages lists pdftoppm's output (page-1.png or page-01.png …) in page order.
func pageImages(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFailed, err)
	}
	type page struct {
		n    int
		name string
	}
	var ps []page
	for _, e := range entries {
		if m := pageNameRE.FindStringSubmatch(e.Name()); m != nil {
			n, _ := strconv.Atoi(m[1])
			ps = append(ps, page{n, e.Name()})
		}
	}
	if len(ps) == 0 {
		return nil, fmt.Errorf("%w: no page images", ErrFailed)
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].n < ps[j].n })
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.name
	}
	return out, nil
}

// ocrImages runs tesseract on each image (names inside dir) and joins the texts (§9.2).
func (x *Extractor) ocrImages(ctx context.Context, dir string, images []string, f *Facts) (string, error) {
	if !x.Opts.OCREnabled {
		return "", nil
	}
	langs := strings.Join(x.Opts.Languages, "+")
	var parts []string
	for i, img := range images {
		base := "out-" + strconv.Itoa(i+1)
		if _, err := x.run(ctx, dir, x.Opts.Tools.Tesseract, img, base, "-l", langs, "--psm", "3", "txt"); err != nil {
			return "", err
		}
		b, err := os.ReadFile(filepath.Join(dir, base+".txt"))
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrFailed, err)
		}
		parts = append(parts, string(b))
	}
	f.OCRUsed = true
	return strings.Join(parts, "\n"), nil
}

// heic converts a copy with sips and OCRs it (D5); the original stays untouched.
func (x *Extractor) heic(ctx context.Context, dir, src string, f *Facts) (string, error) {
	if _, err := x.run(ctx, dir, x.Opts.Tools.Sips, "-s", "format", "png", src, "--out", "page-1.png"); err != nil {
		return "", err
	}
	return x.ocrImages(ctx, dir, []string{"page-1.png"}, f)
}

var versionRE = regexp.MustCompile(`\d+(\.\d+)+`)

// DetectVersions asks the tools for their versions at start (§9.2): `pdftotext -v` and
// `tesseract --version`. A tool that does not answer is reported as "unknown".
func (x *Extractor) DetectVersions(ctx context.Context, dir string) map[string]string {
	v := map[string]string{}
	for name, call := range map[string][]string{
		"pdftotext": {x.Opts.Tools.Pdftotext, "-v"},
		"tesseract": {x.Opts.Tools.Tesseract, "--version"},
	} {
		res, err := x.Runner.RunSandboxed(ctx, dir, call[0], call[1:]...)
		out := append(append([]byte{}, res.Stdout...), res.Stderr...)
		if m := versionRE.Find(out); err == nil && m != nil {
			v[name] = string(m)
		} else {
			v[name] = "unknown"
		}
	}
	return v
}

// CacheText stores the normalized text as cache/text/<file_id>.txt.gz (§6.3, §8.3), written
// atomically with mode 0600. The cache is rebuildable and never leaves the Mac.
func CacheText(cacheDir, fileID, text string) error {
	if len(fileID) != 64 || strings.Trim(fileID, "0123456789abcdef") != "" {
		return fmt.Errorf("extract: invalid file_id %q", fileID)
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(cacheDir, ".tmp-*")
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(tmp)
	_, werr := zw.Write([]byte(text))
	if cerr := zw.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), filepath.Join(cacheDir, fileID+".txt.gz"))
	}
	if werr != nil {
		os.Remove(tmp.Name())
	}
	return werr
}
