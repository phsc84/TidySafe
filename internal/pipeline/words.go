package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/phsc84/tidysafe/internal/extract"
)

// Words returns the words on the page images of a document with their places, by page (§9.2, C245). They are read once
// by the worker and kept beside the images. Any goroutine may call it.
func (d *Daemon) Words(ctx context.Context, fileID string) ([][]extract.Word, error) {
	if !fileIDRE.MatchString(fileID) {
		return nil, ErrNoDocument
	}
	if pages, err := d.readWords(fileID); err == nil {
		return pages, nil
	}
	// The images first, in a job of their own, so that they never wait until the words are read.
	if _, err := d.submitTo(ctx, d.quick, func() (any, error) { return nil, d.renderPreview(fileID) }); err != nil {
		return nil, err
	}
	v, err := d.submitTo(ctx, d.quick, func() (any, error) { return d.findWords(fileID) })
	pages, _ := v.([][]extract.Word)
	return pages, err
}

func (d *Daemon) wordsFile(fileID string) string {
	return filepath.Join(d.previewDir(fileID), "words.json")
}

func (d *Daemon) readWords(fileID string) ([][]extract.Word, error) {
	b, err := os.ReadFile(d.wordsFile(fileID))
	if err != nil {
		return nil, err
	}
	var pages [][]extract.Word
	err = json.Unmarshal(b, &pages)
	return pages, err
}

// findWords reads the words of a document whose images are rendered. One the tools cannot read is remembered until the
// next start, like in renderPreview.
func (d *Daemon) findWords(fileID string) ([][]extract.Word, error) {
	if pages, err := d.readWords(fileID); err == nil {
		return pages, nil // read for another request meanwhile
	}
	if d.run.noWords[fileID] {
		return nil, ErrNoDocument
	}
	work, src, ftype, err := d.workingCopy(fileID)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	pages, err := d.run.extractor.Words(context.Background(), work, src, ftype)
	if err != nil {
		d.log.Warn("no places of words", "file_id", fileID, "error", err.Error())
		d.run.noWords[fileID] = true
		return nil, ErrNoDocument
	}
	b, err := json.Marshal(pages)
	if err != nil {
		return nil, err
	}
	done := filepath.Join(work, "words.json")
	if err = os.WriteFile(done, b, 0o600); err == nil {
		err = os.Rename(done, d.wordsFile(fileID)) // complete or not at all
	}
	if err != nil {
		return nil, fmt.Errorf("pipeline: words of %s: %w", fileID, err)
	}
	return pages, nil
}
