//go:build windows

package win32

//lint:file-ignore ST1003 names follow the Windows SDK headers, so they match the Win32 documentation

import (
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// What the pages of the interface window need besides the controls taken over from RestoreSafe:
// fields with cue texts, the calendar, sortable headers, the place of a window and its keys.
const (
	EM_SETCUEBANNER = 0x1501
	EM_GETSEL       = 0x00B0
	EN_SETFOCUS     = 0x0100
	EN_KILLFOCUS    = 0x0200
	CBN_DROPDOWN    = 7
	CBN_CLOSEUP     = 8
	CB_GETDROPPED   = 0x0157

	WM_CHAR           = 0x0102
	WM_SYSKEYDOWN     = 0x0104
	WM_ACTIVATE       = 0x0006
	WM_MOVE           = 0x0003
	WM_XBUTTONUP      = 0x020C
	WM_RBUTTONDOWN    = 0x0204
	WM_MBUTTONDOWN    = 0x0207
	WM_NCLBUTTONDOWN  = 0x00A1
	WM_ENTERSIZEMOVE  = 0x0231
	WM_EXITSIZEMOVE   = 0x0232
	WM_CTLCOLOREDIT   = 0x0133
	WM_CTLCOLORLIST   = 0x0134
	WM_LBUTTONDBLCLK  = 0x0203
	WM_HSCROLL        = 0x0114
	WM_COPY           = 0x0301
	WM_CHANGEUISTATE  = 0x0127
	XBUTTON1          = 1
	VK_ESCAPE         = 0x1B
	VK_CONTROL        = 0x11
	VK_SHIFT          = 0x10
	VK_MENU           = 0x12
	VK_F5             = 0x74
	VK_OEM_PLUS       = 0xBB
	VK_OEM_MINUS      = 0xBD
	VK_ADD            = 0x6B
	VK_SUBTRACT       = 0x6D
	VK_NUMPAD0        = 0x60
	SW_SHOWMAXIMIZED  = 3
	SW_RESTORE        = 9
	SW_SHOWNOACTIVATE = 4
	WS_EX_TOOLWINDOW  = 0x00000080
	WS_EX_NOACTIVATE  = 0x08000000

	LVN_COLUMNCLICK  = lvnFirst - 8
	LVM_GETTOPINDEX  = lvmFirst + 39
	LVM_GETCOUNTPAGE = lvmFirst + 40

	hdnFirst               = ^uint32(300 - 1) // -300
	HDN_DIVIDERDBLCLICK    = hdnFirst - 25
	HDN_BEGINTRACK         = hdnFirst - 26
	HDN_ENDTRACK           = hdnFirst - 27
	HDN_ITEMSTATEICONCLICK = hdnFirst - 16
	hdsCheckBoxes          = 0x0400
	hdfCheckBox            = 0x0040
	hdfChecked             = 0x0080
	hdmSetItemW            = hdmFirst + 12

	iccDateClasses = 0x100
	monthCalClass  = "SysMonthCal32"
	mcmGetCurSel   = 0x1001
	mcmSetCurSel   = 0x1002
	mcmGetMinRect  = 0x1009
	mcnSelect      = ^uint32(746 - 1) // MCN_SELECT
)

var (
	procGetWindowPlacement = user32.NewProc("GetWindowPlacement")
	procMonitorFromRect    = user32.NewProc("MonitorFromRect")
	procIsIconic           = user32.NewProc("IsIconic")
)

// SetCue shows text in an empty edit field.
func SetCue(edit HWND, text string) {
	SendMessage(edit, EM_SETCUEBANNER, 1, uintptr(unsafe.Pointer(UTF16(text))))
}

// Selection returns the selected range of an edit field.
func Selection(edit HWND) (from, to int) {
	r := SendMessage(edit, EM_GETSEL, 0, 0)
	return int(LoWord(r)), int(HiWord(r))
}

// SetSelection selects a range of an edit field.
func SetSelection(edit HWND, from, to int) {
	SendMessage(edit, EM_SETSEL, uintptr(from), uintptr(to))
}

// windowPlacement is WINDOWPLACEMENT.
type windowPlacement struct {
	Length   uint32
	Flags    uint32
	ShowCmd  uint32
	MinPos   Point
	MaxPos   Point
	Normal   Rect
	DeviceRc Rect
}

// NormalPlace returns the place of a window when it is neither minimized nor maximized, and whether
// it is maximized.
func NormalPlace(hwnd HWND) (r Rect, maximized bool) {
	var wp windowPlacement
	wp.Length = 44 // without rcDevice
	procGetWindowPlacement.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&wp)))
	return wp.Normal, wp.ShowCmd == SW_SHOWMAXIMIZED
}

// IsMinimized reports whether the window is minimized.
func IsMinimized(hwnd HWND) bool {
	r, _, _ := procIsIconic.Call(uintptr(hwnd))
	return r != 0
}

// MonitorOf returns the work area and the scale of the screen r is on; ok is false if it is on none.
func MonitorOf(r Rect) (work Rect, dpi uint32, ok bool) {
	mon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), 0) // MONITOR_DEFAULTTONULL
	if mon == 0 {
		return Rect{}, 0, false
	}
	info := MonitorInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&info)))
	var x, y uint32
	if r, _, _ := procGetDpiForMonitor.Call(mon, MDT_EFFECTIVE_DPI, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); r != 0 || y == 0 {
		y = 96
	}
	return info.Work, y, true
}

// HeaderChecks gives the header h a check box in its first column.
func HeaderChecks(h HWND) { SetStyle(h, Style(h)|hdsCheckBoxes) }

// HeaderSetCheck shows (or hides) the check box of column 0 of header h.
func HeaderSetCheck(h HWND, shown, checked bool) {
	it := hdItem{Mask: hdiFormat}
	SendMessage(h, hdmGetItemW, 0, uintptr(unsafe.Pointer(&it)))
	it.Fmt &^= hdfCheckBox | hdfChecked
	if shown {
		it.Fmt |= hdfCheckBox
	}
	if checked {
		it.Fmt |= hdfChecked
	}
	SendMessage(h, hdmSetItemW, 0, uintptr(unsafe.Pointer(&it)))
	Invalidate(h)
}

// HeaderCheck returns the state of that check box.
func HeaderCheck(h HWND, i int) (shown, checked bool) {
	it := hdItem{Mask: hdiFormat}
	SendMessage(h, hdmGetItemW, uintptr(i), uintptr(unsafe.Pointer(&it)))
	return it.Fmt&hdfCheckBox != 0, it.Fmt&hdfChecked != 0
}

// HeaderSetText changes the title of column i.
func HeaderSetText(h HWND, i int, title string) {
	it := hdItem{Mask: hdiText, Text: UTF16(title)}
	SendMessage(h, hdmSetItemW, uintptr(i), uintptr(unsafe.Pointer(&it)))
	Invalidate(h)
}

// ListTop returns the first visible row and how many fit.
func ListTop(lv HWND) (first, page int) {
	return int(SendMessage(lv, LVM_GETTOPINDEX, 0, 0)), int(SendMessage(lv, LVM_GETCOUNTPAGE, 0, 0))
}

// ListShow scrolls row i into view.
func ListShow(lv HWND, i int) { SendMessage(lv, LVM_ENSUREVISIBLE, uintptr(i), 0) }

// systemTime is SYSTEMTIME.
type systemTime struct{ Year, Month, DayOfWeek, Day, Hour, Minute, Second, Milli uint16 }

// NewCalendar creates a month calendar on parent that shows day; an unreadable day shows today.
func NewCalendar(parent HWND, day string, font windows.Handle) (HWND, Rect, error) {
	icc := initCommonControlsEx{ICC: iccDateClasses}
	icc.Size = uint32(unsafe.Sizeof(icc))
	procInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icc)))
	h, err := CreateWindow(0, monthCalClass, "", WS_CHILD|WS_VISIBLE|WS_TABSTOP, 0, 0, 0, 0, parent, 0)
	if err != nil {
		return 0, Rect{}, err
	}
	SetFont(h, font)
	if t, err := time.Parse(time.DateOnly, day); err == nil {
		st := systemTime{Year: uint16(t.Year()), Month: uint16(t.Month()), Day: uint16(t.Day())}
		SendMessage(h, mcmSetCurSel, 0, uintptr(unsafe.Pointer(&st)))
	}
	var r Rect
	SendMessage(h, mcmGetMinRect, 0, uintptr(unsafe.Pointer(&r)))
	return h, r, nil
}

// CalendarDay returns the selected day as YYYY-MM-DD.
func CalendarDay(cal HWND) string {
	var st systemTime
	SendMessage(cal, mcmGetCurSel, 0, uintptr(unsafe.Pointer(&st)))
	return fmt.Sprintf("%04d-%02d-%02d", st.Year, st.Month, st.Day)
}

// CalendarChosen reports whether hdr says that the user has chosen a day.
func CalendarChosen(hdr *NMHdr) bool { return hdr.Code == mcnSelect }

// SetAccessibleDescription gives a control the text screen readers read after its name, e.g. what is
// wrong with a field.
func SetAccessibleDescription(hwnd HWND, text string) {
	setAccessible(hwnd, propidAccDescription, text)
}

var propidAccDescription = windows.GUID{Data1: 0x4D48DFE4, Data2: 0xBD3F, Data3: 0x491F, Data4: [8]byte{0xA6, 0x48, 0x49, 0x2D, 0x6F, 0x20, 0xC5, 0x88}}

// HideTooltip hides the tip that is shown.
func HideTooltip(tip HWND) { SendMessage(tip, 0x041C, 0, 0) } // TTM_POP

// LVN_HOTTRACK tells over which cell the mouse is.
const LVN_HOTTRACK = lvnFirst - 21

// ListHideCheck removes the check box of row i.
func ListHideCheck(lv HWND, i int) {
	it := lvItem{StateMask: LVIS_STATEIMAGEMASK}
	SendMessage(lv, LVM_SETITEMSTATE, uintptr(i), uintptr(unsafe.Pointer(&it)))
}

// ListCell returns the row and column at pt in client coordinates, -1 for none.
func ListCell(lv HWND, pt Point) (row, col int) {
	ht := lvHitTestInfo{Pt: pt}
	if int32(SendMessage(lv, LVM_SUBITEMHITTEST, 0, uintptr(unsafe.Pointer(&ht)))) < 0 {
		return -1, -1
	}
	return int(ht.Item), int(ht.SubItem)
}

// BS_MULTILINE lets the text of a button or check box wrap.
const BS_MULTILINE = 0x2000

// WS_CLIPSIBLINGS keeps a window from drawing over the ones in front of it.
const WS_CLIPSIBLINGS = 0x04000000

// BringToTop puts a child window in front of its siblings.
func BringToTop(hwnd HWND) {
	const noSize, noMove = 1, 2
	procSetWindowPos.Call(uintptr(hwnd), 0, 0, 0, 0, 0, noSize|noMove|SWP_NOACTIVATE)
}

// GuiResources returns the numbers of GDI and USER handles of this process, for tests.
func GuiResources() (gdi, user int) {
	p, _, _ := procGetCurrentProcess.Call()
	g, _, _ := procGetGuiResources.Call(p, 0)
	u, _, _ := procGetGuiResources.Call(p, 1)
	return int(g), int(u)
}

var (
	procGetCurrentProcess = kernel32.NewProc("GetCurrentProcess")
	procGetGuiResources   = user32.NewProc("GetGuiResources")
)

// EditLines returns how many lines the text of a multi-line edit field has at a width in pixels.
// Below the height of a line the field would not wrap its text anew.
func EditLines(edit HWND, width int32) int32 {
	const noMove, noZOrder, noRedraw, getLineCount = 0x2, 0x4, 0x8, 0x00BA
	if r := WindowRect(edit); r.Width() != width {
		procSetWindowPos.Call(uintptr(edit), 0, 0, 0, uintptr(width), uintptr(max(r.Height(), 100)), noMove|noZOrder|noRedraw|SWP_NOACTIVATE)
	}
	return int32(SendMessage(edit, getLineCount, 0, 0))
}
