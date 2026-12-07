package rulesrepo

import (
	"errors"
	"os"
	"path/filepath"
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
