package mutate

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/fsx"
)

func requireDarwin(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS (SPEC D7); run on the Mac with scripts/mac-test.ps1")
	}
}

func realTempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func write(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestUnsupportedElsewhere(t *testing.T) {
	if runtime.GOOS == "darwin" {
		return
	}
	if err := RenameNoReplace("a", "b"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("RenameNoReplace = %v, want ErrUnsupported (no non-atomic fallback, I2)", err)
	}
}

func TestRenameNoReplace(t *testing.T) {
	requireDarwin(t)
	dir := realTempDir(t)
	src, dst := filepath.Join(dir, "src.pdf"), filepath.Join(dir, "sub", "dst.pdf")
	os.Mkdir(filepath.Join(dir, "sub"), 0o750)
	write(t, src, "doc")
	before, _ := fsx.Lstat(src)
	if err := RenameNoReplace(src, dst); err != nil {
		t.Fatal(err)
	}
	after, _ := fsx.Lstat(dst)
	if after.Identity.Ino != before.Identity.Ino || read(t, dst) != "doc" {
		t.Error("rename did not move the same file")
	}
	if _, err := os.Lstat(src); !errors.Is(err, os.ErrNotExist) {
		t.Error("source still exists")
	}

	// Collision: EEXIST, both files untouched (I2).
	write(t, src, "new")
	if err := RenameNoReplace(src, dst); !errors.Is(err, ErrExist) || !errors.Is(err, os.ErrExist) {
		t.Fatalf("collision: %v, want ErrExist", err)
	}
	if read(t, src) != "new" || read(t, dst) != "doc" {
		t.Error("a file changed on collision")
	}

	if err := RenameNoReplace(filepath.Join(dir, "missing"), filepath.Join(dir, "x")); err == nil || errors.Is(err, ErrExist) {
		t.Errorf("missing source: %v", err)
	}
}

func TestRenameCaseInsensitive(t *testing.T) {
	requireDarwin(t)
	dir := realTempDir(t)
	write(t, filepath.Join(dir, "probe"), "")
	if _, err := os.Stat(filepath.Join(dir, "PROBE")); err != nil {
		t.Skip("this volume is case-sensitive")
	}
	write(t, filepath.Join(dir, "Doc.pdf"), "a")
	write(t, filepath.Join(dir, "src"), "b")
	if err := RenameNoReplace(filepath.Join(dir, "src"), filepath.Join(dir, "doc.PDF")); !errors.Is(err, ErrExist) {
		t.Errorf("case-only collision: %v, want ErrExist (D4)", err)
	}
}

func TestMkdir(t *testing.T) {
	requireDarwin(t)
	root := realTempDir(t)
	created, err := Mkdir(root, "Rechnungen/2026/Q1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(created, ",") != "Rechnungen,Rechnungen/2026,Rechnungen/2026/Q1" {
		t.Errorf("created = %v", created)
	}
	if fi, _ := os.Stat(filepath.Join(root, "Rechnungen", "2026")); fi.Mode().Perm() != DirPerm {
		t.Errorf("mode %v, want %v", fi.Mode().Perm(), DirPerm)
	}
	created, err = Mkdir(root, "Rechnungen/2026/Q2")
	if err != nil || strings.Join(created, ",") != "Rechnungen/2026/Q2" {
		t.Errorf("partial: %v %v", created, err)
	}
	if created, err := Mkdir(root, "Rechnungen/2026"); err != nil || len(created) != 0 {
		t.Errorf("existing: %v %v", created, err)
	}

	write(t, filepath.Join(root, "file"), "")
	outside := realTempDir(t)
	os.Symlink(outside, filepath.Join(root, "out"))
	os.Symlink(filepath.Join(root, "Rechnungen"), filepath.Join(root, "in"))
	for _, rel := range []string{"file/x", "out/x", "in/x", "out"} {
		if _, err := Mkdir(root, rel); !errors.Is(err, ErrNotDir) {
			t.Errorf("%s: %v, want ErrNotDir", rel, err)
		}
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Error("Mkdir wrote outside the root")
	}
	for _, rel := range []string{"../escape", "/abs", "a/../b", ""} {
		if _, err := Mkdir(root, rel); !errors.Is(err, fsx.ErrBadRelPath) {
			t.Errorf("%q: %v, want ErrBadRelPath", rel, err)
		}
	}
}

func TestProbe(t *testing.T) {
	requireDarwin(t)
	dir := realTempDir(t)
	write(t, filepath.Join(dir, "user.pdf"), "keep")
	if err := Probe(dir); err != nil {
		t.Fatalf("S5 probe: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "user.pdf" || read(t, filepath.Join(dir, "user.pdf")) != "keep" {
		t.Errorf("probe left files or touched others: %v", entries)
	}
	if err := Probe(filepath.Join(dir, "missing")); !errors.Is(err, ErrProbe) {
		t.Errorf("missing dir: %v, want ErrProbe", err)
	}
}

func TestSyncDir(t *testing.T) {
	requireDarwin(t)
	if err := SyncDir(realTempDir(t)); err != nil {
		t.Error(err)
	}
	if err := SyncDir(filepath.Join(realTempDir(t), "missing")); err == nil {
		t.Error("missing dir accepted")
	}
}
