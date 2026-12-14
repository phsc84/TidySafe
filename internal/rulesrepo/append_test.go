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
	r := NewRule{ID: "r-0005", Category: "rechnung", Issuer: "Muster & Co", Origin: "rv-000007", CreatedAt: "2026-12-14T10:00:00Z", Priority: 100,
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
	if len(c.File.Rules) != 5 || got.ID != "r-0005" || got.Match.All[0].Value[0] != nasty || got.Set.Issuer != "Muster & Co" || got.Meta.Origin != "rv-000007" || got.Meta.CreatedBy != "review" {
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
