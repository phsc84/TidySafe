package pcgui

import (
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/safekit/guitest"
	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"

	"golang.org/x/sys/windows"
)

var procRedrawWindow = windows.NewLazySystemDLL("user32.dll").NewProc("RedrawWindow")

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

// The page is laid out while it is hidden, which is faster (C239). What the user then sees, with the scroll bar of
// the page, is what a new painting shows: from a page that scrolls to one that does not, and back, at two sizes.
func TestWindowShowsWhatWasLaidOutHidden(t *testing.T) {
	n, _, _ := newTestNative(t)
	n.shown(t)
	redrawFrame := func() {
		const flags = 0x0001 | 0x0004 | 0x0080 | 0x0100 | 0x0400 // as win32.RedrawAll, with the frames
		procRedrawWindow.Call(uintptr(n.w.hwnd), 0, 0, flags)
	}
	scrolled, not := 0, 0
	for _, height := range []int32{600, 900} {
		resize(t, n.w, n.w.theme.Scale, 1000, height)
		n.layout()
		for _, to := range []wire.Target{{Page: wire.PageSettings}, {Page: wire.PageDashboard}, waitingAt("rv-000003"), {Page: view.PagePC}, {Page: wire.PageLog}, {Page: wire.PageSettings}} {
			n.s.goTo(to)
			n.shown(t)
			if !win32.IsWindowVisible(n.body.HWND()) {
				t.Fatalf("%v: the page stays hidden", to)
			}
			if n.scrolls {
				scrolled++
			} else {
				not++
			}
			win32.UpdateAll(n.w.hwnd)
			got, _ := guitest.Screen(n.w.hwnd)
			redrawFrame()
			if want, _ := guitest.Screen(n.w.hwnd); !slices.Equal(got, want) {
				t.Errorf("%v at height %d: the window differs from a new painting", to, height)
			}
		}
	}
	if scrolled == 0 || not == 0 {
		t.Errorf("%d pages scrolled, %d did not: the test needs both", scrolled, not)
	}
}

// The remembered number of lines is the one Windows gives, also after another text or scale.
func TestLineCounter(t *testing.T) {
	n, _, _ := newTestNative(t)
	h := n.body.Quote("One sentence that needs several lines in a narrow field.", widget.TextBody, n.w.theme.Palette.Text)
	lines := lineCounter(h, n.w.theme)
	check := func(when string) {
		t.Helper()
		for range 2 {
			for _, w := range []int32{60, 200, 1000} {
				if got, want := lines(w), win32.EditLines(h, w); got != want {
					t.Errorf("%s: %d lines at %d, want %d", when, got, w, want)
				}
			}
		}
	}
	check("at first")
	first := lines(200)
	win32.SetText(h, strings.Repeat("Another text, much longer than before. ", 5))
	check("with another text")
	if lines(200) <= first {
		t.Error("the longer text has no more lines")
	}
	n.w.setScale(n.w.theme.Scale * 2)
	check("at another scale")
}
