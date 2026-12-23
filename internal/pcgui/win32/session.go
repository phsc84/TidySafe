//go:build windows

package win32

import "unsafe"

var (
	procSetThreadExecutionState = kernel32.NewProc("SetThreadExecutionState")
	procFindWindowW             = user32.NewProc("FindWindowW")
	procFlashWindowEx           = user32.NewProc("FlashWindowEx")
	procGetForeground           = user32.NewProc("GetForegroundWindow")
	procRegisterWinMsg          = user32.NewProc("RegisterWindowMessageW")
)

// KeepAwake keeps Windows from going to sleep while on is true; it belongs to the calling thread.
func KeepAwake(on bool) {
	const continuous, systemRequired = 0x80000000, 0x00000001
	state := uintptr(continuous)
	if on {
		state |= systemRequired
	}
	procSetThreadExecutionState.Call(state)
}

// FindWindow returns the top-level window of class, 0 if there is none.
func FindWindow(class string) HWND {
	r, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(UTF16(class))), 0)
	return HWND(r)
}

// RegisteredMessage returns the number of the message name, the same in every process.
func RegisteredMessage(name string) uint32 {
	r, _, _ := procRegisterWinMsg.Call(uintptr(unsafe.Pointer(UTF16(name))))
	return uint32(r)
}

// flashWInfo is FLASHWINFO.
type flashWInfo struct {
	Size    uint32
	Hwnd    HWND
	Flags   uint32
	Count   uint32
	Timeout uint32
}

// FlashUntilActive flashes the window's taskbar button until the window is activated.
func FlashUntilActive(hwnd HWND) {
	const all, timerNoForeground = 0x3, 0xC
	fi := flashWInfo{Hwnd: hwnd, Flags: all | timerNoForeground}
	fi.Size = uint32(unsafe.Sizeof(fi))
	procFlashWindowEx.Call(uintptr(unsafe.Pointer(&fi)))
}

// IsForeground reports whether hwnd is the foreground window.
func IsForeground(hwnd HWND) bool {
	r, _, _ := procGetForeground.Call()
	return HWND(r) == hwnd
}

var procAllowSetForeground = user32.NewProc("AllowSetForegroundWindow")

// AllowForeground lets any process bring its window to the front, which this one may do now.
func AllowForeground() { procAllowSetForeground.Call(0xFFFFFFFF) }

// Keys and messages of edit controls.
const (
	VK_LEFT  = 0x25
	VK_RIGHT = 0x27
	VK_PRIOR = 0x21
	VK_NEXT  = 0x22

	EM_SCROLLCARET  = 0x00B7
	EM_SETLIMITTEXT = 0x00C5
)
