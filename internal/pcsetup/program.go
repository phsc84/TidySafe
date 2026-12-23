package pcsetup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// ErrNoAdmin: the user did not give Windows the permission to change the program folder.
var ErrNoAdmin = errors.New("no permission of an administrator")

// CopyProgram copies the program self into the install folder. It needs administrator rights and is all
// that setup does with them (§20.3 step 1, C138).
func CopyProgram(self, dir string) error { return copyFile(self, filepath.Join(dir, pcapp.ExeName)) }

// DeleteProgram deletes the program in dir, and dir if nothing else is in it. A running program cannot be
// deleted, but it can be moved on the same volume: then it goes to the folder parking, and parked is its
// new path.
func DeleteProgram(dir, parking string) (parked string, err error) {
	exe := filepath.Join(dir, pcapp.ExeName)
	if err := os.Remove(exe); err != nil && !errors.Is(err, os.ErrNotExist) {
		parked = filepath.Join(parking, fmt.Sprintf("tidysafe-pc-uninstalled-%d.exe", time.Now().UnixNano()))
		if err := os.Rename(exe, parked); err != nil {
			return "", err
		}
	}
	os.Remove(exe + ".new")
	os.Remove(dir)
	return parked, nil
}

// oldExe is the program where versions before C138 installed it; "" if there is none.
func (e *Env) oldExe() string {
	if e.OldProgramDir == "" {
		return ""
	}
	if exe := filepath.Join(e.OldProgramDir, pcapp.ExeName); exists(exe) {
		return exe
	}
	return ""
}

// deleteOld deletes the program of a version before C138. That folder belongs to the user.
func (e *Env) deleteOld() error {
	if e.oldExe() == "" {
		return nil
	}
	_, err := DeleteProgram(e.OldProgramDir, os.TempDir())
	return err
}
