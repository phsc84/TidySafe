//go:build unix

package secrets

import (
	"fmt"
	"os"
	"syscall"
)

// checkModeOwner requires mode 0600 exactly and the given owner uid (S9).
func checkModeOwner(path string, fi os.FileInfo, owner int) error {
	if perm := fi.Mode().Perm(); perm != FileMode || fi.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return fmt.Errorf("%w: %s has mode %v, want %v", ErrInsecure, path, fi.Mode(), FileMode)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%w: %s: no owner information", ErrInsecure, path)
	}
	if int(st.Uid) != owner {
		return fmt.Errorf("%w: %s is owned by uid %d, want %d", ErrInsecure, path, st.Uid, owner)
	}
	return nil
}

// syncDir fsyncs a directory so a rename or link in it is durable.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("secrets: %w", err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("secrets: fsync %s: %w", dir, err)
	}
	return nil
}
