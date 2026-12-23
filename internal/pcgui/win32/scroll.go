//go:build windows

package win32

//lint:file-ignore ST1003 names follow the Windows SDK headers, so they match the Win32 documentation

import "unsafe"

var (
	procSetScrollInfo = user32.NewProc("SetScrollInfo")
	procGetScrollInfo = user32.NewProc("GetScrollInfo")
)

// Scrolling.
const (
	WM_MOUSEWHEEL = 0x020A
	SB_VERT       = 1
	SB_LINEUP     = 0
	SB_LINEDOWN   = 1
	SB_PAGEUP     = 2
	SB_PAGEDOWN   = 3
	SB_THUMBTRACK = 5
	SB_TOP        = 6
	sifRange      = 0x1
	sifPage       = 0x2
	sifPos        = 0x4
	sifTrackPos   = 0x10
	WHEEL_DELTA   = 120
)

// scrollInfo is SCROLLINFO.
type scrollInfo struct {
	Size     uint32
	Mask     uint32
	Min, Max int32
	Page     uint32
	Pos      int32
	TrackPos int32
}

// SetVScroll sets the vertical scroll bar of hwnd for content of height
// total shown in page pixels at pos; the bar hides when everything fits.
func SetVScroll(hwnd HWND, total, page, pos int32) {
	si := scrollInfo{Mask: sifRange | sifPage | sifPos, Max: max(total-1, 0), Page: uint32(max(page, 0)), Pos: pos}
	si.Size = uint32(unsafe.Sizeof(si))
	procSetScrollInfo.Call(uintptr(hwnd), SB_VERT, uintptr(unsafe.Pointer(&si)), 1)
}

// VScrollTrack returns the position of the vertical scroll box while it is
// dragged.
func VScrollTrack(hwnd HWND) int32 {
	si := scrollInfo{Mask: sifTrackPos}
	si.Size = uint32(unsafe.Sizeof(si))
	procGetScrollInfo.Call(uintptr(hwnd), SB_VERT, uintptr(unsafe.Pointer(&si)))
	return si.TrackPos
}

// vScrollAtEnd reports whether the last line of hwnd is in view: its
// vertical scroll bar is at the bottom, or it has none.
func vScrollAtEnd(hwnd HWND) bool {
	si := scrollInfo{Mask: sifRange | sifPage | sifPos}
	si.Size = uint32(unsafe.Sizeof(si))
	if r, _, _ := procGetScrollInfo.Call(uintptr(hwnd), SB_VERT, uintptr(unsafe.Pointer(&si))); r == 0 {
		return true
	}
	return si.Page == 0 || int64(si.Pos)+int64(si.Page) >= int64(si.Max)
}

// charRange is CHARRANGE.
type charRange struct{ Min, Max int32 }

// AppendRichText adds the RTF rtf at the end of the rich edit hwnd, as a
// terminal does: when its last line was in view, it scrolls to the new end;
// otherwise the view stays where the user reads. The selection is kept, so
// Copy copies what was selected.
func AppendRichText(hwnd HWND, rtf string) {
	atEnd := vScrollAtEnd(hwnd)
	first := int(SendMessage(hwnd, EM_GETFIRSTVISIBLELINE, 0, 0))
	var sel charRange
	end := charRange{Min: -1, Max: -1}
	st := SetTextEx{Flags: ST_SELECTION, Codepage: CP_UTF8}
	b := append([]byte(rtf), 0)
	SendMessage(hwnd, WM_SETREDRAW, 0, 0)
	SendMessage(hwnd, EM_EXGETSEL, 0, uintptr(unsafe.Pointer(&sel)))
	SendMessage(hwnd, EM_EXSETSEL, 0, uintptr(unsafe.Pointer(&end)))
	SendMessage(hwnd, EM_SETTEXTEX, uintptr(unsafe.Pointer(&st)), uintptr(unsafe.Pointer(&b[0])))
	SendMessage(hwnd, EM_EXSETSEL, 0, uintptr(unsafe.Pointer(&sel)))
	SendMessage(hwnd, WM_SETREDRAW, 1, 0)
	if atEnd {
		SendMessage(hwnd, WM_VSCROLL, SB_BOTTOM, 0)
	} else {
		now := int(SendMessage(hwnd, EM_GETFIRSTVISIBLELINE, 0, 0))
		SendMessage(hwnd, EM_LINESCROLL, 0, uintptr(first-now))
	}
	Invalidate(hwnd)
}
