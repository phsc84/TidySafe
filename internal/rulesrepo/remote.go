// Package rulesrepo manages the local rules repository (SPEC §14.4, D10).
//
// The checks read git's config files directly instead of running git: they need no child process
// and work the same in doctor and at start. A config that pulls in other files ([include],
// [includeIf]) is refused, because remotes could hide there.
package rulesrepo

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	// ErrNotRepo: the rules repository is not a git repository.
	ErrNotRepo = errors.New("rulesrepo: not a git repository")
	// ErrHasRemote: a repository has a remote; private rules could be pushed (I14, D10).
	ErrHasRemote = errors.New("rulesrepo: repository has a remote")
	// ErrIncludes: the git config includes other files, so remotes cannot be ruled out.
	ErrIncludes = errors.New("rulesrepo: git config includes other files")
)

var (
	remoteSectionRE  = regexp.MustCompile(`(?i)^\s*\[\s*remote(\s+"[^"]*")?\s*\]`)
	includeSectionRE = regexp.MustCompile(`(?i)^\s*\[\s*include(if)?\b`)
	remoteKeyRE      = regexp.MustCompile(`(?i)^\s*\[\s*remote\s*\.`) // [remote.origin] (deprecated syntax)
)

// gitDir returns the git directory of a work tree root (".git" dir, or the target of a ".git"
// file as used by worktrees), or "" if dir has no .git entry.
func gitDir(dir string) (string, error) {
	p := filepath.Join(dir, ".git")
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("rulesrepo: %w", err)
	}
	if fi.IsDir() {
		return p, nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("rulesrepo: %w", err)
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
	if !ok {
		return "", fmt.Errorf("rulesrepo: %s is not a gitdir file", p)
	}
	target = strings.TrimSpace(target)
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	return target, nil
}

// configHasRemote reports whether a git config file defines a remote. A missing file has none.
func configHasRemote(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("rulesrepo: %w", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case remoteSectionRE.MatchString(line), remoteKeyRE.MatchString(line):
			return fmt.Errorf("%w: %s", ErrHasRemote, path)
		case includeSectionRE.MatchString(line):
			return fmt.Errorf("%w: %s", ErrIncludes, path)
		}
	}
	return sc.Err()
}

// repoHasRemote checks a git dir: its config and, for worktrees, the common dir's config.
func repoHasRemote(gd string) error {
	if err := configHasRemote(filepath.Join(gd, "config")); err != nil {
		return err
	}
	b, err := os.ReadFile(filepath.Join(gd, "commondir"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil { // a remote cannot be ruled out
		return fmt.Errorf("rulesrepo: %w", err)
	}
	common := strings.TrimSpace(string(b))
	if !filepath.IsAbs(common) {
		common = filepath.Join(gd, common)
	}
	return configHasRemote(filepath.Join(common, "config"))
}

// CheckRulesRepo is the first half of S10: repo is a git repository without remotes.
func CheckRulesRepo(repo string) error {
	gd, err := gitDir(repo)
	if err != nil {
		return err
	}
	if gd == "" {
		return fmt.Errorf("%w: %s (run: sudo -u tidysafe git init %s)", ErrNotRepo, repo, repo)
	}
	return repoHasRemote(gd)
}

// CheckNotInRepoWithRemote is the second half of S10: path and its parents are not inside a git
// work tree that has a remote (state_dir, rules_repo, the policy directory).
func CheckNotInRepoWithRemote(path string) error {
	dir := filepath.Clean(path)
	for {
		gd, err := gitDir(dir)
		if err != nil {
			return err
		}
		if gd != "" {
			if err := repoHasRemote(gd); err != nil {
				return fmt.Errorf("%s is inside %s: %w", path, dir, err)
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}
