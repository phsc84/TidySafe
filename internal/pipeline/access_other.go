//go:build !unix

package pipeline

import (
	"errors"
	"io/fs"
	"os"
)

var errAccessUnsupported = errors.New("access checks are only supported on macOS (D7)")

// notWritable and executable fail closed outside unix; TidySafe runs on macOS only (D7).
func notWritable(string) error { return errAccessUnsupported }
func executable(string) error  { return errAccessUnsupported }

// writable is checked on macOS only (D7).
func writable(string) error { return nil }

// ownerUID is not known outside unix.
func ownerUID(fs.FileInfo) (uint32, bool) { return 0, false }

// readableDir lists the folder.
func readableDir(path string) error {
	_, err := os.ReadDir(path)
	return err
}
