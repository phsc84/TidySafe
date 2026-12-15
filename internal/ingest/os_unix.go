//go:build unix

package ingest

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

var errLocked = errors.New("ingest: upload folder locked by another agent")

// lockDir takes an exclusive flock on the open upload folder; closing it releases the lock. It
// needs no lock file, which the agent may not create (I16).
func lockDir(f *os.File) error {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return errLocked
	}
	return err
}

// openNoFollow refuses a symlink at the last component.
func openNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
}

// ownGroup gives the new inbox copy the agent's own primary group (staff for the admin user), so
// a filed document has the owner and group of the user's other files. The inbox would give it the
// group tidysafe; the daemon reads it through the ACL it inherits from the inbox (§22.4.6).
func ownGroup(f *os.File) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	gid := os.Getgid()
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Gid) == gid {
		return nil
	}
	return f.Chown(-1, gid)
}
