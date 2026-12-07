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

	"golang.org/x/crypto/bcrypt"
)

const goodPassword = "correct horse battery"

// requireUnix: mode and owner checks exist only on unix; they run on the Mac (D28).
func requireUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("requires a unix system (SPEC D7); run on the Mac")
	}
}

func tempPath(t *testing.T) string { return filepath.Join(t.TempDir(), "secrets.yaml") }

func TestSetAndCheckPassword(t *testing.T) {
	path := tempPath(t)
	me := os.Getuid()
	if err := SetUIPassword(path, me, []byte(goodPassword)); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path, me)
	if err != nil {
		t.Fatal(err)
	}
	if cost, _ := bcrypt.Cost([]byte(f.UIPasswordBcrypt)); cost != BcryptCost {
		t.Errorf("cost = %d", cost)
	}
	if !f.PasswordOK([]byte(goodPassword)) || f.PasswordOK([]byte(goodPassword+"x")) {
		t.Error("PasswordOK wrong")
	}
	if err := f.Check(false); err != nil {
		t.Errorf("Check(false) = %v", err)
	}
	if err := f.Check(true); !errors.Is(err, ErrMissing) {
		t.Errorf("Check(true) without token = %v, want ErrMissing (S9)", err)
	}
	if err := (&File{}).Check(false); !errors.Is(err, ErrMissing) {
		t.Errorf("empty file Check = %v", err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), goodPassword) {
		t.Error("plain password stored")
	}
}

func TestAPIToken(t *testing.T) {
	path := tempPath(t)
	me := os.Getuid()
	if err := SetUIPassword(path, me, []byte(goodPassword)); err != nil {
		t.Fatal(err)
	}
	tok1, err := NewAPIToken(path, me, bytes.NewReader(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tok1, TokenPrefix) || len(tok1) != len(TokenPrefix)+43 {
		t.Errorf("token format %q", tok1)
	}
	f, _ := Load(path, me)
	if !f.TokenOK(tok1) || f.TokenOK(tok1[len(TokenPrefix):]) || f.TokenOK("ts_wrong") {
		t.Error("TokenOK wrong")
	}
	if !f.PasswordOK([]byte(goodPassword)) {
		t.Error("setting the token lost the password")
	}
	if err := f.Check(true); err != nil {
		t.Errorf("Check(true) = %v", err)
	}
	tok2, err := NewAPIToken(path, me, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, _ = Load(path, me)
	if f.TokenOK(tok1) || !f.TokenOK(tok2) {
		t.Error("a new token must replace the old one (§6.5)")
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), tok2) {
		t.Error("plain token stored")
	}
	if _, err := NewAPIToken(path, me, bytes.NewReader(nil)); err == nil {
		t.Error("short random source: expected error")
	}
}

func TestCheckPassword(t *testing.T) {
	for name, pw := range map[string]string{
		"short":   "elevenchars",
		"long":    strings.Repeat("a", 73),
		"control": "twelve chars\x01",
		"utf8":    "twelve chars\xff",
	} {
		if err := CheckPassword([]byte(pw)); !errors.Is(err, ErrWeakPassword) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, pw := range []string{"twelve chars", "äöüäöüäöüäöü", strings.Repeat("a", 72)} {
		if err := CheckPassword([]byte(pw)); err != nil {
			t.Errorf("%q: %v", pw, err)
		}
	}
	if err := SetUIPassword(tempPath(t), os.Getuid(), []byte("short")); !errors.Is(err, ErrWeakPassword) {
		t.Errorf("SetUIPassword weak: %v", err)
	}
}

func TestLoadMalformed(t *testing.T) {
	low, _ := bcrypt.GenerateFromPassword([]byte(goodPassword), bcrypt.MinCost)
	for name, content := range map[string]string{
		"unknown key": "ui_password_bcrypt: \"\"\nextra: 1\n",
		"not a hash":  "ui_password_bcrypt: \"plain\"\n",
		"low cost":    "ui_password_bcrypt: \"" + string(low) + "\"\n",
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
	if _, err := Load(tempPath(t), os.Getuid()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}

func TestInsecureFilesRefused(t *testing.T) {
	requireUnix(t)
	me := os.Getuid()
	path := tempPath(t)
	if err := SetUIPassword(path, me, []byte(goodPassword)); err != nil {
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
	if _, err := NewAPIToken(path, me, nil); !errors.Is(err, ErrInsecure) {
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

func TestReadPasswordPiped(t *testing.T) {
	for in, want := range map[string]string{
		goodPassword + "\nsecond line\n": goodPassword,
		goodPassword + "\r\n":            goodPassword,
		goodPassword:                     goodPassword,
	} {
		f := pipedFile(t, in)
		got, err := ReadPassword(f, &bytes.Buffer{}, "Password: ")
		if err != nil || string(got) != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	if _, err := ReadPassword(pipedFile(t, ""), &bytes.Buffer{}, ""); err == nil {
		t.Error("empty input: expected error")
	}
	if _, err := ReadPassword(pipedFile(t, strings.Repeat("a", 5000)), &bytes.Buffer{}, ""); err == nil {
		t.Error("overlong input: expected error")
	}
}

func pipedFile(t *testing.T, content string) *os.File {
	t.Helper()
	p := filepath.Join(t.TempDir(), "in")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}
