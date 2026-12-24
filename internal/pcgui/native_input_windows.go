package pcgui

import (
	"strings"

	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
	"github.com/phsc84/tidysafe/internal/wire"
)

// Keys, focus and the mouse wheel in the window (§18.4).

// focused is the control with the focus, or the one that gets it back when the window is active again.
func (n *native) focused() win32.HWND {
	if n.away {
		return n.kept
	}
	return win32.Focus()
}

// setFocus never takes the focus from another program.
func (n *native) setFocus(h win32.HWND) {
	if n.away {
		n.kept = h
		return
	}
	win32.SetFocus(h)
}

// focusPage puts the focus where the page wants it, else on the window, so that its keys work.
func (n *native) focusPage() {
	if h := n.bodyB.focus[n.cur.page.Focus]; h != 0 && win32.IsEnabled(h) {
		n.setFocus(h)
		return
	}
	if !win32.IsMinimized(n.w.hwnd) {
		n.setFocus(n.w.hwnd)
	}
}

func (n *native) preview(m *win32.Msg) bool {
	if win32.TopWindow(m.Hwnd) != n.w.hwnd {
		return false
	}
	switch m.Message {
	case win32.WM_KEYDOWN, win32.WM_SYSKEYDOWN:
		return n.key(m)
	case win32.WM_CHAR:
		if m.WParam == '/' && !n.typing() {
			n.find()
			return true
		}
	case win32.WM_XBUTTONUP:
		if win32.HiWord(m.WParam) == win32.XBUTTON1 {
			n.s.goBack()
			return true
		}
	case win32.WM_MOUSEWHEEL:
		return n.wheel(m)
	case win32.WM_LBUTTONUP:
		if o := n.overlay; o != nil && o.all != nil && m.Hwnd == o.ctl {
			n.w.post(func() {
				if n.overlay == o {
					o.pick()
				}
			})
		}
	case win32.WM_LBUTTONDOWN, win32.WM_RBUTTONDOWN, win32.WM_NCLBUTTONDOWN:
		if n.overlay != nil && !n.overlay.has(m.Hwnd) {
			n.closeOverlay()
		}
	}
	return false
}

// typing: the focus is in a text field.
func (n *native) typing() bool {
	c := win32.Class(win32.Focus())
	return strings.EqualFold(c, "Edit") && win32.Style(win32.Focus())&win32.ES_READONLY == 0 || strings.HasPrefix(strings.ToUpper(c), "RICHEDIT")
}

func (n *native) find() {
	if n.bodyB == nil {
		return
	}
	h := n.bodyB.focus["q"]
	if h == 0 && n.cur.nav == view.NavOf(wire.PageTechnical) {
		h = n.bodyB.focus["file"]
	}
	if h != 0 {
		win32.SetFocus(h)
		win32.SetSelection(h, 0, -1)
	}
}

func (n *native) key(m *win32.Msg) bool {
	ctrl, shift, k := win32.KeyDown(win32.VK_CONTROL), win32.KeyDown(win32.VK_SHIFT), m.WParam
	switch {
	case n.overlay != nil && n.overlay.key(m):
	case m.Message == win32.WM_SYSKEYDOWN:
		return !ctrl && n.altKey(k)
	case k == win32.VK_F5:
		n.s.act(view.Act{Name: view.ActReload})
		if n.pics != nil {
			n.retryPics()
		}
	case ctrl && n.ctrlKey(k):
	case k == win32.VK_ESCAPE:
		// Esc never leaves a page; the dialog manager must not see it.
	default:
		return n.controlKey(k, ctrl, shift)
	}
	return true
}

// altKey handles the keys with Alt: the pages of the navigation, and back.
func (n *native) altKey(k uintptr) bool {
	switch {
	case k >= '1' && k < '1'+uintptr(len(view.Nav)):
		n.s.goTo(wire.Target{Page: view.Nav[k-'1'].Page})
	case k == win32.VK_LEFT:
		n.s.goBack()
	default:
		return false
	}
	return true
}

// ctrlKey handles the keys with Ctrl: zoom, search, the previous and next document, the main button.
func (n *native) ctrlKey(k uintptr) bool {
	if n.zoom(k) {
		return true
	}
	switch k {
	case 'F':
		n.find()
	case win32.VK_PRIOR, win32.VK_NEXT:
		w := n.cur.page.Walk
		if w == nil {
			return false
		}
		to := w.Next
		if k == win32.VK_PRIOR {
			to = w.Prev
		}
		if to != nil && n.cur.online {
			n.s.goTo(*to)
		}
	case win32.VK_RETURN:
		n.primary()
	default:
		return false
	}
	return true
}

// controlKey handles the keys whose meaning depends on the control with the focus.
func (n *native) controlKey(k uintptr, ctrl, shift bool) bool {
	h := win32.Focus()
	g, f := n.gridOf(h), n.fieldOf(h)
	switch {
	case k == win32.VK_DOWN && f != nil && f.v.Kind == view.Suggest:
		n.allSuggestions(f)
	case ctrl:
		return false
	case k == win32.VK_RETURN && !shift && g != nil:
		g.open(win32.ListSelected(h))
	case k == win32.VK_RETURN && !shift && f != nil:
		f.changed(true)
	case (k == win32.VK_PRIOR || k == win32.VK_NEXT) && g == nil && f == nil && win32.Style(h)&win32.WS_VSCROLL == 0:
		page := win32.ClientRect(n.body.HWND()).Height() * 9 / 10
		if k == win32.VK_PRIOR {
			page = -page
		}
		n.body.ScrollTo(n.body.ScrollOffset() + page)
	default:
		return false
	}
	return true
}

// zoom changes the size of the page images.
func (n *native) zoom(key uintptr) bool {
	if n.bodyB == nil || n.bodyB.pages == nil {
		return false
	}
	switch key {
	case win32.VK_OEM_PLUS, win32.VK_ADD:
		n.bodyB.pages.Zoom(1)
	case win32.VK_OEM_MINUS, win32.VK_SUBTRACT:
		n.bodyB.pages.Zoom(-1)
	case '0', win32.VK_NUMPAD0:
		n.bodyB.pages.Zoom(0)
	default:
		return false
	}
	return true
}

func (n *native) gridOf(h win32.HWND) *grid {
	if n.bodyB == nil {
		return nil
	}
	return n.bodyB.grids[h]
}

func (n *native) fieldOf(h win32.HWND) *input {
	if n.bodyB == nil {
		return nil
	}
	return n.bodyB.fields[h]
}

// primary is Ctrl+Enter: the page's main action, if the page has one for this key and it is enabled.
func (n *native) primary() {
	for _, b := range view.ButtonsOf(n.cur.page.Blocks) {
		if b.ID == n.cur.page.CtrlEnter && n.cur.page.CtrlEnter != "" && !b.Disabled && n.cur.online {
			n.s.act(b.Act)
			return
		}
	}
}

// wheel scrolls the page, except over something that scrolls itself.
func (n *native) wheel(m *win32.Msg) bool {
	if n.overlay != nil {
		return !n.overlay.has(m.Hwnd)
	}
	if b := n.bodyB; b != nil && b.pages != nil && m.Hwnd == b.pages.HWND() && win32.KeyDown(win32.VK_CONTROL) {
		return false
	}
	if win32.Style(m.Hwnd)&win32.WS_VSCROLL != 0 && (n.fieldOf(m.Hwnd) == nil || n.s.open) {
		return false
	}
	win32.SendMessage(n.body.HWND(), win32.WM_MOUSEWHEEL, m.WParam, m.LParam)
	return true
}

// watchFocus scrolls the control that got the focus into view and closes a list whose field was left.
func (n *native) watchFocus() {
	if n.ended {
		return
	}
	h := win32.Focus()
	if h == n.lastFocus {
		return
	}
	n.lastFocus = h
	if n.overlay != nil && h != 0 && !n.overlay.has(h) {
		n.closeOverlay()
	}
	if n.bodyB != nil && n.bodyB.keys[h] != "" && win32.KeyDown(win32.VK_TAB) {
		n.bringIntoView(h)
	}
}

func (n *native) bringIntoView(h win32.HWND) {
	r, v := win32.WindowRect(h), win32.WindowRect(n.body.HWND())
	gap := n.w.theme.Scale.Px(cellGap)
	switch {
	case r.Top-gap < v.Top:
		n.body.ScrollTo(n.body.ScrollOffset() + r.Top - gap - v.Top)
	case r.Bottom+gap > v.Bottom:
		n.body.ScrollTo(n.body.ScrollOffset() + min(r.Bottom+gap-v.Bottom, r.Top-gap-v.Top))
	}
}

// --- the window itself ---

// showFirst puts the window where it was, if that place is still on a screen.
func (n *native) showFirst() {
	cmd := int32(win32.SW_SHOWNORMAL)
	if p := n.place; p != nil && p.Width >= 200 && p.Height >= 150 && p.Width < 20000 && p.Height < 20000 {
		r := win32.Rect{Left: int32(p.X), Top: int32(p.Y), Right: int32(p.X + p.Width), Bottom: int32(p.Y + p.Height)}
		if _, _, ok := win32.MonitorOf(win32.Rect{Left: r.Left + 40, Top: r.Top + 5, Right: r.Right - 40, Bottom: r.Top + 30}); ok {
			win32.SetWindowPos(n.w.hwnd, r)
			if p.Maximized {
				cmd = win32.SW_SHOWMAXIMIZED
			}
		}
	}
	win32.ShowWindow(n.w.hwnd, cmd)
	win32.SetForeground(n.w.hwnd)
	win32.SetTimer(n.w.hwnd, refreshTimer, refreshEvery)
	n.focusPage()
}
