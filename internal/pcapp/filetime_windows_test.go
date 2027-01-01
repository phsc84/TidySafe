package pcapp

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A saved document is not younger than its last change, otherwise iCloud Drive changes its time (C244).
func TestSavedFileIsNotYounger(t *testing.T) {
	changed := time.Date(2024, 3, 5, 9, 30, 0, 0, time.UTC)
	const sum = "ed7002b439e9ac845f22357d822bac1444730fbdb6016d3ec9432297b9ec9f73" // "content"
	get := func(w io.Writer) (time.Time, error) { _, err := io.WriteString(w, "content"); return changed, err }
	dir := t.TempDir()
	moved, err := SaveNew(dir, "moved.pdf", sum, get)
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(dir, "saved.pdf")
	if err := SaveFile(saved, true, get); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{moved, saved} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		created := time.Unix(0, fi.Sys().(*syscall.Win32FileAttributeData).CreationTime.Nanoseconds())
		if !fi.ModTime().Equal(changed) || !created.Equal(changed) {
			t.Errorf("%s: modified %v, created %v", filepath.Base(path), fi.ModTime(), created)
		}
	}
}
