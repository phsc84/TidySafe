package pcgui

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"

	"github.com/phsc84/safekit/guitest"
	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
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
	n.s.start(wire.Target{})
	n.renderNow()
	win32.ShowWindow(n.w.hwnd, win32.SW_SHOWNOACTIVATE)
	return n, m, a
}

func (n *native) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline, late := time.Now().Add(time.Minute), false // the race detector makes it many times slower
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
			if !win32.IsWindowVisible(c) || class == "SysHeader32" || class == "Edit" && win32.Class(h) != "SafekitPanel" {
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
			if style := win32.Style(c); class == "Edit" && style&win32.ES_MULTILINE != 0 && style&win32.WS_VSCROLL == 0 {
				_, line := n.w.theme.Fonts.Measure("Ag", widget.TextBody)
				if h := win32.EditLines(c, r.Width()) * line; h > r.Height()+1 || r.Height() > h+line*3/2 {
					t.Errorf("%s: %q is %d high and needs %d", where, label, r.Height(), h)
				}
			}
			if class == "Button" && win32.Style(c)&0xF == win32.BS_AUTOCHECKBOX {
				if h := n.w.theme.Fonts.MeasureWrapped(win32.Text(c), widget.TextBody, r.Width()-n.w.theme.Scale.Px(22)); h > r.Height() {
					t.Errorf("%s: %q is cut off", where, label)
				}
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

const (
	fileA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	fileE = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	fileT = "7777777777777777777777777777777777777777777777777777777777777777"
)

func waitingAt(id string) wire.Target { return wire.Target{Page: wire.PageWaiting, ID: id} }

func TestWindowPages(t *testing.T) {
	testPages(t, map[string]wire.Target{"dashboard": {Page: wire.PageDashboard}, "documents": {Page: wire.PageDocuments}, "bin": {Page: wire.PageBin}})
}

func TestWindowPagesWaiting(t *testing.T) {
	testPages(t, map[string]wire.Target{"waiting": waitingAt("rv-000001"), "waiting_payment": waitingAt("rv-000002"), "waiting_similar": waitingAt("rv-000006"),
		"waiting_no_date": waitingAt("rv-000003")})
}

func TestWindowPagesDocument(t *testing.T) {
	testPages(t, map[string]wire.Target{"waiting_unfiled": waitingAt("rv-000004"), "waiting_dry_run": waitingAt("rv-000005"),
		"document": {Page: wire.PageDocument, ID: fileA}, "document_confirm": {Page: wire.PageDocument, ID: fileE}, "document_trash": {Page: wire.PageDocument, ID: fileT}})
}

func TestWindowPagesRules(t *testing.T) {
	testPages(t, map[string]wire.Target{"rule_draft": {Page: view.PageNewRule, ID: "rv-000001"}, "rules": {Page: wire.PageRules}, "rule": {Page: wire.PageRule, ID: "r-0002"}})
}

func TestWindowPagesLog(t *testing.T) {
	testPages(t, map[string]wire.Target{"settings": {Page: wire.PageSettings}, "settings_pc": {Page: view.PagePC}, "log": {Page: wire.PageLog}, "technical": {Page: wire.PageTechnical}})
}

// testPages shows pages with the examples of the same name at every scale and two sizes.
func testPages(t *testing.T, pages map[string]wire.Target) {
	n, m, _ := newTestNative(t)
	n.shown(t)
	for name, target := range pages {
		if target.ID != "" {
			m.set(func() {
				for _, a := range []string{"/v1/waiting/" + target.ID, "/v1/waiting/" + target.ID + "/rule", "/v1/documents/" + target.ID, "/v1/rules/" + target.ID} {
					m.answer[a] = name
				}
				m.answer["/v1/waiting/"+target.ID+"/places"] = "places"
			})
		}
		n.s.goTo(target)
		n.shown(t)
		checkLayout(t, n, name+" as it opens")
		if n.bodyB.pages != nil {
			n.until(t, "the images", func() bool { return n.pics.Loaded() > 0 })
		}
		if name == "document" { // the technical log opened with an event
			n.s.act(view.Act{Name: view.ActFold, Arg: "log"})
			n.s.input("select:events", "102", false)
			n.shown(t)
		}
		if title := win32.Text(n.w.hwnd); !strings.HasSuffix(title, " – TidySafe") || strings.HasPrefix(title, " ") {
			t.Errorf("title %q", title)
		}
		for _, dpi := range []widget.Scale{96, 144, 192} {
			n.w.setScale(dpi)
			for _, size := range [][2]int32{{1000, 900}, {820, 600}} {
				resize(t, n.w, dpi, size[0], size[1])
				n.layout()
				where := strings.Join([]string{name, map[widget.Scale]string{96: "100", 144: "150", 192: "200"}[dpi], map[int32]string{1000: "large", 820: "small"}[size[0]]}, "-")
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

// The mode and the version at the bottom of the sidebar move with the window's height, also by less than
// their distance: nothing of their old places stays on the screen.
func TestSidebarLeavesNoTraces(t *testing.T) {
	n, _, _ := newTestNative(t)
	n.shown(t)
	settle := func() { // until the screen stays the same, which takes longer on a busy PC
		var last []byte
		for range 20 {
			end := time.Now().Add(100 * time.Millisecond)
			n.until(t, "a pause", func() bool { return time.Now().After(end) })
			now, _ := guitest.Screen(n.w.hwnd)
			if slices.Equal(now, last) {
				return
			}
			last = now
		}
	}
	s, h := n.w.theme.Scale, int32(700)
	for _, step := range []int32{0, 26, -26, 12, -12, 40, -40, 200, -200} {
		h += step
		win32.SetWindowPos(n.w.hwnd, win32.Rect{Left: 30, Top: 40, Right: 30 + s.Px(1000), Bottom: 40 + s.Px(h)})
		settle()
		got, width := guitest.Screen(n.w.hwnd)
		win32.RedrawAll(n.w.hwnd)
		want, _ := guitest.Screen(n.w.hwnd)
		win, side := win32.WindowRect(n.w.hwnd), win32.WindowRect(n.side.HWND())
		differ := 0
		for y := int(side.Top - win.Top); y < int(side.Bottom-win.Top); y++ {
			for i := (y*width + int(side.Left-win.Left)) * 4; i < (y*width+int(side.Right-win.Left))*4; i++ {
				if got[i] != want[i] {
					differ++
				}
			}
		}
		if differ > 0 {
			t.Errorf("height changed by %d: the sidebar differs from a new painting in %d bytes", step, differ)
		}
	}
}

func TestWindowPlace(t *testing.T) {
	n, _, a := newTestNative(t)
	n.shown(t)
	width, height := n.w.theme.Scale.Px(1000), n.w.theme.Scale.Px(700)
	win32.SetWindowPos(n.w.hwnd, win32.Rect{Left: 30, Top: 40, Right: 30 + width, Bottom: 40 + height})
	n.savePlace()
	if p := a.place; p == nil || p.Width != int(width) || p.Height != int(height) || p.Maximized {
		t.Fatalf("%+v", p)
	}
	n.place = &pcapp.WindowPlace{X: 90000, Y: 90000, Width: 900, Height: 700}
	n.showFirst()
	if r := win32.WindowRect(n.w.hwnd); r.Left > 80000 {
		t.Errorf("on no screen: %+v", r)
	}
}

// The list below a field filters while the user types; Down goes into it, Enter takes a line, Esc closes it.
func TestWindowSuggestions(t *testing.T) {
	n, m, _ := newTestNative(t)
	m.set(func() { m.answer["/v1/waiting/rv-000003"] = "waiting_no_date" })
	n.s.goTo(waitingAt("rv-000003"))
	n.shown(t)
	p := n.s.page.(*waitingPage)
	p.w.Senders, p.w.Known = []string{"Musterwerk", "Muster & Co"}, []string{"Anna", "Das Musterhaus", "Musterwerk"}
	n.renderNow()
	h := n.bodyB.focus["sender"]
	win32.SetFocus(h)
	win32.SetText(h, "muster")
	if n.overlay == nil || strings.Join(n.overlay.all, ",") != "Musterwerk,Muster & Co,Das Musterhaus" {
		t.Fatalf("%+v", n.overlay)
	}
	guitest.Shot(t, n.w.hwnd, "suggestions")
	n.overlay.key(&win32.Msg{WParam: win32.VK_DOWN})
	win32.SendMessage(n.overlay.ctl, win32.LB_SETCURSEL, 1, 0)
	n.overlay.pick()
	if n.overlay != nil || win32.Text(h) != "Muster & Co" || p.st.Values.Sender != "Muster & Co" {
		t.Errorf("%q %+v", win32.Text(h), p.st.Values)
	}
	win32.SetText(h, "a")
	if n.overlay == nil || !n.overlay.key(&win32.Msg{WParam: win32.VK_ESCAPE}) || n.overlay != nil {
		t.Error("Esc does not close the list")
	}
	win32.SetText(h, "zzz")
	if n.overlay != nil {
		t.Error("an empty list")
	}
}

// A value chosen from the list or the calendar is shown from its first character, also after the page was
// built anew (C201): a caret set in a field that has no width yet scrolls the text out of it.
func TestWindowChosenValueIsShown(t *testing.T) {
	n, m, _ := newTestNative(t)
	m.set(func() { m.answer["/v1/waiting/rv-000003"] = "waiting_no_date" })
	n.s.goTo(waitingAt("rv-000003"))
	n.shown(t)
	n.s.page.(*waitingPage).w.Known = []string{"Musterwerk-Karte-Gemeinsam-EUR"}
	n.renderNow()
	for _, c := range []struct {
		id, value string
		open      func(*input)
	}{
		{"sender", "Musterwerk-Karte-Gemeinsam-EUR", n.allSuggestions},
		{"date", "2026-11-09", n.calendar},
	} {
		h := n.bodyB.focus[c.id]
		if h == 0 {
			t.Fatalf("no field %s", c.id)
		}
		win32.SetFocus(h)
		c.open(n.bodyB.fields[h])
		if n.overlay == nil {
			t.Fatalf("%s: nothing to choose from", c.id)
		}
		n.overlay.choose(c.value)
		n.bodySig = "" // as if a message had appeared: the page is built anew
		n.renderNow()
		h = n.bodyB.focus[c.id]
		if n.focused() != h || win32.Text(h) != c.value {
			t.Errorf("%s: %q, focus kept: %t", c.id, win32.Text(h), n.focused() == h)
		}
		const emPosFromChar = 0x00D6
		if x := int16(win32.SendMessage(h, emPosFromChar, 0, 0)); x < 0 {
			t.Errorf("%s: the text begins %d px left of the field", c.id, -x)
		}
	}
}

// Zoom and place of the page images stay while the page is built anew; they are released when it is left.
func TestWindowImages(t *testing.T) {
	n, m, _ := newTestNative(t)
	resize(t, n.w, n.w.theme.Scale, windowW, windowH) // on a small screen, End would leave out images
	m.set(func() { m.answer["/v1/waiting/rv-000001"] = "waiting" })
	n.s.goTo(waitingAt("rv-000001"))
	n.shown(t)
	n.until(t, "the first image", func() bool { return n.pics.Loaded() > 0 })
	asked := func() (k int) {
		for _, c := range m.called() {
			if strings.HasPrefix(c, "IMG ") {
				k++
			}
		}
		return k
	}
	if k := asked(); k > 3 {
		t.Errorf("%d images loaded before they are in sight", k)
	}
	v := n.bodyB.pages
	win32.SendMessage(v.HWND(), win32.WM_KEYDOWN, win32.VK_END, 0)
	n.until(t, "the last image", func() bool { return asked() == 5 && n.pics.Loaded() == 5 })
	for range 20 {
		n.zoom(win32.VK_OEM_PLUS)
	}
	guitest.Shot(t, n.w.hwnd, "zoom-300")
	n.bodySig = ""
	n.renderNow()
	if asked() != 5 || n.pics.Loaded() != 5 {
		t.Error("the images were loaded again")
	}
	n.zoom('0')
	pics := n.pics
	n.s.goTo(wire.Target{Page: wire.PageDashboard})
	n.shown(t)
	if n.pics != nil || pics.Loaded() != 0 {
		t.Error("the images are not released")
	}
}

// A field that has no room for all of a paste says so below it, also after the page was made anew, until
// there is room again or the page is left (C224).
func TestWindowCutPaste(t *testing.T) {
	n, m, _ := newTestNative(t)
	m.set(func() { m.answer["/v1/waiting/rv-000003"] = "waiting_no_date" })
	n.s.goTo(waitingAt("rv-000003"))
	n.shown(t)
	// paste puts text in place of what the field holds, as the user does: with the limit.
	paste := func(id, text string) {
		t.Helper()
		h := n.bodyB.focus[id]
		if h == 0 {
			t.Fatalf("no field %s", id)
		}
		win32.SetSelection(h, 0, -1)
		win32.SendMessage(h, win32.EM_REPLACESEL, 1, uintptr(unsafe.Pointer(win32.UTF16(text))))
	}
	var shows func(h win32.HWND, text string) bool
	shows = func(h win32.HWND, text string) bool {
		return win32.IsWindowVisible(h) && (win32.Text(h) == text ||
			slices.ContainsFunc(win32.ChildWindows(h), func(c win32.HWND) bool { return shows(c, text) }))
	}
	said := func(text string) bool { return shows(n.body.HWND(), text) }
	const sender = "Only 40 characters fit here. The rest was left out."
	long := strings.Repeat("a", 45)
	paste("sender", long)
	n.until(t, "the message", func() bool { return said(sender) })
	if v := n.s.page.(*waitingPage).st.Values.Sender; v != long[:40] {
		t.Errorf("sender %q", v)
	}
	n.bodySig = "" // the page is built anew
	n.renderNow()
	if !said(sender) {
		t.Error("the message is gone after the page was made anew")
	}
	checkLayout(t, n, "cut")
	guitest.Shot(t, n.w.hwnd, "cut-paste")
	paste("sender", "Anna")
	n.until(t, "room again", func() bool { return !said(sender) })
	paste("sender", long[:40]) // fits exactly
	n.renderNow()
	if said(sender) {
		t.Error("a message although everything fits")
	}

	n.s.goTo(wire.Target{Page: wire.PageDocuments})
	n.shown(t)
	paste("q", strings.Repeat("b", 101))
	const filter = "Text: Only 100 characters fit here. The rest was left out."
	n.until(t, "the message of a filter", func() bool { return said(filter) })
	n.s.goTo(wire.Target{Page: wire.PageDashboard})
	n.shown(t)
	n.s.goTo(wire.Target{Page: wire.PageDocuments})
	n.shown(t)
	if said(filter) {
		t.Error("the message came along to another page")
	}
}

// Without a number the time stands right after the title of the card (C229).
func TestWindowCardWithoutNumber(t *testing.T) {
	n, m, _ := newTestNative(t)
	n.shown(t)
	const title = "New since your last visit"
	gap := func() int32 {
		t.Helper()
		var from, to win32.HWND
		var walk func(h win32.HWND)
		walk = func(h win32.HWND) {
			for _, c := range win32.ChildWindows(h) {
				if text := win32.Text(c); text == title && win32.Class(c) == "Static" {
					from = c
				} else if strings.HasPrefix(text, "— ") {
					to = c
				}
				walk(c)
			}
		}
		walk(n.body.HWND())
		if from == 0 || to == 0 {
			t.Fatal("no title or no time")
		}
		return win32.WindowRect(to).Left - win32.WindowRect(from).Right
	}
	one := n.w.theme.Scale.Px(cellGap)
	if g := gap(); g <= 2*one {
		t.Errorf("with a number: %d px between title and time", g)
	}
	old := n.s.page.(*dashboardPage).d
	m.set(func() {
		m.answer["/v1/dashboard"] = `{"api":1,"shell":{},"page":{"since":"2026-12-31 12:10","from":9894,"to":9895,"hash":"e4be1b7f"}}`
	})
	n.s.goTo(wire.Target{Page: wire.PageDocuments})
	n.shown(t)
	n.s.goTo(wire.Target{Page: wire.PageDashboard})
	// The page shows what it had until the answer is there.
	n.until(t, "the new answer", func() bool { return n.s.page.(*dashboardPage).d != old })
	n.shown(t)
	if g := gap(); g != one {
		t.Errorf("without a number: %d px between title and time, not %d", g, one)
	}
	checkLayout(t, n, "nothing new")
	guitest.Shot(t, n.w.hwnd, "nothing-new")
}

// Scrolling moves a page as a whole (C233): a control that stays in view is not painted again, which was
// seen as flicker, and the screen shows what a new painting shows.
func TestWindowScrollsWithoutFlicker(t *testing.T) {
	n, _, _ := newTestNative(t)
	n.s.goTo(wire.Target{Page: wire.PageSettings})
	n.shown(t)
	s := n.w.theme.Scale
	win32.SetWindowPos(n.w.hwnd, win32.Rect{Left: 30, Top: 40, Right: 30 + s.Px(1000), Bottom: 40 + s.Px(600)})
	win32.RedrawAll(n.w.hwnd)
	body, painted := n.body.HWND(), map[win32.HWND]int{}
	var all []win32.HWND
	var walk func(h win32.HWND)
	walk = func(h win32.HWND) {
		for _, c := range win32.ChildWindows(h) {
			all = append(all, c)
			win32.Subclass(c, func(h win32.HWND, msg uint32, _, _ uintptr, def func() uintptr) uintptr {
				if msg == win32.WM_PAINT {
					painted[h]++
				}
				return def()
			})
			walk(c)
		}
	}
	walk(body)
	view := win32.WindowRect(body)
	inView := func(h win32.HWND) bool {
		r := win32.WindowRect(h)
		return win32.IsWindowVisible(h) && r.Top >= view.Top && r.Bottom <= view.Bottom
	}
	stayed, last := 0, int32(0)
	for _, to := range []int32{60, 64, 124, 184, 400, 396, 336, 0} {
		before := map[win32.HWND]bool{}
		for _, h := range all {
			before[h] = inView(h)
		}
		clear(painted)
		n.body.ScrollTo(s.Px(to))
		if n.body.ScrollOffset() == last {
			t.Fatalf("scrolled to %d: the page did not move", to)
		}
		last = n.body.ScrollOffset()
		for _, h := range all {
			if before[h] && inView(h) {
				if stayed++; painted[h] > 0 {
					t.Errorf("scrolled to %d: %s %q stayed in view and was painted", to, win32.Class(h), win32.Text(h))
				}
			}
		}
		got, _ := guitest.Screen(body)
		win32.RedrawAll(body)
		if want, _ := guitest.Screen(body); !slices.Equal(got, want) {
			t.Errorf("scrolled to %d: the screen differs from a new painting", to)
		}
	}
	if stayed == 0 {
		t.Error("nothing stayed in view")
	}
}

// The settings of this PC are asked for while the window is being created (C241).
func TestWindowBeginsWithPCSettings(t *testing.T) {
	w := &Window{busy: true}
	w.OpenPCSettings()
	w.Open(false)
	if w.first.Page != view.PagePC {
		t.Errorf("begins with %+v", w.first)
	}
}
