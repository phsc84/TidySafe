package ingest

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The copy in the inbox has the time of the upload (C235).
func TestUploadKeepsItsTime(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	want := time.Date(2024, 3, 5, 9, 30, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(r.source, "a.pdf"), want, want); err != nil {
		t.Fatal(err)
	}
	r.settle()
	fi, err := os.Stat(filepath.Join(r.inbox, "a.pdf"))
	if err != nil || !fi.ModTime().Equal(want) {
		t.Errorf("%v %v", fi, err)
	}
}
