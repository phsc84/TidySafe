package rulesrepo

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func repo(t *testing.T, config string) string {
	t.Helper()
	dir := t.TempDir()
	if config != "-" {
		os.MkdirAll(filepath.Join(dir, ".git"), 0o750)
		os.WriteFile(filepath.Join(dir, ".git", "config"), []byte(config), 0o640)
	}
	return dir
}

func TestCheckRulesRepo(t *testing.T) {
	tests := map[string]struct {
		config string
		want   error
	}{
		"no remote":      {"[core]\n\tbare = false\n[user]\n\tname = tidysafe\n", nil},
		"empty config":   {"", nil},
		"not a repo":     {"-", ErrNotRepo},
		"remote":         {"[core]\n[remote \"origin\"]\n\turl = https://example.org/r.git\n", ErrHasRemote},
		"remote spacing": {"  [ REMOTE \"x\" ]\n", ErrHasRemote},
		"old syntax":     {"[remote.origin]\n", ErrHasRemote},
		"include":        {"[include]\n\tpath = ../other\n", ErrIncludes},
		"includeIf":      {"[includeIf \"gitdir:~/x\"]\n\tpath = y\n", ErrIncludes},
	}
	for name, tc := range tests {
		err := CheckRulesRepo(repo(t, tc.config))
		if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
}

func TestWorktreeGitFile(t *testing.T) {
	main := repo(t, "[remote \"origin\"]\n")
	wtGit := filepath.Join(main, ".git", "worktrees", "wt")
	os.MkdirAll(wtGit, 0o750)
	os.WriteFile(filepath.Join(wtGit, "commondir"), []byte("../..\n"), 0o640)
	wt := t.TempDir()
	os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+wtGit+"\n"), 0o640)
	if err := CheckRulesRepo(wt); !errors.Is(err, ErrHasRemote) {
		t.Errorf("worktree of a repo with a remote: %v", err)
	}
}

// What cannot be read is not the same as no remote.
func TestWorktreeNotReadable(t *testing.T) {
	r := repo(t, "[core]\n")
	if err := CheckRulesRepo(r); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(r, ".git", "commondir"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := CheckRulesRepo(r); err == nil {
		t.Error("accepted, although a remote cannot be ruled out")
	}
}

func TestCheckNotInRepoWithRemote(t *testing.T) {
	top := repo(t, "[remote \"origin\"]\n")
	nested := filepath.Join(top, "a", "b")
	os.MkdirAll(nested, 0o750)
	if err := CheckNotInRepoWithRemote(nested); !errors.Is(err, ErrHasRemote) {
		t.Errorf("inside a repo with a remote: %v", err)
	}
	clean := repo(t, "[core]\n")
	os.MkdirAll(filepath.Join(clean, "state"), 0o750)
	if err := CheckNotInRepoWithRemote(filepath.Join(clean, "state")); err != nil {
		t.Errorf("inside a repo without a remote: %v", err)
	}
}

// TestStrangeGitFiles: a repository that cannot be understood counts as unsafe, not as one without a remote.
func TestStrangeGitFiles(t *testing.T) {
	file := func(content string) string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte(content), 0o640); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	for _, check := range []func(string) error{CheckRulesRepo, CheckNotInRepoWithRemote} {
		if err := check(file("hello")); err == nil || !strings.Contains(err.Error(), "not a gitdir file") {
			t.Errorf("a .git file with something else: %v", err)
		}
	}
	dir := file("gitdir: ../real\n") // relative to the work tree
	real := filepath.Join(filepath.Dir(dir), "real")
	os.MkdirAll(real, 0o750)
	defer os.RemoveAll(real)
	os.WriteFile(filepath.Join(real, "config"), []byte("[core]\n"), 0o640)
	if err := CheckRulesRepo(dir); err != nil {
		t.Errorf("relative gitdir without a remote: %v", err)
	}
	os.WriteFile(filepath.Join(real, "config"), []byte("[remote \"origin\"]\n"), 0o640)
	if err := CheckRulesRepo(dir); !errors.Is(err, ErrHasRemote) {
		t.Errorf("relative gitdir with a remote: %v", err)
	}
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return // the rest needs the permissions of unix
	}
	os.Chmod(filepath.Join(real, "config"), 0)
	if err := CheckRulesRepo(dir); !errors.Is(err, os.ErrPermission) {
		t.Errorf("unreadable config: %v", err)
	}
	os.Chmod(filepath.Join(dir, ".git"), 0)
	if err := CheckRulesRepo(dir); !errors.Is(err, os.ErrPermission) {
		t.Errorf("unreadable .git file: %v", err)
	}
	os.Chmod(dir, 0)
	defer os.Chmod(dir, 0o750)
	if err := CheckNotInRepoWithRemote(filepath.Join(dir, "state")); !errors.Is(err, os.ErrPermission) {
		t.Errorf("unreadable folder: %v", err)
	}
}
