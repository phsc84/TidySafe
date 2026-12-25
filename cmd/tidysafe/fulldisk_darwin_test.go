package main

import (
	"bytes"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/testutil/fulldisk"
)

// The disk fills up while the settings are saved: the previous ones stay in force, and nothing is left behind.
func TestPolicyPutDiskFull(t *testing.T) {
	calls := 0
	e, text := newEditor(t, func(*config.Policy) error { calls++; return nil })
	version := textVersion([]byte(text))
	for _, size := range []int{100, len(text) + 100} { // in the backup, in the new file
		free := fulldisk.At(t, uint64(size))
		ans, err := e.put(longer(text), version)
		free()
		if err == nil || ans.Saved || calls != 0 {
			t.Errorf("%d bytes: %+v %v, %d reloads", size, ans, err, calls)
		}
		if now, others := files(t, e); now != text || len(others) != 0 {
			t.Errorf("%d bytes: the settings have %d bytes, others %v", size, len(now), others)
		}
	}
	if ans, err := e.put(longer(text), version); err != nil || !ans.Saved || !ans.Applied {
		t.Errorf("with room again: %+v %v", ans, err)
	}
}

// The process ends in the middle of the new file: the previous settings are in force and can be changed.
func TestPolicyPutCrash(t *testing.T) {
	const child = "TIDYSAFE_TEST_CRASH_POLICY"
	ok := func(*config.Policy) error { return nil }
	clk := clock.NewFake(time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC))
	if path := os.Getenv(child); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		fulldisk.Crash(t, uint64(len(b)+100))
		policyEditor{path: path, clk: clk, reload: ok}.put(longer(string(b)), textVersion(b))
		t.Fatal("still running")
	}
	e, text := newEditor(t, ok)
	cmd := exec.Command(os.Args[0], "-test.run=^TestPolicyPutCrash$")
	cmd.Env = append(os.Environ(), child+"="+e.path)
	if out, err := cmd.CombinedOutput(); err == nil || bytes.Contains(out, []byte("still running")) {
		t.Fatalf("the child did not crash: %v\n%s", err, out)
	}
	now, others := files(t, e)
	// The backup and the part of the new file. The signal can reach the child a moment after the write has
	// failed: then it was tidying up already.
	if now != text || len(others) == 0 || len(others) > 2 {
		t.Fatalf("the settings have %d bytes, others %v", len(now), others)
	}
	if ans, err := e.put(longer(text), textVersion([]byte(text))); err != nil || !ans.Saved {
		t.Errorf("afterwards: %+v %v", ans, err)
	}
	if now, _ := files(t, e); now != string(longer(text)) {
		t.Errorf("the settings have %d bytes", len(now))
	}
}
