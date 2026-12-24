package pcgui

import (
	"testing"

	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
)

// resize gives the window a client area of width×height DIPs at scale s, whatever the scale of the
// monitor is. The least size follows the monitor, so it is switched off: a window that is larger than
// asked for would hide what does not fit.
func resize(t *testing.T, w *window, s widget.Scale, width, height int32) {
	t.Helper()
	w.minW, w.minH = 0, 0
	r := win32.WindowRectForClient(win32.Rect{Right: s.Px(width), Bottom: s.Px(height)}, frameStyle, frameEx, win32.DpiForWindow(w.hwnd))
	win32.SetWindowPos(w.hwnd, win32.Rect{Right: r.Width(), Bottom: r.Height()})
	// A small screen may make it smaller.
	if c := win32.ClientRect(w.hwnd); c.Right > s.Px(width) || c.Bottom > s.Px(height) {
		t.Errorf("the window has %d×%d px instead of %d×%d", c.Right, c.Bottom, s.Px(width), s.Px(height))
	}
}
