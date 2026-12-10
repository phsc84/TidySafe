//go:build unix

package pipeline

import (
	"os"
	"syscall"
)

// openNoFollow opens a file read-only and refuses a symlink at the last component (§8.3, I3).
func openNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
}
