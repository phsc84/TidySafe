package pcapp

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// setTimes gives a file its modification time, and the same creation time: iCloud Drive for Windows
// raises the modification time of a new file to its creation time if that is later (C244).
func setTimes(path string, changed time.Time) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	ft := syscall.NsecToFiletime(changed.UnixNano())
	return errors.Join(syscall.SetFileTime(syscall.Handle(f.Fd()), &ft, nil, &ft), f.Close())
}
