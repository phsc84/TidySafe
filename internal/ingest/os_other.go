//go:build !unix

package ingest

import (
	"errors"
	"os"
)

var errLocked = errors.New("ingest: upload folder locked by another agent")

// The agent runs on macOS only (D7); these let the package build on the development PC.
func lockDir(*os.File) error { return nil }

func openNoFollow(path string) (*os.File, error) { return os.Open(path) }

func ownGroup(*os.File) error { return nil }
