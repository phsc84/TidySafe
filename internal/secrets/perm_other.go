//go:build !unix

package secrets

import "os"

// checkModeOwner: Windows has no unix mode bits or uids. TidySafe runs on macOS only (D7);
// this stub lets the package build and its portable tests run on the development PC.
func checkModeOwner(string, os.FileInfo, int) error { return nil }

// syncDir: directories cannot be fsynced on Windows; see checkModeOwner.
func syncDir(string) error { return nil }
