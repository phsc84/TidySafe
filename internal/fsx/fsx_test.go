package fsx

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// requireDarwin: identity, symlink and volume behavior is tested where it runs (D7, D28).
func requireDarwin(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS (SPEC D7); run on the Mac with scripts/mac-test.ps1")
	}
}

// realTempDir returns t.TempDir() with symlinks resolved (/var -> /private/var on macOS).
func realTempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestCheckRel(t *testing.T) {
	good := []string{"a", "Rechnungen/2026", "Steuern/2026/x.pdf", "Zürich", ".hidden"}
	bad := []string{"", "/abs", "a//b", "a/./b", "a/../b", "..", ".", "a/", "a\\b", "a\x00b", "Zürich", "\xff"}
	for _, r := range good {
		if err := CheckRel(r); err != nil {
			t.Errorf("CheckRel(%q) = %v", r, err)
		}
	}
	for _, r := range bad {
		if err := CheckRel(r); !errors.Is(err, ErrBadRelPath) {
			t.Errorf("CheckRel(%q) = %v, want ErrBadRelPath", r, err)
		}
	}
	if _, err := Join("/root", "../etc"); !errors.Is(err, ErrBadRelPath) {
		t.Errorf("Join escape: %v", err)
	}
}

func TestLstatIdentity(t *testing.T) {
	requireDarwin(t)
	dir := realTempDir(t)
	p := filepath.Join(dir, "f.pdf")
	os.WriteFile(p, []byte("one"), 0o600)
	a, err := Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Regular() || a.Nlink != 1 || a.Identity.Size != 3 || a.Identity.Ino == 0 || a.Identity.Dev == 0 {
		t.Errorf("info = %+v", a)
	}
	os.WriteFile(p, []byte("other"), 0o600)
	b, _ := Lstat(p)
	if b.Identity == a.Identity {
		t.Error("identity unchanged after rewrite")
	}
	if err := os.Link(p, filepath.Join(dir, "hard")); err != nil {
		t.Fatal(err)
	}
	if c, _ := Lstat(p); c.Nlink != 2 {
		t.Errorf("nlink = %d, want 2 (hard links are skipped, I3)", c.Nlink)
	}
	os.Symlink(p, filepath.Join(dir, "sym"))
	if s, _ := Lstat(filepath.Join(dir, "sym")); s.Regular() {
		t.Error("symlink reported as regular")
	}
}

func TestCheckCanonical(t *testing.T) {
	requireDarwin(t)
	dir := realTempDir(t)
	if err := CheckCanonical(dir); err != nil {
		t.Fatalf("real dir: %v", err)
	}
	link := filepath.Join(dir, "link")
	os.Mkdir(filepath.Join(dir, "target"), 0o750)
	os.Symlink(filepath.Join(dir, "target"), link)
	os.WriteFile(filepath.Join(dir, "file"), nil, 0o600)
	for name, p := range map[string]string{
		"symlink":  link,
		"relative": "target",
		"unclean":  dir + "/target/",
		"file":     filepath.Join(dir, "file"),
		"via /var": "/var", // /var -> /private/var on macOS
		"missing":  filepath.Join(dir, "missing"),
	} {
		if err := CheckCanonical(p); err == nil {
			t.Errorf("%s: %q accepted", name, p)
		}
	}
}

func TestCheckDirChain(t *testing.T) {
	requireDarwin(t)
	root := realTempDir(t)
	os.MkdirAll(filepath.Join(root, "a", "b"), 0o750)
	outside := realTempDir(t)
	os.Symlink(outside, filepath.Join(root, "a", "out"))
	os.WriteFile(filepath.Join(root, "a", "file"), nil, 0o600)
	if err := CheckDirChain(root, "a/b/new/deeper"); err != nil {
		t.Errorf("missing tail: %v", err)
	}
	for _, rel := range []string{"a/out", "a/out/x", "a/file/x"} {
		if err := CheckDirChain(root, rel); !errors.Is(err, ErrSymlink) {
			t.Errorf("%s: %v, want ErrSymlink", rel, err)
		}
	}
}

func TestMarker(t *testing.T) {
	requireDarwin(t)
	root := realTempDir(t)
	const id = "00000000-0000-4000-8000-000000000000"
	if err := CheckMarker(root, id); !errors.Is(err, ErrMarker) {
		t.Errorf("missing marker: %v", err)
	}
	os.WriteFile(filepath.Join(root, MarkerName), []byte("00000000-0000-4000-8000-00000000000A\n"), 0o640)
	if err := CheckMarker(root, "00000000-0000-4000-8000-00000000000a"); err != nil {
		t.Errorf("case-insensitive match with newline: %v", err)
	}
	if err := CheckMarker(root, id); !errors.Is(err, ErrMarker) {
		t.Errorf("mismatch: %v", err)
	}
	other := realTempDir(t)
	os.Symlink(filepath.Join(root, MarkerName), filepath.Join(other, MarkerName))
	if err := CheckMarker(other, "00000000-0000-4000-8000-00000000000a"); !errors.Is(err, ErrMarker) {
		t.Errorf("symlinked marker: %v", err)
	}
}

func TestVolume(t *testing.T) {
	requireDarwin(t)
	a, b := realTempDir(t), realTempDir(t)
	v, err := VolumeOf(a)
	if err != nil {
		t.Fatal(err)
	}
	if v.FSType != "apfs" || v.Dev == 0 || v.FreeMB == 0 || v.IgnoresOwnership {
		t.Errorf("volume = %+v", v)
	}
	if err := CheckSameAPFS(a, b); err != nil {
		t.Errorf("same volume: %v", err)
	}
	if err := CheckSameAPFS(a, "/dev"); !errors.Is(err, ErrVolume) {
		t.Errorf("devfs: %v, want ErrVolume", err)
	}
	if err := CheckSameAPFS(a, filepath.Join(a, "missing")); err == nil {
		t.Error("missing path accepted")
	}
}

func TestJoin(t *testing.T) {
	if p, err := Join("root", "a/b.pdf"); err != nil || p != filepath.Join("root", "a", "b.pdf") {
		t.Errorf("%q, %v", p, err)
	}
	for _, rel := range []string{"", "../a", "/a", "a//b"} {
		if p, err := Join("root", rel); !errors.Is(err, ErrBadRelPath) || p != "" {
			t.Errorf("Join(%q) = %q, %v", rel, p, err)
		}
	}
	if err := CheckDirChain("root", "../a"); !errors.Is(err, ErrBadRelPath) {
		t.Errorf("CheckDirChain: %v", err)
	}
}

// TestCannotLook: what cannot be looked at is an error, never "it is fine" or "it is not there".
func TestCannotLook(t *testing.T) {
	requireDarwin(t)
	if os.Getuid() == 0 {
		t.Skip("root may do everything")
	}
	root := realTempDir(t)
	missing := filepath.Join(root, "missing")
	if _, err := Lstat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Lstat: %v", err)
	}
	if err := CheckCanonical(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("CheckCanonical: %v", err)
	}
	if err := CheckDirChain(root, strings.Repeat("x", 300)+"/a"); err == nil || errors.Is(err, ErrSymlink) {
		t.Errorf("CheckDirChain: %v", err)
	}
	const id = "00000000-0000-4000-8000-000000000000"
	marker := filepath.Join(root, MarkerName)
	os.WriteFile(marker, []byte(id), 0)
	if err := CheckMarker(root, id); !errors.Is(err, ErrMarker) {
		t.Errorf("unreadable marker: %v", err)
	}
	os.Chmod(marker, 0o600)
	if err := CheckMarker(root, " "+id+"\n"); err != nil {
		t.Errorf("readable marker: %v", err)
	}
	if err := CheckSameAPFS(root, "/System/Volumes/Preboot"); !errors.Is(err, ErrVolume) || !strings.Contains(err.Error(), "different volumes") {
		t.Errorf("another volume of the same disk: %v", err)
	}
}

// TestInfoOfOpenFile: an open file is the one that was listed, or it is noticed that it is another one.
func TestInfoOfOpenFile(t *testing.T) {
	requireDarwin(t)
	p := filepath.Join(realTempDir(t), "a.pdf")
	os.WriteFile(p, []byte("doc"), 0o600)
	listed, err := Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fi, _ := f.Stat()
	if opened, err := InfoOf(fi); err != nil || opened != listed || opened.Dataless || opened.Nlink != 1 || opened.Identity.Size != 3 {
		t.Errorf("%+v, %v, want %+v", opened, err, listed)
	}
}
