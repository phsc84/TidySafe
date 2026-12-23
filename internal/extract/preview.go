package extract

import (
	"context"
	"strconv"
)

// Preview pages for the interface (§9.2, §18.6.3).
const (
	MaxPreviewPages = 5
	previewPixels   = "1400" // longer side; bounds the memory for any page size
)

// Preview renders the working copy src (inside workDir, as for Extract) to PNG files in workDir
// and returns their names in page order: the first 5 pages of a PDF, or the image itself. Every
// type goes through a limited tool, so the PC never draws the original bytes (I5).
func (x *Extractor) Preview(ctx context.Context, workDir, src string, t FileType) ([]string, error) {
	if t == TypePDF {
		if _, err := x.run(ctx, workDir, x.Opts.Tools.Pdftoppm, "-scale-to", previewPixels, "-png",
			"-f", "1", "-l", strconv.Itoa(MaxPreviewPages), src, "page"); err != nil {
			return nil, err
		}
	} else if _, err := x.run(ctx, workDir, x.Opts.Tools.Sips, "-s", "format", "png", "-Z", previewPixels, src, "--out", "page-1.png"); err != nil {
		return nil, err
	}
	return pageImages(workDir)
}
