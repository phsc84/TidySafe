package rulesrepo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Appending a rule and committing it (SPEC §14.4). rules.yaml only ever grows here: the old bytes
// stay as they are, comments included.

// ErrCommit says that the rule is in force, but git did not record it.
var ErrCommit = errors.New("rulesrepo: commit failed")

// Leaf is one condition of a new rule; all of them have to apply.
type Leaf struct{ Field, Op, Value string }

// NewRule is a rule to append.
type NewRule struct {
	ID, Category, Issuer, Origin, CreatedAt string
	Priority                                int
	All                                     []Leaf
}

var idRE = regexp.MustCompile(`^r-(\d{4,})$`)

// NextID is the id after the highest one.
func NextID(ids []string) string {
	last := 0
	for _, id := range ids {
		if m := idRE.FindStringSubmatch(id); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				last = max(last, n)
			}
		}
	}
	return fmt.Sprintf("r-%04d", last+1)
}

// Extend returns old with the rule at its end. The caller parses the result before writing it: a
// file that cannot be extended this way (e.g. `rules: []`) does not parse or lacks the rule.
func Extend(old []byte, r NewRule) []byte {
	var b bytes.Buffer
	b.Write(old)
	if len(old) > 0 && old[len(old)-1] != '\n' {
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "\n  - id: %s\n    enabled: true\n    priority: %d\n    match:\n      all:\n", r.ID, r.Priority)
	for _, l := range r.All {
		fmt.Fprintf(&b, "        - { field: %s, %s: %s }\n", l.Field, l.Op, quote(l.Value))
	}
	fmt.Fprintf(&b, "    set: { category: %s, issuer: %s }\n    meta: { created_at: %s, created_by: review, origin: %s }\n",
		quote(r.Category), quote(r.Issuer), quote(r.CreatedAt), quote(r.Origin))
	return b.Bytes()
}

// quote writes a double-quoted YAML string; JSON strings are valid ones.
func quote(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSpace(b.String())
}

// Replace writes the extended file: temp file, fsync, rename, fsync of the folder. It refuses if
// the file is no longer the one it extends, or if next does not begin with it.
func Replace(path string, old, next []byte) error {
	if !bytes.HasPrefix(next, old) {
		return errors.New("rulesrepo: the new rules do not extend the old ones")
	}
	return Overwrite(path, old, next)
}

// ErrChanged says that the rules file is no longer the one a change was made from.
var ErrChanged = errors.New("rulesrepo: the rules file changed meanwhile")

// Overwrite writes a rules file the user edited as a whole (§14.5) the way Replace writes an
// extended one. It refuses with ErrChanged if the file is no longer old.
func Overwrite(path string, old, next []byte) error {
	now, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("rulesrepo: %w", err)
	}
	if !bytes.Equal(now, old) {
		return ErrChanged
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return errors.New("rulesrepo: the rules file is not a regular file")
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return fmt.Errorf("rulesrepo: %w", err)
	}
	_, err = f.Write(next)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("rulesrepo: %w", err)
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		d.Sync() // not possible on every system
		d.Close()
	}
	return nil
}

// Commit records file in the repository and returns the commit. It refuses a repository with a
// remote (I14). Hooks, signatures and the user's own git settings are not used.
func Commit(ctx context.Context, git, repo, file, message string) (string, error) {
	if err := CheckRulesRepo(repo); err != nil {
		return "", err
	}
	run := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, git, append([]string{"-C", repo, "-c", "safe.directory=" + repo, "-c", "core.hooksPath=/dev/null",
			"-c", "commit.gpgsign=false", "-c", "user.name=tidysafe", "-c", "user.email=tidysafe@localhost"}, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("%w: git %s: %v", ErrCommit, args[0], err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	if remotes, err := run("remote"); err != nil {
		return "", err
	} else if remotes != "" {
		return "", ErrHasRemote
	}
	if _, err := run("add", "--", file); err != nil {
		return "", err
	}
	if _, err := run("commit", "-q", "-m", message, "--", file); err != nil {
		return "", err
	}
	return run("rev-parse", "HEAD")
}
