package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatingLog(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "log") // state_dir exists, log/ is created
	var fallback bytes.Buffer
	l := newRotatingLog(dir, &fallback)
	l.maxBytes = 100
	line := strings.Repeat("x", 39) + "\n" // 40 bytes: two lines per file
	for i := 0; i < 20; i++ {
		if _, err := fmt.Fprintf(l, "%02d%s", i, line[2:]); err != nil {
			t.Fatal(err)
		}
	}
	l.Close()
	entries, _ := os.ReadDir(dir)
	if len(entries) != logKeepFiles {
		t.Fatalf("%d files, want %d", len(entries), logKeepFiles)
	}
	if fallback.Len() != 0 {
		t.Errorf("fallback used: %q", fallback.String())
	}
	// The newest lines are in tidysafe.log, older ones in .1 … .4; the oldest were dropped.
	cur, _ := os.ReadFile(filepath.Join(dir, logFileName))
	old4, _ := os.ReadFile(filepath.Join(dir, logFileName+".4"))
	if !strings.HasPrefix(string(cur), "18") || !strings.HasPrefix(string(old4), "10") {
		t.Errorf("rotation order: current %q, .4 %q", cur, old4)
	}
	for _, e := range entries {
		if fi, _ := e.Info(); fi.Size() > 100 {
			t.Errorf("%s has %d bytes, more than the limit", e.Name(), fi.Size())
		}
	}
	// Reopening appends to the current file.
	l2 := newRotatingLog(dir, &fallback)
	fmt.Fprint(l2, "19-again\n")
	l2.Close()
	if b, _ := os.ReadFile(filepath.Join(dir, logFileName)); !strings.HasSuffix(string(b), "19-again\n") || !strings.HasPrefix(string(b), "18") {
		t.Errorf("reopen did not append: %q", b)
	}
}

func TestRotatingLogFallback(t *testing.T) {
	var fallback bytes.Buffer
	l := newRotatingLog(filepath.Join(t.TempDir(), "missing-state", "log"), &fallback) // state_dir missing
	fmt.Fprint(l, "line 1\n")
	fmt.Fprint(l, "line 2\n")
	out := fallback.String()
	if strings.Count(out, "unavailable") != 1 || !strings.Contains(out, "line 1\n") || !strings.Contains(out, "line 2\n") {
		t.Errorf("fallback: %q", out)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(l.dir)), "missing-state")); err == nil {
		t.Error("the log writer created state_dir")
	}
}
