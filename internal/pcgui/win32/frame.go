//go:build windows

package win32

//lint:file-ignore ST1003 names follow the Windows SDK headers, so they match the Win32 documentation

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dwmapi                    = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

// Attributes of a window's frame (Windows 11). Their colors are COLORREFs;
// DWMWA_COLOR_DEFAULT is the color Windows would use.
const (
	DWMWA_CAPTION_COLOR = 35
	DWMWA_TEXT_COLOR    = 36
	DWMWA_COLOR_DEFAULT = 0xFFFFFFFF
)

// SetFrameColor sets a color of the frame of hwnd. A Windows that doesn't
// know the attribute keeps its own color.
func SetFrameColor(hwnd HWND, attribute, color uint32) {
	procDwmSetWindowAttribute.Call(uintptr(hwnd), uintptr(attribute), uintptr(unsafe.Pointer(&color)), unsafe.Sizeof(color))
}
