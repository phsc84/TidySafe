//go:build unix

package pipeline

import (
	"fmt"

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
