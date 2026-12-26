//go:build windows

package win

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// FileVersion reads the product version of a program from its properties, where the build puts the
// version of the build (SPEC §4.4), without starting it.
func FileVersion(exe string) (string, error) {
	if _, err := os.Stat(exe); err != nil {
		return "", err
	}
	size, err := windows.GetFileVersionInfoSize(exe, nil)
	if err != nil {
		return "", fmt.Errorf("%s has no version: %w", exe, err)
	}
	info := make([]byte, size)
	if err := windows.GetFileVersionInfo(exe, 0, size, unsafe.Pointer(&info[0])); err != nil {
		return "", fmt.Errorf("%s has no version: %w", exe, err)
	}
	var text *uint16
	var n uint32
	// 0409 04B0: English (United States), Unicode, as safekit's winres writes it.
	if err := windows.VerQueryValue(unsafe.Pointer(&info[0]), `\StringFileInfo\040904B0\ProductVersion`, unsafe.Pointer(&text), &n); err != nil {
		return "", fmt.Errorf("%s has no version: %w", exe, err)
	}
	return windows.UTF16PtrToString(text), nil
}
