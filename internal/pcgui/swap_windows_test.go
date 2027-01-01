package pcgui

import (
	"slices"
	"testing"

	"github.com/phsc84/safekit/guitest"
	"github.com/phsc84/safekit/win32"
	"github.com/phsc84/tidysafe/internal/wire"
)

// A page that is made anew is painted behind a picture of the old one, which was seen as flicker on every
// click before (C238): nothing on the page is painted while the cover is not there, it is gone afterwards,
// and the window then shows what a new painting shows.
func TestWindowSwapsThePageAtOnce(t *testing.T) {
	n, _, _ := newTestNative(t)
	painted, open := 0, 0
	for _, p := range []win32.HWND{n.head.HWND(), n.bar.HWND(), n.body.HWND()} {
		win32.Subclass(p, func(_ win32.HWND, msg uint32, _, _ uintptr, def func() uintptr) uintptr {
			if n.rendering && (msg == win32.WM_PAINT || msg == win32.WM_CTLCOLORSTATIC) { // itself, or a text on it
				if painted++; n.cover == nil {
					open++
				}
			}
			return def()
		})
	}
	for name, to := range map[string]wire.Target{"settings": {Page: wire.PageSettings}, "waiting": waitingAt("rv-000003"),
		"log": {Page: wire.PageLog}, "dashboard": {Page: wire.PageDashboard}, "rules": {Page: wire.PageRules}} {
		n.s.goTo(to)
		n.shown(t)
		win32.UpdateAll(n.w.hwnd)
		before, _ := guitest.Screen(n.w.hwnd)
		painted, open = 0, 0
		n.bodySig, n.headSig = "", "" // as if a click had changed what is on the page
		n.renderNow()
		if painted == 0 || open > 0 {
			t.Errorf("%s: painted %d times, %d of them in front of the user", name, painted, open)
		}
		if n.cover != nil || n.rendering {
			t.Errorf("%s: the cover is still there", name)
		}
		after, _ := guitest.Screen(n.w.hwnd)
		win32.RedrawAll(n.w.hwnd)
		if fresh, _ := guitest.Screen(n.w.hwnd); !slices.Equal(after, fresh) {
			t.Errorf("%s: the window differs from a new painting", name)
		}
		if !slices.Equal(before, after) {
			t.Errorf("%s: the same page looks different", name)
		}
	}
}

// The cover is right in front of its window, where it takes no clicks and no focus, and goes with lift. A window
// nobody can see gets none.
func TestCover(t *testing.T) {
	n, _, _ := newTestNative(t)
	n.shown(t)
	focus := win32.Focus()
	c := newCover(n.w.hwnd)
	if c == nil {
		t.Fatal("no cover")
	}
	client := win32.ClientRect(n.w.hwnd)
	at := win32.ClientToScreen(n.w.hwnd, win32.Point{})
	if want := (win32.Rect{Left: at.X, Top: at.Y, Right: at.X + client.Right, Bottom: at.Y + client.Bottom}); win32.WindowRect(c.hwnd) != want {
		t.Errorf("the cover is at %v, the page at %v", win32.WindowRect(c.hwnd), want)
	}
	const next = 2
	below := c.hwnd
	for range 5 { // windows that Windows itself puts between, such as one for the input method
		h, _, _ := procGetWindow.Call(uintptr(below), next)
		if below = win32.HWND(h); below == n.w.hwnd || win32.IsWindowVisible(below) {
			break
		}
	}
	if below != n.w.hwnd {
		t.Errorf("behind the cover is %q", win32.Text(below))
	}
	if win32.Focus() != focus {
		t.Error("the cover took the focus")
	}
	c.lift()
	if win32.IsWindow(c.hwnd) {
		t.Error("the cover stays")
	}
	win32.ShowWindow(n.w.hwnd, 0)
	if c := newCover(n.w.hwnd); c != nil {
		c.lift()
		t.Error("a cover for a hidden window")
	}
	(*cover)(nil).lift()
}
