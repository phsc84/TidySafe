//go:build windows

package win32

//lint:file-ignore ST1003 names follow the Windows SDK headers, so they match the Win32 documentation

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	comdlg32                       = windows.NewLazySystemDLL("comdlg32.dll")
	procGetSaveFileNameW           = comdlg32.NewProc("GetSaveFileNameW")
	procCommDlgExtendedError       = comdlg32.NewProc("CommDlgExtendedError")
	shell32                        = windows.NewLazySystemDLL("shell32.dll")
	procSHParseDisplayName         = shell32.NewProc("SHParseDisplayName")
	procSHOpenFolderAndSelectItems = shell32.NewProc("SHOpenFolderAndSelectItems")
	procCoTaskMemFree              = ole32.NewProc("CoTaskMemFree")
	procCoUninitialize             = ole32.NewProc("CoUninitialize")
)

// openFileName is OPENFILENAMEW.
type openFileName struct {
	Size           uint32
	Owner          HWND
	Instance       uintptr
	Filter         *uint16
	CustomFilter   *uint16
	MaxCustFilter  uint32
	FilterIndex    uint32
	File           *uint16
	MaxFile        uint32
	FileTitle      *uint16
	MaxFileTitle   uint32
	InitialDir     *uint16
	Title          *uint16
	Flags          uint32
	FileOffset     uint16
	FileExtension  uint16
	DefExt         *uint16
	CustData       uintptr
	Hook           uintptr
	TemplateName   *uint16
	Reserved       uintptr
	ReservedNumber uint32
	FlagsEx        uint32
}

// SaveDialog asks where to save a file; ok is false when the user cancels. name is a clean file name.
func SaveDialog(owner HWND, title, name string) (path string, ok bool, err error) {
	const overwritePrompt, hideReadOnly, noChangeDir, pathMustExist, explorer, dontAddToRecent = 0x2, 0x4, 0x8, 0x800, 0x80000, 0x2000000
	buf := make([]uint16, 32768)
	copy(buf[:len(buf)-1], windows.StringToUTF16(name))
	ext := strings.TrimPrefix(filepath.Ext(name), ".")
	filter := "All files (*.*)\x00*.*\x00\x00"
	if ext != "" {
		filter = strings.ToUpper(ext) + " file (*." + ext + ")\x00*." + ext + "\x00" + filter
	}
	var utf []uint16
	for _, part := range strings.Split(filter, "\x00") {
		utf = append(utf, windows.StringToUTF16(part)...)
	}
	o := openFileName{Owner: owner, Filter: &utf[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)), Title: UTF16(title),
		Flags: overwritePrompt | hideReadOnly | noChangeDir | pathMustExist | explorer | dontAddToRecent}
	if ext != "" {
		o.DefExt = UTF16(ext)
	}
	o.Size = uint32(unsafe.Sizeof(o))
	r, _, _ := procGetSaveFileNameW.Call(uintptr(unsafe.Pointer(&o)))
	runtime.KeepAlive(buf)
	runtime.KeepAlive(utf)
	if r == 0 {
		if code, _, _ := procCommDlgExtendedError.Call(); code != 0 {
			return "", false, fmt.Errorf("GetSaveFileName failed: 0x%04X", uint32(code))
		}
		return "", false, nil
	}
	return windows.UTF16ToString(buf), true, nil
}

// ShowInFolder opens Explorer with the file selected. It never opens the file itself. It can wait for a
// network drive, so it does not run on a window's thread.
func ShowInFolder(path string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := InitCOM(); err != nil {
		return err
	}
	defer procCoUninitialize.Call()
	var item uintptr
	if hr, _, _ := procSHParseDisplayName.Call(uintptr(unsafe.Pointer(UTF16(path))), 0, uintptr(unsafe.Pointer(&item)), 0, 0); int32(hr) < 0 || item == 0 {
		return fmt.Errorf("SHParseDisplayName failed: 0x%08X", uint32(hr))
	}
	defer procCoTaskMemFree.Call(item)
	if hr, _, _ := procSHOpenFolderAndSelectItems.Call(item, 0, 0, 0); int32(hr) < 0 {
		return fmt.Errorf("SHOpenFolderAndSelectItems failed: 0x%08X", uint32(hr))
	}
	return nil
}
