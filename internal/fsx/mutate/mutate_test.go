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
	if made, err := Mkdir(t.TempDir(), "a/b"); !errors.Is(err, ErrUnsupported) || strings.Join(made, ",") != "a" {
		t.Errorf("Mkdir = %v, %v: a folder that cannot be made durable", made, err)
	}
	if err := Probe(t.TempDir()); !errors.Is(err, ErrProbe) {
		t.Errorf("Probe = %v", err)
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

// TestRemoveTrashed: the only removal of a document takes one file name in the trash, nothing else.
func TestRemoveTrashed(t *testing.T) {
	top := realTempDir(t)
	dir := filepath.Join(top, "trash")
	os.MkdirAll(filepath.Join(dir, "folder"), 0o750)
	write(t, filepath.Join(top, "outside.pdf"), "keep")
	write(t, filepath.Join(dir, "folder", "inside.pdf"), "keep")
	write(t, filepath.Join(dir, "a.pdf"), "doc")
	write(t, filepath.Join(dir, "b.pdf"), "other")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(top, "outside.pdf"), filepath.Join(dir, "link.pdf")); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"", ".", "..", "../outside.pdf", "folder/inside.pdf", "folder", "link.pdf", "none.pdf", filepath.Join(top, "outside.pdf")} {
		if err := RemoveTrashed(dir, name); err == nil {
			t.Errorf("RemoveTrashed(%q) worked", name)
		}
	}
	if read(t, filepath.Join(top, "outside.pdf")) != "keep" || read(t, filepath.Join(dir, "folder", "inside.pdf")) != "keep" || read(t, filepath.Join(dir, "a.pdf")) != "doc" {
		t.Error("something else was removed")
	}
	if err := RemoveTrashed(dir, "a.pdf"); err != nil {
		t.Error(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "a.pdf")); !os.IsNotExist(err) {
		t.Errorf("still there: %v", err)
	}
	if read(t, filepath.Join(dir, "b.pdf")) != "other" {
		t.Error("the other document changed")
	}
	if err := RemoveTrashed(filepath.Join(top, "none"), "a.pdf"); err == nil {
		t.Error("a missing trash accepted")
	}
}

// TestFolderCannotBeMade: what was made before the error is named, so that it can be journaled (I7).
func TestFolderCannotBeMade(t *testing.T) {
	requireDarwin(t)
	if os.Getuid() == 0 {
		t.Skip("root may do everything")
	}
	root := realTempDir(t)
	if made, err := Mkdir(filepath.Join(root, "none"), "a"); err == nil || made != nil {
		t.Errorf("missing root: %v %v", made, err)
	}
	if made, err := Mkdir(root, "a/"+strings.Repeat("x", 300)); err == nil || strings.Join(made, ",") != "a" {
		t.Errorf("name too long: %v %v", made, err)
	}
	os.Mkdir(filepath.Join(root, "locked"), 0o550)
	write(t, filepath.Join(root, "locked.pdf"), "x")
	if made, err := Mkdir(root, "locked/b"); err == nil || made != nil {
		t.Errorf("read-only: %v %v", made, err)
	}
	os.Chmod(filepath.Join(root, "locked"), 0o750)
	write(t, filepath.Join(root, "locked", "a.pdf"), "doc")
	os.Chmod(filepath.Join(root, "locked"), 0o550)
	defer os.Chmod(filepath.Join(root, "locked"), 0o750)
	if err := RemoveTrashed(filepath.Join(root, "locked"), "a.pdf"); err == nil || read(t, filepath.Join(root, "locked", "a.pdf")) != "doc" {
		t.Errorf("a removal that is not allowed: %v", err)
	}
	if err := Probe(filepath.Join(root, "locked")); !errors.Is(err, ErrProbe) {
		t.Errorf("probe in a read-only folder: %v", err)
	}
	var le *os.LinkError
	if err := RenameNoReplace(filepath.Join(root, "locked.pdf"), filepath.Join(root, "locked", "b.pdf")); !errors.As(err, &le) || errors.Is(err, ErrExist) {
		t.Errorf("rename into a read-only folder: %v", err)
	}
}
