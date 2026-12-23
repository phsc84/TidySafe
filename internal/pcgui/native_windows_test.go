package pcgui

import (
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/guitest"
	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
	"github.com/phsc84/tidysafe/internal/wire"
)

func newTestNative(t *testing.T) (*native, *fakeMac, *fakeApp) {
	t.Helper()
	guitest.Thread(t)
	if err := initThread(); err != nil {
		t.Fatal(err)
	}
	m, a := newFakeMac(), newFakeApp()
	n, err := newNative(testOptions(m, a))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.s.close(); n.w.destroy() })
	n.s.start()
	n.renderNow()
	win32.ShowWindow(n.w.hwnd, win32.SW_SHOWNOACTIVATE)
	return n, m, a
}

func (n *native) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline, late := time.Now().Add(10*time.Second), false
	win32.SetTimer(n.w.hwnd, 99, 20)
	defer win32.KillTimer(n.w.hwnd, 99)
	if err := loop(n.preview, func() bool {
		n.watchFocus()
		late = time.Now().After(deadline)
		return late || ok()
	}); err != nil {
		t.Fatal(err)
	}
	if late {
		t.Fatal("not reached: " + what)
	}
}

// shown waits until the page is loaded and drawn.
func (n *native) shown(t *testing.T) {
	t.Helper()
	n.until(t, "the page", func() bool { return n.s.page.loaded() && !n.dirty && n.cur.key == keyOf(n.s.at) && n.cur.middle == "" })
}

// checkLayout: no control outside its parent, none on top of another, no text cut off without a tip,
// a name for every control that can have the focus.
func checkLayout(t *testing.T, n *native, where string) {
	t.Helper()
	var walk func(h win32.HWND)
	walk = func(h win32.HWND) {
		parent := win32.WindowRect(h)
		var rects []win32.Rect
		var texts []string
		for _, c := range win32.ChildWindows(h) {
			class := win32.Class(c)
			if !win32.IsWindowVisible(c) || class == "SysHeader32" || class == "Edit" && win32.Class(h) != "TidySafePanel" {
				continue
			}
			r, label := win32.WindowRect(c), class+" "+win32.Text(c)
			if r.Width() <= 0 && win32.Text(c) != "" || r.Left < parent.Left || r.Right > parent.Right {
				t.Errorf("%s: %q at %v is outside of %v", where, label, r, parent)
			}
			if h != n.body.HWND() && (r.Top < parent.Top || r.Bottom > parent.Bottom) {
				t.Errorf("%s: %q at %v is higher than its card %v", where, label, r, parent)
			}
			for i, o := range rects {
				if r.Left < o.Right && o.Left < r.Right && r.Top < o.Bottom && o.Top < r.Bottom {
					t.Errorf("%s: %q covers %q", where, label, texts[i])
				}
			}
			if r.Width() > 0 && r.Height() > 0 {
				rects, texts = append(rects, r), append(texts, label)
			}
			if class != "SysListView32" && class != "ComboBox" {
				walk(c)
			}
		}
	}
	if !win32.IsWindowVisible(n.w.hwnd) {
		t.Fatal("nothing to check: the window is not shown")
	}
	walk(n.w.hwnd)
}

func TestWindowPages(t *testing.T) {
	n, _, _ := newTestNative(t)
	n.shown(t)
	for _, target := range []wire.Target{{Page: wire.PageDashboard}, {Page: wire.PageDocuments}} {
		n.s.goTo(target)
		n.shown(t)
		if title := win32.Text(n.w.hwnd); !strings.HasSuffix(title, " – TidySafe") || strings.HasPrefix(title, " ") {
			t.Errorf("title %q", title)
		}
		for _, dpi := range []widget.Scale{96, 144, 192} {
			n.w.setScale(dpi)
			for _, size := range [][2]int32{{1000, 900}, {820, 600}} {
				r := win32.WindowRectForClient(win32.Rect{Right: dpi.Px(size[0]), Bottom: dpi.Px(size[1])}, frameStyle, frameEx, uint32(dpi))
				win32.SetWindowPos(n.w.hwnd, win32.Rect{Right: r.Width(), Bottom: r.Height()})
				n.layout()
				where := strings.Join([]string{target.Page, map[widget.Scale]string{96: "100", 144: "150", 192: "200"}[dpi], map[int32]string{1000: "large", 820: "small"}[size[0]]}, "-")
				checkLayout(t, n, where)
				guitest.Shot(t, n.w.hwnd, where)
			}
		}
		n.w.setScale(96)
	}
}

// Changing pages gives back every window, font and brush.
func TestWindowHandles(t *testing.T) {
	n, _, _ := newTestNative(t)
	n.shown(t)
	turn := func(k int) {
		for range k {
			for _, p := range []string{wire.PageDocuments, wire.PageDashboard} {
				n.s.goTo(wire.Target{Page: p})
				n.shown(t)
			}
		}
	}
	turn(3)
	gdi, user := win32.GuiResources()
	turn(25)
	if g, u := win32.GuiResources(); g > gdi+5 || u > user+5 {
		t.Errorf("after 50 page changes: GDI %d → %d, USER %d → %d", gdi, g, user, u)
	}
}

func press(h win32.HWND, vk uintptr) {
	win32.PostMessage(h, win32.WM_KEYDOWN, vk, 0) //nolint:errcheck // a test
}

// What is typed, the caret and the focus stay while the page changes below them.
func TestWindowTyping(t *testing.T) {
	n, m, _ := newTestNative(t)
	n.s.goTo(wire.Target{Page: wire.PageDocuments})
	n.shown(t)
	q := n.bodyB.focus["q"]
	win32.SetFocus(q)
	win32.SetText(q, "musterwerk")
	win32.SetSelection(q, 3, 5)
	calls := len(m.called())
	n.until(t, "the filter", func() bool { return len(m.called()) > calls && !n.dirty })
	n.shown(t)
	// Clear has appeared, so the page was built anew.
	q = n.bodyB.focus["q"]
	if from, to := win32.Selection(q); n.focused() != q || win32.Text(q) != "musterwerk" || from != 3 || to != 5 {
		t.Errorf("%q, caret %d–%d, focus kept: %t", win32.Text(q), from, to, n.focused() == q)
	}
	if n.bodyB.focus["clear"] == 0 {
		t.Error("no Clear")
	}
	press(q, win32.VK_F5)
	n.until(t, "F5", func() bool { return len(m.called()) > calls+1 })
}

// Another program is used meanwhile: the control gets the focus back, also when the page was built anew.
func TestWindowAway(t *testing.T) {
	n, _, _ := newTestNative(t)
	n.s.goTo(wire.Target{Page: wire.PageDocuments})
	n.shown(t)
	n.away = false
	n.setFocus(n.bodyB.focus["q"])
	win32.SendMessage(n.w.hwnd, win32.WM_ACTIVATE, 0, 0)
	n.kept = n.bodyB.focus["q"] // whatever else happens on this screen
	old := n.kept
	n.bodySig = ""
	n.renderNow()
	if n.kept == old || n.kept != n.bodyB.focus["q"] {
		t.Fatal("the field is not kept")
	}
	win32.SendMessage(n.w.hwnd, win32.WM_ACTIVATE, 1, 0)
	if n.away || n.focused() != n.bodyB.focus["q"] {
		t.Error("the focus is not back")
	}
}

// Selecting a row enables its buttons; Enter opens it; the page keeps its place.
func TestWindowTable(t *testing.T) {
	n, _, a := newTestNative(t)
	n.shown(t)
	lv := n.bodyB.focus["new"]
	open := n.bodyB.focus["new_open"]
	if win32.IsEnabled(open) {
		t.Error("Open without a row")
	}
	win32.SetFocus(lv)
	win32.ListSelect(lv, 1)
	n.until(t, "the buttons", func() bool { return win32.IsEnabled(open) })
	n.bodyB.grids[lv].saveWidths()
	if len(a.columns["new"]) != 6 {
		t.Errorf("%v", a.columns)
	}
	w := n.bodyB.focus["waiting"]
	win32.ListSetChecked(w, 0, true)
	n.until(t, "Approve 1 selected", func() bool {
		return n.bodyB.focus["approve"] != 0 && win32.Text(n.bodyB.focus["approve"]) == "Approve 1 selected"
	})
	if !win32.ListChecked(n.bodyB.focus["waiting"], 0) {
		t.Error("the check is gone")
	}
	win32.ListSetChecked(n.bodyB.focus["waiting"], 1, true)
	n.until(t, "no check on an incomplete document", func() bool { return !win32.ListChecked(n.bodyB.focus["waiting"], 1) })
}

// Every control that Tab reaches says what it is.
func TestWindowTabStops(t *testing.T) {
	n, _, _ := newTestNative(t)
	n.shown(t)
	for _, p := range []string{wire.PageDashboard, wire.PageDocuments} {
		n.s.goTo(wire.Target{Page: p})
		n.shown(t)
		stops := guitest.TabStops(n.w.hwnd)
		if len(stops) < 5 {
			t.Errorf("%s: %d tab stops", p, len(stops))
		}
		last := win32.Rect{}
		for _, h := range stops {
			r := win32.WindowRect(h)
			if win32.Parent(h) == n.body.HWND() && r.Bottom <= last.Top {
				t.Errorf("%s: %q comes after something below it", p, win32.Text(h))
			}
			if win32.Parent(h) == n.body.HWND() {
				last = r
			}
			if win32.Class(h) == "Button" && win32.Text(h) == "" {
				t.Errorf("%s: a button without a text", p)
			}
		}
	}
}

func TestWindowPlace(t *testing.T) {
	n, _, a := newTestNative(t)
	n.shown(t)
	win32.SetWindowPos(n.w.hwnd, win32.Rect{Left: 30, Top: 40, Right: 1030, Bottom: 740})
	n.savePlace()
	if p := a.place; p == nil || p.Width != 1000 || p.Height != 700 || p.Maximized {
		t.Fatalf("%+v", p)
	}
	n.place = &pcapp.WindowPlace{X: 90000, Y: 90000, Width: 900, Height: 700}
	n.showFirst()
	if r := win32.WindowRect(n.w.hwnd); r.Left > 80000 {
		t.Errorf("on no screen: %+v", r)
	}
}
