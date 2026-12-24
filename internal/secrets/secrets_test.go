package secrets

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)

// requireUnix: mode and owner checks exist only on unix; they run on the Mac (D28).
func requireUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("requires a unix system (SPEC D7); run on the Mac")
	}
}

func tempPath(t *testing.T) string { return filepath.Join(t.TempDir(), "secrets.yaml") }

func TestInsecureFilesRefused(t *testing.T) {
	requireUnix(t)
	me := os.Getuid()
	path := tempPath(t)
	if _, err := NewPCToken(path, me, "PC", testNow, nil); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != FileMode {
		t.Fatalf("written with mode %v", fi.Mode())
	}
	if _, err := Load(path, me+1); !errors.Is(err, ErrInsecure) {
		t.Errorf("wrong owner: %v, want ErrInsecure (S9)", err)
	}
	for _, mode := range []fs.FileMode{0o644, 0o640, 0o400, 0o700} {
		os.Chmod(path, mode)
		if _, err := Load(path, me); !errors.Is(err, ErrInsecure) {
			t.Errorf("mode %v: %v, want ErrInsecure", mode, err)
		}
	}
	// Updating an insecure file is refused and leaves it unchanged.
	before, _ := os.ReadFile(path)
	if _, err := NewPCToken(path, me, "PC", testNow, nil); !errors.Is(err, ErrInsecure) {
		t.Errorf("update of insecure file: %v", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("insecure file was changed")
	}
	os.Chmod(path, FileMode)

	link := filepath.Join(filepath.Dir(path), "link.yaml")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(link, me); !errors.Is(err, ErrInsecure) {
		t.Errorf("symlink: %v, want ErrInsecure", err)
	}
	if _, err := Load(t.TempDir(), me); !errors.Is(err, ErrInsecure) {
		t.Errorf("directory: %v, want ErrInsecure", err)
	}
}

func TestEnsureSenderKey(t *testing.T) {
	dir := t.TempDir()
	me := os.Getuid()
	key, created, err := EnsureSenderKey(dir, me, bytes.NewReader(bytes.Repeat([]byte{7}, 32)))
	if err != nil || !created || len(key) != SenderKeyLen {
		t.Fatalf("first: %v %v %d", err, created, len(key))
	}
	again, created, err := EnsureSenderKey(dir, me, bytes.NewReader(bytes.Repeat([]byte{9}, 32)))
	if err != nil || created || !bytes.Equal(key, again) {
		t.Fatalf("second call must return the existing key: %v %v", err, created)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temp files left: %v", entries)
	}
	path := filepath.Join(dir, SenderKeyName)
	os.WriteFile(path, []byte("short"), FileMode)
	if _, _, err := EnsureSenderKey(dir, me, nil); !errors.Is(err, ErrMalformed) {
		t.Errorf("short key: %v, want ErrMalformed", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "short" {
		t.Error("a malformed key must not be replaced")
	}
	if _, _, err := EnsureSenderKey(filepath.Join(dir, "missing"), me, nil); err == nil {
		t.Error("missing state dir: expected error")
	}
}

func TestSenderKeyInsecure(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	if _, _, err := EnsureSenderKey(dir, os.Getuid(), nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, SenderKeyName)
	if fi, _ := os.Stat(path); fi.Mode().Perm() != FileMode {
		t.Errorf("mode %v", fi.Mode())
	}
	os.Chmod(path, 0o644)
	if _, _, err := EnsureSenderKey(dir, os.Getuid(), nil); !errors.Is(err, ErrInsecure) {
		t.Errorf("mode 0644: %v, want ErrInsecure", err)
	}
}

// Each PC has its own token; a new one for the same name replaces only that one (§6.5, C137).
func TestPCTokens(t *testing.T) {
	path, me := tempPath(t), os.Getuid()
	if f, err := Load(path, me); err != nil || len(f.PCTokens) != 0 {
		t.Errorf("without a file: %+v %v", f, err)
	}
	tok1, err := NewPCToken(path, me, "DESK", testNow, bytes.NewReader(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok1, TokenPrefix) || len(tok1) != len(TokenPrefix)+43 {
		t.Errorf("token format %q", tok1)
	}
	if data, _ := os.ReadFile(path); strings.Contains(string(data), tok1) {
		t.Errorf("a plain token: %s", data)
	}
	tok2, err := NewPCToken(path, me, "LAP_top-2", testNow, nil)
	if err != nil {
		t.Fatal(err)
	}
	pc := func(token string) string {
		t.Helper()
		f, err := Load(path, me)
		if err != nil {
			t.Fatal(err)
		}
		name, ok := f.PC(token)
		if ok != (name != "") {
			t.Errorf("%q %v", name, ok)
		}
		return name
	}
	if pc(tok1) != "DESK" || pc(tok2) != "LAP_top-2" || pc(tok1[len(TokenPrefix):]) != "" || pc("ts_wrong") != "" || pc("") != "" {
		t.Error("PC wrong")
	}
	tok3, err := NewPCToken(path, me, "DESK", testNow, nil)
	if err != nil || pc(tok1) != "" || pc(tok3) != "DESK" || pc(tok2) != "LAP_top-2" {
		t.Errorf("replaced: %v", err)
	}
	if err := RemovePCToken(path, me, "DESK"); err != nil || pc(tok3) != "" || pc(tok2) == "" {
		t.Errorf("removed: %v", err)
	}
	if err := RemovePCToken(path, me, "DESK"); !errors.Is(err, ErrUnknown) {
		t.Errorf("removed twice: %v", err)
	}
	for _, name := range []string{"", "a b", "ä", "../x", strings.Repeat("x", 33)} {
		if _, err := NewPCToken(path, me, name, testNow, nil); !errors.Is(err, ErrName) {
			t.Errorf("%q: %v", name, err)
		}
	}
	if tok, err := NewPCToken(path, me, "x", testNow, bytes.NewReader(nil)); err == nil || tok != "" {
		t.Error("short random source: expected error")
	}
}

func TestLoadMalformed(t *testing.T) {
	hash := strings.Repeat("a", 64)
	entry := func(name, sha, created string) string {
		return "- {name: \"" + name + "\", sha256: \"" + sha + "\", created: \"" + created + "\"}\n"
	}
	const at = "2026-12-01T08:00:00Z"
	for name, content := range map[string]string{
		"unknown key": "extra: 1\n",
		"name":        "pc_tokens:\n" + entry("a b", hash, at),
		"no hash":     "pc_tokens:\n" + entry("a", "plain", at),
		"no time":     "pc_tokens:\n" + entry("a", hash, "yesterday"),
		"same name":   "pc_tokens:\n" + entry("a", hash, at) + entry("a", hash, at),
		"not yaml":    "[[[",
	} {
		path := tempPath(t)
		if err := os.WriteFile(path, []byte(content), FileMode); err != nil {
			t.Fatal(err)
		}
		os.Chmod(path, FileMode) // umask
		if _, err := Load(path, os.Getuid()); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v, want ErrMalformed", name, err)
		}
	}
}

// TestSecretsCannotBeWritten: the old file stays whole and no copy of a secret is left behind.
func TestSecretsCannotBeWritten(t *testing.T) {
	requireUnix(t)
	if os.Getuid() == 0 {
		t.Skip("root may do everything")
	}
	me := os.Getuid()
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets.yaml")
	if _, err := NewPCToken(path, me, "PC1", testNow, nil); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	os.Chmod(dir, 0o500)
	if tok, err := NewPCToken(path, me, "PC2", testNow, nil); tok != "" || !errors.Is(err, fs.ErrPermission) {
		t.Errorf("read-only folder: %v", err)
	}
	if _, _, err := EnsureSenderKey(dir, me, nil); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("key in a read-only folder: %v", err)
	}
	os.Chmod(dir, 0o700)
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("the file changed")
	}
	if key, created, err := EnsureSenderKey(dir, me, strings.NewReader("too short")); err == nil || created || key != nil {
		t.Errorf("not enough random bytes: %v %v %v", key, created, err)
	}
	if err := writeAtomic(dir, []byte("x")); err == nil { // a folder stands at the target
		t.Error("a folder was replaced")
	}
	for _, d := range []string{dir, filepath.Dir(dir)} {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tmp") || e.Name() == SenderKeyName {
				t.Errorf("left behind: %s", e.Name())
			}
		}
	}

	os.Chmod(path, 0)
	if _, err := Load(path, me); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("unreadable: %v", err)
	}
	if err := syncDir(filepath.Join(dir, "none")); err == nil {
		t.Error("a missing folder was synced")
	}
}

// late is a source of randomness during which something else happens.
type late func()

func (f late) Read(p []byte) (int, error) { f(); return len(p), nil }

// TestSenderKeyIsNeverReplaced: a key that appears while a new one is made stays, and the sender keys
// of the archive stay valid (§10.8).
func TestSenderKeyIsNeverReplaced(t *testing.T) {
	requireUnix(t)
	me, dir := os.Getuid(), t.TempDir()
	path := filepath.Join(dir, SenderKeyName)
	first := bytes.Repeat([]byte{7}, SenderKeyLen)
	appears := late(func() { os.WriteFile(path, first, FileMode) })
	if key, created, err := EnsureSenderKey(dir, me, appears); !errors.Is(err, fs.ErrExist) || created || key != nil {
		t.Errorf("%v %v %v", key, created, err)
	}
	if key, created, err := EnsureSenderKey(dir, me, nil); err != nil || created || !bytes.Equal(key, first) {
		t.Errorf("the first key: %v %v %v", key, created, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
	if me == 0 {
		return // root may do everything
	}
	// A folder that cannot be opened cannot be made durable: the key is not used before that is sure.
	blind := t.TempDir()
	os.Chmod(blind, 0o300)
	defer os.Chmod(blind, 0o700)
	if key, created, err := EnsureSenderKey(blind, me, nil); !errors.Is(err, fs.ErrPermission) || created || key != nil {
		t.Errorf("not durable: %v %v %v", key, created, err)
	}
}
