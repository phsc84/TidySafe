//go:build windows

package win

import (
	"errors"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProgramDir is C:\Program Files\TidySafe, the install folder (§20.3 step 1). Windows names the folder,
// not the environment: the user's programs can change that, and the elevated step writes there.
func ProgramDir() (string, error) {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "TidySafe"), nil
}

// SystemTemp is the TEMP folder of Windows itself, on the volume of the program folder.
func SystemTemp() (string, error) {
	dir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Temp"), nil
}

// DeleteAtRestart lets Windows delete a file at its next start; it needs administrator rights.
func DeleteAtRestart(path string) error {
	return windows.MoveFileEx(ptr(path), nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
}

// shellExecuteInfo is SHELLEXECUTEINFOW.
type shellExecuteInfo struct {
	size       uint32
	mask       uint32
	hwnd       windows.HWND
	verb       *uint16
	file       *uint16
	parameters *uint16
	directory  *uint16
	show       int32
	instApp    windows.Handle
	idList     uintptr
	class      *uint16
	keyClass   windows.Handle
	hotKey     uint32
	icon       windows.Handle
	process    windows.Handle
}

var procShellExecuteExW = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// RunElevated runs exe with administrator rights, for which Windows asks the user, and waits for its
// end. The error is ERROR_CANCELLED if the user said no, else the one the program ended with (ExitCode).
// The arguments are fixed words, never user input.
func RunElevated(exe string, args ...string) error { return runWait("runas", exe, args...) }

func runWait(verb, exe string, args ...string) error {
	const noCloseProcess, noAsync, noErrorBox = 0x40, 0x100, 0x400 // setup shows the error
	in := shellExecuteInfo{mask: noCloseProcess | noAsync | noErrorBox, verb: ptr(verb), file: ptr(exe),
		parameters: ptr(strings.Join(args, " ")), directory: ptr(filepath.Dir(exe)), show: windows.SW_HIDE}
	in.size = uint32(unsafe.Sizeof(in))
	if r, _, err := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&in))); r == 0 {
		return err
	}
	if in.process == 0 {
		return errors.New("no process was started")
	}
	defer windows.CloseHandle(in.process)
	if _, err := windows.WaitForSingleObject(in.process, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(in.process, &code); err != nil {
		return err
	}
	if code != 0 {
		return windows.Errno(code)
	}
	return nil
}

// ExitCode is the exit code that tells RunElevated the error err.
func ExitCode(err error) int {
	var no windows.Errno
	switch {
	case err == nil:
		return 0
	case errors.As(err, &no) && no != 0:
		return int(no)
	}
	return int(windows.ERROR_GEN_FAILURE)
}
