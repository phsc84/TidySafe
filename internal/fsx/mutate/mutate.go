// Package mutate holds the filesystem primitives that change user-visible trees (SPEC §12.2):
// the no-replace rename, mkdir confined to a root, directory fsync and the S5 probe. Only
// executor, rulesrepo, journal and ingest may import it (§5.1, enforced by internal/archtest).
//
// Nothing here overwrites a user document (I2): RenameNoReplace fails with ErrExist instead of
// replacing. RemoveTrashed is the only removal of one, for the purge of the trash (C143); Probe
// removes only its own probe files.
package mutate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/phsc84/tidysafe/internal/fsx"
)

var (
	// ErrExist: the destination exists (EEXIST from the no-replace rename). Callers recompute
	// the name (§11, §12.3 step 7). It wraps fs.ErrExist.
	ErrExist = fmt.Errorf("mutate: destination exists: %w", fs.ErrExist)
	// ErrNotDir: an existing component on the way is not a directory (or is a symlink).
	ErrNotDir = errors.New("mutate: existing entry is not a directory")
	// ErrProbe: the S5 probe did not behave as required.
	ErrProbe = errors.New("mutate: no-replace rename probe failed")
	// ErrUnsupported: the primitive is not implemented on this platform (macOS only, D7).
	ErrUnsupported = errors.New("mutate: only supported on macOS")
)

// DirPerm is the mode of directories created below archive_root (§12.2).
const DirPerm fs.FileMode = 0o750

// Mkdir creates root/rel one component at a time through os.Root, so it cannot leave root
// (§12.2). An existing component is accepted only if Lstat shows a directory. It returns the
// relative paths it created, in order, for the mkdir journal events (§12.3 step 3).
func Mkdir(root, rel string) ([]string, error) {
	if err := fsx.CheckRel(rel); err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("mutate: %w", err)
	}
	defer r.Close()
	var created []string
	cur := ""
	for _, seg := range strings.Split(rel, "/") {
		if cur == "" {
			cur = seg
		} else {
			cur += "/" + seg
		}
		name := filepath.FromSlash(cur)
		fi, err := r.Lstat(name)
		switch {
		case err == nil:
			if !fi.IsDir() {
				return created, fmt.Errorf("%w: %s", ErrNotDir, cur)
			}
			continue
		case !errors.Is(err, fs.ErrNotExist):
			return created, fmt.Errorf("mutate: %w", err)
		}
		if err := r.Mkdir(name, DirPerm); err != nil {
			return created, fmt.Errorf("mutate: mkdir %s: %w", cur, err)
		}
		created = append(created, cur)
		if err := SyncDir(filepath.Dir(filepath.Join(root, name))); err != nil {
			return created, err
		}
	}
	return created, nil
}

// RemoveTrashed removes the file name from the trash folder dir; the caller makes that durable (SyncDir).
// name is one path segment; it cannot leave dir and is never a folder.
func RemoveTrashed(dir, name string) error {
	if err := fsx.CheckRel(name); err != nil || strings.Contains(name, "/") {
		return fmt.Errorf("mutate: not a file name in the trash: %q", name)
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("mutate: %w", err)
	}
	defer r.Close()
	if fi, err := r.Lstat(name); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("mutate: not a regular file in the trash: %q", name)
	}
	if err := r.Remove(name); err != nil {
		return fmt.Errorf("mutate: %w", err)
	}
	return nil
}

// Probe is startup check S5 in dir (state_dir/tmp or archive_root/.tidysafe-probe): a
// no-replace rename onto an existing file must return ErrExist and leave both files intact,
// and onto a free name must succeed. It removes only the files it created.
func Probe(dir string) (err error) {
	prefix := filepath.Join(dir, ".probe-"+strconv.Itoa(os.Getpid()))
	a, b, c := prefix+"-a", prefix+"-b", prefix+"-c"
	defer func() {
		for _, p := range []string{a, b, c} {
			os.Remove(p) // own probe files only
		}
	}()
	for p, content := range map[string]string{a: "a", b: "b"} {
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			return fmt.Errorf("%w: %v", ErrProbe, err)
		}
	}
	if err := RenameNoReplace(a, b); !errors.Is(err, ErrExist) {
		return fmt.Errorf("%w: rename onto an existing file returned %v, want EEXIST", ErrProbe, err)
	}
	if got, _ := os.ReadFile(b); string(got) != "b" {
		return fmt.Errorf("%w: the existing file was replaced", ErrProbe)
	}
	if err := RenameNoReplace(a, c); err != nil {
		return fmt.Errorf("%w: rename to a free name: %v", ErrProbe, err)
	}
	if got, _ := os.ReadFile(c); string(got) != "a" {
		return fmt.Errorf("%w: the renamed file has the wrong content", ErrProbe)
	}
	return nil
}
