package mutate

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// RenameNoReplace renames src to dst and fails with ErrExist if dst exists, atomically
// (renamex_np with RENAME_EXCL, §12.2). On case-insensitive APFS a name differing only in
// case also counts as existing.
func RenameNoReplace(src, dst string) error {
	err := unix.RenamexNp(src, dst, unix.RENAME_EXCL)
	if errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("%w: %s", ErrExist, dst)
	}
	if err != nil {
		return &os.LinkError{Op: "renamex_np", Old: src, New: dst, Err: err}
	}
	return nil
}

// SyncDir fsyncs a directory so renames and creations in it are durable (§12.2, §12.3 step 8).
func SyncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("mutate: %w", err)
	}
	defer f.Close()
	if err := f.Sync(); err != nil {
		return fmt.Errorf("mutate: fsync %s: %w", dir, err)
	}
	return nil
}
