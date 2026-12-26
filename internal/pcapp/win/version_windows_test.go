//go:build windows

package win

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

	// A program with the resources of a build, made by the same tool as in scripts\build-common.ps1.
	const settings = "../../../winres/winres.json"
	run := func(dir string, args ...string) string {
		t.Helper()
		c := exec.Command("go", args...)
		c.Dir = dir
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	want := run("", "tool", "winres", "version", "-release", "-f", settings) + "+dev.20261226T1010Z.5c924b2"
	run("", "tool", "winres", "make", "-f", settings, "-version", want, "-o", filepath.Join(dir, "rsrc_windows_amd64.syso"))
	for name, text := range map[string]string{"go.mod": "module program\n\ngo 1.27\n", "main.go": "package main\n\nfunc main() {}\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	program := filepath.Join(dir, "program.exe")
	run(dir, "build", "-o", program, ".")
	if v, err := FileVersion(program); err != nil || v != want {
		t.Errorf("%q, %v, want %q", v, err, want)
	}
}
