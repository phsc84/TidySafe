//go:build windows

package win32

//lint:file-ignore ST1003 names follow the Windows SDK headers, so they match the Win32 documentation

import (
	"strings"
	"unsafe"
)

// The rich edit as a plain text editor: undo in several steps, no formatting when pasting.
const (
	ES_NOHIDESEL    = 0x0100
	ES_WANTRETURN   = 0x1000
	EN_SELCHANGE    = 0x0702
	VK_F3           = 0x72
	emSetReadOnly   = 0x00CF
	emSetEventMask  = 0x0445
	emSetCharFormat = 0x0444
	emSetTargetDev  = 0x0448
	emSetEditStyle  = 0x04CC
	enmSelChange    = 0x00080000
	cfmColor        = 0x40000000
	scfAll          = 4
	sesNoXLTSym     = 0x1000 // SES_NOXLTSYMBOLRANGE
)

// charFormat is CHARFORMATW.
type charFormat struct {
	Size      uint32
	Mask      uint32
	Effects   uint32
	Height    int32
	Offset    int32
	TextColor uint32
	CharSet   byte
	Pitch     byte
	Face      [32]uint16
	_         [2]byte
}

// InitTextEdit makes the new, empty rich edit hwnd a plain text field without line wrap for at most
// limit characters.
func InitTextEdit(hwnd HWND, limit int) {
	SendMessage(hwnd, EM_SETTEXTMODE, TM_PLAINTEXT, 0)
	SendMessage(hwnd, EM_EXLIMITTEXT, 0, uintptr(limit))
	SendMessage(hwnd, emSetTargetDev, 0, 1) // no wrap
	SendMessage(hwnd, emSetEditStyle, sesNoXLTSym, sesNoXLTSym)
	SendMessage(hwnd, emSetEventMask, 0, enmSelChange)
}

// SetTextEditColors sets the colors of all its text and of its background.
func SetTextEditColors(hwnd HWND, text, back uint32) {
	SendMessage(hwnd, EM_SETBKGNDCOLOR, 0, uintptr(back))
	cf := charFormat{Mask: cfmColor, TextColor: text}
	cf.Size = uint32(unsafe.Sizeof(cf))
	SendMessage(hwnd, emSetCharFormat, scfAll, uintptr(unsafe.Pointer(&cf)))
}

// SetTextEditText replaces the text (line ends \n) and forgets what can be undone.
func SetTextEditText(hwnd HWND, text string) {
	SetText(hwnd, strings.ReplaceAll(text, "\n", "\r\n"))
	SendMessage(hwnd, EM_EMPTYUNDOBUFFER, 0, 0)
}

// SetReadOnly makes an edit field read only or not.
func SetReadOnly(hwnd HWND, on bool) {
	v := uintptr(0)
	if on {
		v = 1
	}
	SendMessage(hwnd, emSetReadOnly, v, 0)
}

// TextRange returns the selection of a rich edit; each line end counts as one.
func TextRange(hwnd HWND) (from, to int) {
	var r charRange
	SendMessage(hwnd, EM_EXGETSEL, 0, uintptr(unsafe.Pointer(&r)))
	return int(r.Min), int(r.Max)
}

// SelectRange selects a range of a rich edit and scrolls to it.
func SelectRange(hwnd HWND, from, to int) {
	r := charRange{int32(from), int32(to)}
	SendMessage(hwnd, EM_EXSETSEL, 0, uintptr(unsafe.Pointer(&r)))
	SendMessage(hwnd, EM_SCROLLCARET, 0, 0)
}

// ReplaceSelection replaces the selection of an edit field, like typing: it can be undone.
func ReplaceSelection(hwnd HWND, text string) {
	SendMessage(hwnd, EM_REPLACESEL, 1, uintptr(unsafe.Pointer(UTF16(strings.ReplaceAll(text, "\n", "\r")))))
}

var procGetNextDlgTabItem = user32.NewProc("GetNextDlgTabItem")

// FocusNext moves the focus to the next (or previous) control of the window that Tab reaches.
func FocusNext(top HWND, back bool) {
	prev := uintptr(0)
	if back {
		prev = 1
	}
	if h, _, _ := procGetNextDlgTabItem.Call(uintptr(top), uintptr(Focus()), prev); h != 0 {
		SetFocus(HWND(h))
	}
}

// Checked reports whether a check box is ticked.
func Checked(hwnd HWND) bool { return SendMessage(hwnd, BM_GETCHECK, 0, 0) == 1 }
