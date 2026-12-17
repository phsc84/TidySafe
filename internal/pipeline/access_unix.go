//go:build unix

package pipeline

import (
	"fmt"
	"io/fs"
	"syscall"

	"golang.org/x/sys/unix"
)

// notWritable is S6/S8: the effective user (the daemon user) must not have write access
// (faccessat W_OK with AT_EACCESS, §6.7). A missing path also fails.
func notWritable(path string) error {
	err := unix.Faccessat(unix.AT_FDCWD, path, unix.W_OK, unix.AT_EACCESS)
	switch err {
	case nil:
		return fmt.Errorf("%s is writable by uid %d", path, unix.Geteuid())
	case unix.EACCES, unix.EROFS, unix.EPERM:
		return nil
	default:
		return fmt.Errorf("%s: %w", path, err)
	}
}

// writable: the daemon user can create files in the folder (access rights and ACLs count).
func writable(path string) error {
	if err := unix.Faccessat(unix.AT_FDCWD, path, unix.W_OK|unix.X_OK, unix.AT_EACCESS); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func executable(path string) error {
	return unix.Faccessat(unix.AT_FDCWD, path, unix.X_OK, unix.AT_EACCESS)
}

// ownerUID is the owner of a file (S14).
func ownerUID(fi fs.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

// readableDir: the effective user can list the folder (S15).
func readableDir(path string) error {
	if err := unix.Faccessat(unix.AT_FDCWD, path, unix.R_OK|unix.X_OK, unix.AT_EACCESS); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
