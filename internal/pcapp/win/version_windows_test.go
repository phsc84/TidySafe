//go:build windows

package win

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFileVersion(t *testing.T) {
	dir := t.TempDir()
	if _, err := FileVersion(filepath.Join(dir, "none.exe")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no file: %v", err)
	}
	other := filepath.Join(dir, "other.exe")
	if err := os.WriteFile(other, []byte("not a program"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v, err := FileVersion(other); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Errorf("not a program: %q, %v", v, err)
	}
	// A program of Windows, whose properties are in the same form.
	if v, err := FileVersion(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe")); err != nil || v == "" {
		t.Errorf("explorer.exe: %q, %v", v, err)
	}
}
