//go:build !darwin

package secrets

import (
	"errors"
	"os"
)

// isTerminal: echo control is implemented for macOS only (D7). Elsewhere the input is read as
// a plain line, which is enough for tests and development.
func isTerminal(*os.File) bool { return false }

func disableEcho(*os.File) (func(), error) {
	return nil, errors.New("secrets: hidden input is only supported on macOS")
}
