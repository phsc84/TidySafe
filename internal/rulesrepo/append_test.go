package rulesrepo

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/rules"
)

var cats = map[string]bool{"rechnung": true, "steuern": true, "versicherung": true, "kreditauszug": true, "kontoauszug": true}

func TestExtend(t *testing.T) {
	if NextID(nil) != "r-0001" || NextID([]string{"r-0009", "r-0002", "x"}) != "r-0010" || NextID([]string{"r-12345"}) != "r-12346" {
		t.Error("ids")
	}
	nasty := "Muster \"AG\" \\ # : {x} 'y' ü"
	r := NewRule{ID: "r-0005", Category: "rechnung", Issuer: "L'Exemple M+W & Co", Origin: "rv-000007", CreatedAt: "2026-12-14T10:00:00Z", Priority: 100,
		All: []Leaf{{"text_head", "contains", nasty}, {"ibans", "contains", "CH1299999000000654321"}}}
	old := bytes.TrimRight(configs.RulesExample, "\n") // also without a final newline
	next := Extend(old, r)
	if !bytes.HasPrefix(next, old) {
		t.Fatal("the old bytes changed")
	}
	c, err := rules.Parse(next, cats)
	if err != nil {
		t.Fatal(err)
	}
	got := c.File.Rules[len(c.File.Rules)-1]
	if len(c.File.Rules) != 5 || got.ID != "r-0005" || got.Match.All[0].Value[0] != nasty || got.Set.Issuer != "L'Exemple M+W & Co" || got.Meta.Origin != "rv-000007" || got.Meta.CreatedBy != "review" {
		t.Errorf("%+v", got)
	}
	if _, err := rules.Parse(Extend([]byte("version: 1\nrules: []\n"), r), cats); err == nil {
		t.Error("an inline list cannot be extended and must not parse")
	}
}

func TestReplace(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rules.yaml")
	os.WriteFile(p, []byte("a\n"), 0o640)
	if err := Replace(p, []byte("a\n"), []byte("a\nb\n")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "a\nb\n" {
		t.Errorf("%q", b)
	}
	if Replace(p, []byte("a\n"), []byte("a\nc\n")) == nil || Replace(p, []byte("a\nb\n"), []byte("x")) == nil {
		t.Error("a changed file or lost rules were accepted")
	}
	if l, _ := os.ReadDir(filepath.Dir(p)); len(l) != 1 {
		t.Errorf("files left: %v", l)
	}
}

func TestCommit(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil || runtime.GOOS == "windows" {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		t.Skip("runs on the Mac")
	}
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	if out, err := exec.Command(git, "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	hook := filepath.Join(dir, ".git", "hooks", "pre-commit")
	os.MkdirAll(filepath.Dir(hook), 0o750)
	os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o750) // must not run
	os.WriteFile(filepath.Join(dir, "rules.yaml"), []byte("x\n"), 0o640)
	os.WriteFile(filepath.Join(dir, "other"), []byte("x\n"), 0o640)
	id, err := Commit(context.Background(), git, dir, "rules.yaml", "rule r-0001 from rv-000001")
	if err != nil || len(id) < 40 {
		t.Fatalf("%q %v", id, err)
	}
	out, _ := exec.Command(git, "-C", dir, "show", "--stat", "--format=%an %s", "HEAD").Output()
	if s := string(out); !strings.HasPrefix(s, "tidysafe rule r-0001 from rv-000001") || strings.Contains(s, "other") {
		t.Errorf("%s", s)
	}
	if _, err := Commit(context.Background(), git, dir, "rules.yaml", "again"); !errors.Is(err, ErrCommit) {
		t.Errorf("nothing to commit: %v", err)
	}
	exec.Command(git, "-C", dir, "remote", "add", "origin", "https://example.org/x.git").Run()
	if _, err := Commit(context.Background(), git, dir, "rules.yaml", "x"); !errors.Is(err, ErrHasRemote) {
		t.Errorf("remote: %v", err)
	}
}

// TestOverwriteRefuses: the rules stay as they are when they cannot be written as a whole.
func TestOverwriteRefuses(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.yaml")
	old, next := []byte("version: 1\n"), []byte("version: 1\nrules: []\n")
	write := func() {
		if err := os.WriteFile(path, old, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if err := Overwrite(path, old, next); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no rules file: %v", err)
	}
	write()
	if err := Overwrite(path, []byte("version: 2\n"), next); !errors.Is(err, ErrChanged) {
		t.Errorf("changed meanwhile: %v", err)
	}
	os.Mkdir(path+".tmp", 0o750)
	if err := Overwrite(path, old, next); err == nil {
		t.Error("written, though a folder stands at the temp file")
	}
	os.Remove(path + ".tmp")
	if b, _ := os.ReadFile(path); !bytes.Equal(b, old) {
		t.Errorf("the rules changed: %q", b)
	}
	if err := Overwrite(path, old, next); err != nil {
		t.Error(err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, next) {
		t.Errorf("rules: %q", b)
	}
	if _, err := os.Lstat(path + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("temp file: %v", err)
	}
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return // the rest needs the permissions of unix
	}
	write()
	link := filepath.Join(dir, "link.yaml")
	os.Symlink(path, link)
	if err := Overwrite(link, old, next); err == nil {
		t.Error("a symlink was replaced")
	}
	os.WriteFile(path+".tmp", nil, 0o600)
	os.Chmod(dir, 0o550) // the temp file can be written, but not renamed
	defer os.Chmod(dir, 0o750)
	if err := Overwrite(path, old, next); !errors.Is(err, os.ErrPermission) {
		t.Errorf("no rename: %v", err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, old) {
		t.Errorf("the rules changed: %q", b)
	}
}

// rulesFile is a rules file and a text for it that is longer than the limit of a full disk.
func rulesFile(t *testing.T, dir string) (path string, old, next []byte) {
	t.Helper()
	path, old = filepath.Join(dir, "rules.yaml"), []byte("version: 1\n")
	if err := os.WriteFile(path, old, 0o640); err != nil {
		t.Fatal(err)
	}
	return path, old, append([]byte("version: 1\n"), bytes.Repeat([]byte("# a long comment\n"), 2000)...)
}

func isRules(t *testing.T, path string, want []byte) {
	t.Helper()
	if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, want) {
		t.Errorf("the rules have %d bytes, want %d (%v)", len(b), len(want), err)
	}
}

// The drive with the rules is not there: nothing is written, not even a new folder in its place.
func TestOverwriteDriveMissing(t *testing.T) {
	drive := filepath.Join(t.TempDir(), "drive")
	os.Mkdir(drive, 0o750)
	path, old, next := rulesFile(t, drive)
	if err := os.Rename(drive, drive+" away"); err != nil {
		t.Fatal(err)
	}
	if err := Overwrite(path, old, next); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("error: %v", err)
	}
	if _, err := os.Lstat(drive); !os.IsNotExist(err) {
		t.Errorf("something was created: %v", err)
	}
	os.Rename(drive+" away", drive)
	isRules(t, path, old)
}

func TestCommitRefuses(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("runs on the Mac")
	}
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	ctx := context.Background()
	if _, err := Commit(ctx, git, dir, "rules.yaml", "x"); !errors.Is(err, ErrNotRepo) {
		t.Errorf("no repository: %v", err)
	}
	if out, err := exec.Command(git, "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	if _, err := Commit(ctx, filepath.Join(dir, "no-git"), dir, "rules.yaml", "x"); !errors.Is(err, ErrCommit) {
		t.Errorf("git is missing: %v", err)
	}
	if _, err := Commit(ctx, git, dir, "rules.yaml", "x"); !errors.Is(err, ErrCommit) {
		t.Errorf("the file is missing: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Commit(cancelled, git, dir, "rules.yaml", "x"); !errors.Is(err, ErrCommit) {
		t.Errorf("cancelled: %v", err)
	}
}
