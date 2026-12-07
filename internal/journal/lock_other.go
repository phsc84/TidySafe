//go:build !unix

package journal

import (
	"errors"
	"os"
)

// TidySafe runs on macOS only (SPEC D7). This stub lets the package compile on
// a Windows development machine so that editors and the portable tests work.
func lockFile(*os.File) error {
	return errors.New("journal: file locking is only implemented for unix systems")
}

func unlockFile(*os.File) {}
