package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTexts(t *testing.T) {
	dir := t.TempDir()
	write := func(m, name, text string) module {
		d := filepath.Join(dir, m)
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, name), []byte(text), 0o600)
		return module{Path: m, Version: "v1", Dir: d}
	}
	a := write("a", "LICENSE.md", "text A\r\nmore")
	write("a", "NOTICE", "notice A")
	b, err := texts([]module{a, write("b", "copying", "text B")})
	if s := string(b); err != nil || !strings.Contains(s, "a v1: LICENSE.md\n================\n\ntext A\nmore") ||
		!strings.Contains(s, "notice A") || !strings.Contains(s, "text B") {
		t.Errorf("%s, %v", b, err)
	}
	if _, err := texts([]module{a, write("c", "README", "x")}); err == nil || !strings.Contains(err.Error(), "c has no licence") {
		t.Errorf("without a licence: %v", err)
	}
}

// TestListed: THIRD_PARTY_LICENSES names every module in the two programs and
// no other, and build-common.ps1 puts the texts next to them.
func TestListed(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	mods, err := modules()
	if err != nil {
		t.Fatal(err)
	}
	built := map[string]bool{}
	for _, m := range mods {
		built[m.Path] = true
	}
	if !built["golang.org/x/crypto"] || !built["modernc.org/sqlite"] {
		t.Fatalf("a program is missing: %v", built)
	}
	list, err := os.ReadFile("THIRD_PARTY_LICENSES")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for line := range strings.Lines(string(list)) {
		if f := strings.Fields(line); len(f) > 1 && strings.Contains(f[0], "/") && !strings.Contains(f[0], ":") && line[0] != ' ' {
			listed[f[0]] = true
		}
	}
	for m := range built {
		if !listed[m] {
			t.Errorf("%s isn't in THIRD_PARTY_LICENSES", m)
		}
	}
	for m := range listed {
		if !built[m] {
			t.Errorf("%s is in THIRD_PARTY_LICENSES, but in no program", m)
		}
	}
	build, err := os.ReadFile(filepath.Join("scripts", "build-common.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"THIRD_PARTY_LICENSES", "./tools/licences"} {
		if !strings.Contains(string(build), s) {
			t.Errorf("build-common.ps1 doesn't use %s", s)
		}
	}
}
