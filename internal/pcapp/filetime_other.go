//go:build !windows

package pcapp

import (
	"os"
	"time"
)

// setTimes gives a file its modification time; the app itself runs on Windows only.
func setTimes(path string, changed time.Time) error { return os.Chtimes(path, time.Time{}, changed) }
