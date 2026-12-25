package rulesrepo

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/phsc84/tidysafe/internal/testutil/fulldisk"
)

const fullAt = 8 << 10

// The disk fills up while the rules are written: the old ones stay as they are, and nothing is left behind.
func TestOverwriteDiskFull(t *testing.T) {
	path, old, next := rulesFile(t, t.TempDir())
	free := fulldisk.At(t, fullAt)
	err := Overwrite(path, old, next)
	free()
	if err == nil {
		t.Error("no error")
	}
	isRules(t, path, old)
	if _, err := os.Lstat(path + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("temp file: %v", err)
	}
	if err := Overwrite(path, old, next); err != nil {
		t.Error(err)
	}
	isRules(t, path, next)
}

// TidySafe ends in the middle of writing: the old rules are in force, and the next change goes through.
func TestOverwriteCrash(t *testing.T) {
	const child = "TIDYSAFE_TEST_CRASH_DIR"
	if dir := os.Getenv(child); dir != "" {
		path, old, next := rulesFile(t, dir)
		fulldisk.Crash(t, fullAt)
		Overwrite(path, old, next)
		t.Fatal("still running")
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestOverwriteCrash$")
	cmd.Env = append(os.Environ(), child+"="+dir)
	if out, err := cmd.CombinedOutput(); err == nil || bytes.Contains(out, []byte("still running")) {
		t.Fatalf("the child did not crash: %v\n%s", err, out)
	}
	path, old := filepath.Join(dir, "rules.yaml"), []byte("version: 1\n")
	isRules(t, path, old)
	if fi, err := os.Stat(path + ".tmp"); err != nil || fi.Size() != fullAt {
		t.Fatalf("it did not end while writing: %v", err)
	}
	next := []byte("version: 1\nrules: []\n") // shorter than what the crash has left
	if err := Overwrite(path, old, next); err != nil {
		t.Error(err)
	}
	isRules(t, path, next)
}
