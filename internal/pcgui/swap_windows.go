package pcgui

import (
	"unsafe"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
	"golang.org/x/sys/windows"
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	procUpdateLayeredWindow = user32.NewProc("UpdateLayeredWindow")
	procGetWindow           = user32.NewProc("GetWindow")
	procSetWindowPos        = user32.NewProc("SetWindowPos")
	procGdiFlush            = windows.NewLazySystemDLL("gdi32.dll").NewProc("GdiFlush")
	procDwmFlush            = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmFlush")
)

// cover is a picture of a window in front of it. While a page is built anew, the user sees the old one on it;
// when it goes, the new one is complete (C238). Nothing is painted differently below it, so a page cannot look
// other than without it.
type cover struct{ hwnd, over win32.HWND }

// newCover covers the client area of hwnd, or returns nil: then the page changes in front of the user.
func newCover(hwnd win32.HWND) *cover {
	const layered, transparent = 0x00080000, 0x00000020
	r := win32.ClientRect(hwnd)
	if !win32.IsWindowVisible(hwnd) || r.Width() <= 0 || r.Height() <= 0 {
		return nil
	}
	h, err := win32.CreateWindow(layered|transparent|win32.WS_EX_TOOLWINDOW|win32.WS_EX_NOACTIVATE, "STATIC", "", win32.WS_POPUP, 0, 0, 0, 0, hwnd, 0)
	if err != nil {
		return nil
	}
	c := &cover{hwnd: h, over: hwnd}
	win32.UpdateAll(hwnd)
	if !c.picture(r) {
		win32.DestroyWindow(h)
		return nil
	}
	// Right in front of its window, not in front of another program's: behind what is there now.
	const previous, noSize, noMove, noActivate, show = 3, 0x01, 0x02, 0x10, 0x40
	front, _, _ := procGetWindow.Call(uintptr(hwnd), previous)
	procSetWindowPos.Call(uintptr(h), front, 0, 0, 0, 0, noSize|noMove|noActivate|show)
	onScreen()
	return c
}

// picture gives the cover its place and what the window shows now.
func (c *cover) picture(r win32.Rect) bool {
	from := win32.GetDC(c.over)
	defer win32.ReleaseDC(c.over, from)
	mem := win32.CreateCompatibleDC(from)
	defer win32.DeleteDC(mem)
	bmp := win32.CreateCompatibleBitmap(from, r.Width(), r.Height())
	defer win32.DeleteObject(bmp)
	old := win32.SelectObject(mem, bmp)
	defer win32.SelectObject(mem, old)
	win32.BitBlt(mem, 0, 0, r.Width(), r.Height(), from, 0, 0)
	// Windows rounds the corners of a window: there the cover is open, or it would square them.
	const colorKey, clear = 1, widget.Color(0x03FE01) // ULW_COLORKEY, and a color that no page has
	round := widget.Scale(win32.DpiForWindow(c.over)).Px(8)
	for _, x := range []int32{0, r.Width() - round} {
		widget.FillRect(mem, win32.Rect{Left: x, Top: r.Height() - round, Right: x + round, Bottom: r.Height()}, clear)
	}
	at, zero, size := win32.ClientToScreen(c.over, win32.Point{}), win32.Point{}, win32.Point{X: r.Width(), Y: r.Height()}
	ok, _, _ := procUpdateLayeredWindow.Call(uintptr(c.hwnd), 0, uintptr(unsafe.Pointer(&at)), uintptr(unsafe.Pointer(&size)),
		mem, uintptr(unsafe.Pointer(&zero)), uintptr(clear), 0, colorKey)
	return ok != 0
}

// lift paints what waits in the window and takes the cover away.
func (c *cover) lift() {
	if c == nil {
		return
	}
	win32.UpdateAll(c.over)
	onScreen()
	win32.DestroyWindow(c.hwnd)
}

// onScreen waits until everything painted so far is on the screen, at most for one picture of the monitor.
func onScreen() {
	procGdiFlush.Call()
	procDwmFlush.Call()
}
