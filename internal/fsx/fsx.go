// Package fsx holds read-only filesystem helpers (SPEC §4.2, §12): file identity, relative paths
// confined to a root, canonical roots, the archive marker and volume checks (S2–S4). Everything
// that changes the filesystem lives in fsx/mutate (§5.1).
package fsx

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

var (
	// ErrBadRelPath: a relative path is empty, absolute, not NFC, or has "", "." or ".." segments.
	ErrBadRelPath = errors.New("fsx: invalid relative path")
	// ErrNotCanonical: a root is not absolute or resolves elsewhere through symlinks (S2).
	ErrNotCanonical = errors.New("fsx: path is not canonical")
	// ErrSymlink: a path component inside a root is a symlink or not a directory (I3).
	ErrSymlink = errors.New("fsx: symlink or non-directory in path")
	// ErrMarker: the archive marker is missing, not a regular file or does not match (S4).
	ErrMarker = errors.New("fsx: archive marker mismatch")
	// ErrVolume: the roots are not on one APFS volume (S3, D4).
	ErrVolume = errors.New("fsx: volume check failed")
)

// MarkerName is the archive marker file below archive_root (§6.2, S4).
const MarkerName = ".tidysafe-root"

// Names of the ingest agent's temp files in the inbox: prefix, ULID, suffix (§22.4.3). The scan
// never lists them; the agent removes only names of this form (I16).
const (
	IngestTempPrefix = ".tidysafe-ingest-"
	IngestTempSuffix = ".part"
)

// Identity identifies a file version (§5.3): device, inode, size and modification time.
type Identity struct {
	Dev     uint64
	Ino     uint64
	Size    int64
	MTimeNs int64
}

// Info is the Lstat result the pipeline and the executor need.
type Info struct {
	Identity Identity
	Mode     fs.FileMode
	Nlink    uint64
	Dataless bool // iCloud placeholder (SF_DATALESS): reading it would wait for a download (§22.4.3)
}

// Regular reports a regular file that is not a symlink.
func (i Info) Regular() bool { return i.Mode.IsRegular() }

// Lstat returns the identity of path without following a final symlink.
func Lstat(path string) (Info, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return Info{}, err
	}
	return infoOf(fi)
}

// CheckRel validates a slash-separated path relative to a root (§5.3 Loc.Path): not empty,
// not absolute, NFC, no NUL or backslash, no "", "." or ".." segment.
func CheckRel(rel string) error {
	if rel == "" || strings.HasPrefix(rel, "/") || !utf8.ValidString(rel) ||
		!norm.NFC.IsNormalString(rel) || strings.ContainsAny(rel, "\x00\\") {
		return fmt.Errorf("%w: %q", ErrBadRelPath, rel)
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%w: %q", ErrBadRelPath, rel)
		}
	}
	return nil
}

// Join returns root/rel after CheckRel. root must be canonical (CheckCanonical).
func Join(root, rel string) (string, error) {
	if err := CheckRel(rel); err != nil {
		return "", err
	}
	return filepath.Join(root, filepath.FromSlash(rel)), nil
}

// CheckCanonical verifies that root is absolute, clean and free of symlinks: it resolves to
// itself (S2). On macOS, /var and /tmp are symlinks to /private/...; configure the real path.
func CheckCanonical(root string) error {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return fmt.Errorf("%w: %q", ErrNotCanonical, root)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("fsx: %w", err)
	}
	if real != root {
		return fmt.Errorf("%w: %q resolves to %q", ErrNotCanonical, root, real)
	}
	fi, err := os.Lstat(root)
	if err != nil {
		return fmt.Errorf("fsx: %w", err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%w: %q is not a directory", ErrNotCanonical, root)
	}
	return nil
}

// CheckDirChain verifies that every existing component of root/rel below root is a real
// directory, not a symlink (I3). Missing components are fine (they are created by mutate.Mkdir).
// The final component is checked too, so pass the directory part for file paths.
func CheckDirChain(root, rel string) error {
	if err := CheckRel(rel); err != nil {
		return err
	}
	cur := root
	for _, seg := range strings.Split(rel, "/") {
		cur = filepath.Join(cur, seg)
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("fsx: %w", err)
		}
		if !fi.IsDir() { // a symlink to a directory is not IsDir under Lstat
			return fmt.Errorf("%w: %q", ErrSymlink, cur)
		}
	}
	return nil
}

// ReadMarker returns the trimmed content of archive_root/.tidysafe-root, which must be a small
// regular file (not a symlink).
func ReadMarker(archiveRoot string) (string, error) {
	path := filepath.Join(archiveRoot, MarkerName)
	fi, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrMarker, err)
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %s is not a regular file", ErrMarker, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrMarker, err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1024))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrMarker, err)
	}
	return strings.TrimSpace(string(b)), nil
}

// CheckMarker is S4: the marker content equals paths.archive_root_id. UUIDs compare
// case-insensitively (uuidgen prints uppercase).
func CheckMarker(archiveRoot, wantID string) error {
	got, err := ReadMarker(archiveRoot)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, strings.TrimSpace(wantID)) {
		return fmt.Errorf("%w: %s contains %q, policy expects %q", ErrMarker, filepath.Join(archiveRoot, MarkerName), got, wantID)
	}
	return nil
}

// Volume describes the filesystem a path lives on.
type Volume struct {
	Dev    uint64 // st_dev of the path
	FSType string // e.g. "apfs"
	FreeMB uint64 // space available to unprivileged users
	// IgnoresOwnership: mounted with "Ignore ownership on this volume" (MNT_IGNORE_OWNERSHIP,
	// noowners). Every file then appears owned by the accessing user, which defeats §6.2.
	IgnoresOwnership bool
}

// / CheckSameAPFS is S3: all paths share one st_dev, the filesystem type is apfs (D4) and the
// volume honors ownership (§6.2 separates the daemon user from the admin user by owner and group).
func CheckSameAPFS(paths ...string) error {
	var first Volume
	for i, p := range paths {
		v, err := VolumeOf(p)
		if err != nil {
			return err
		}
		if v.FSType != "apfs" {
			return fmt.Errorf("%w: %s is on %q, not apfs", ErrVolume, p, v.FSType)
		}
		if v.IgnoresOwnership {
			return fmt.Errorf("%w: %s is on a volume that ignores ownership (Finder: Get Info, untick \"Ignore ownership on this volume\")", ErrVolume, p)
		}
		if i == 0 {
			first = v
		} else if v.Dev != first.Dev {
			return fmt.Errorf("%w: %s and %s are on different volumes", ErrVolume, paths[0], p)
		}
	}
	return nil
}

// InfoOf converts a FileInfo (e.g. from an open file's Stat) into Info, so an opened file can be
// compared with the Lstat result it was chosen by (§8.3).
func InfoOf(fi fs.FileInfo) (Info, error) { return infoOf(fi) }
