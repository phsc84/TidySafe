package pcgui

import (
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
	"github.com/phsc84/tidysafe/internal/version"
	"github.com/phsc84/tidysafe/internal/wire"
)

// The interface window (§18.4): one window in the resident app, on a thread of its own.

const (
	windowClass             = "TidySafeWindow"
	windowW, windowH        = 1000, 900
	windowMinW              = 820
	windowMinH              = 600
	refreshTimer            = 2
	refreshEvery            = 5000 // ms; the session decides whether something is due
	firstBodyID      uint16 = 1000
	firstHeadID      uint16 = 500
)

// Window opens the interface window and brings it to the front.
type Window struct {
	opt Options

	mu   sync.Mutex
	open *native
	busy bool // it is being created
}

// NewWindow returns the window, still closed.
func NewWindow(opt Options) *Window { return &Window{opt: opt} }

// Open shows the window on the page it was on, else a new one on the Dashboard; with
// dashboard it goes there in any case (§20.4.6). It returns at once.
func (w *Window) Open(dashboard bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if n := w.open; n != nil {
		n.w.post(func() {
			n.toFront()
			if dashboard && !n.s.open && n.s.running == "" {
				n.s.goTo(wire.Target{Page: wire.PageDashboard})
			}
		})
		return
	}
	if w.busy {
		return
	}
	w.busy = true
	go w.run()
}

// Close closes the window, when the app ends.
func (w *Window) Close() {
	w.mu.Lock()
	n := w.open
	w.mu.Unlock()
	if n != nil {
		n.w.post(n.close)
	}
}

// run is the life of one window. A panic closes it; the app goes on.
func (w *Window) run() {
	log := w.opt.Log
	defer func() {
		if r := recover(); r != nil {
			log.Error("window: panic", "error", fmt.Sprint(r), "stack", string(debug.Stack()))
		}
		w.mu.Lock()
		w.open, w.busy = nil, false
		w.mu.Unlock()
	}()
	err := onThread(func() error {
		n, err := newNative(w.opt)
		if err != nil {
			return err
		}
		defer n.s.close()
		w.mu.Lock()
		w.open, w.busy = n, false
		w.mu.Unlock()
		n.s.start()
		n.renderNow()
		n.showFirst()
		return loop(n.preview, func() bool { n.watchFocus(); return n.ended })
	})
	if err != nil {
		log.Error("window", "error", err.Error())
	}
}

// native draws what the session says and brings back what the user does. Its fields belong to the
// window's thread.
type native struct {
	w     *window
	s     *session
	cur   screen
	ended bool
	dirty bool

	side, head, bar, body *widget.Panel
	nav                   *widget.Sidebar
	brand, mode, build    win32.HWND
	navHover              int
	modeColors            func() (fore, back widget.Color)

	headSt, barSt, bodySt    *stack
	headB, barB, bodyB       *builder
	headSig, barSig, bodySig string

	scroll    map[string]int32 // by page
	lastFocus win32.HWND
	away      bool       // another window is active
	kept      win32.HWND // the control that gets the focus back then
	filling   bool
	scrolls   bool // the page is higher than the window
	overlay   *overlay
	place     *pcapp.WindowPlace

	pics    *widget.Pictures // the page images of the document on the screen
	picsKey string
	want    string // the field that gets the focus with the next render
}

func newNative(opt Options) (*native, error) {
	w, err := newWindow(windowClass, "TidySafe", windowW, windowH, windowMinW, windowMinH)
	if err != nil {
		return nil, err
	}
	n := &native{w: w, scroll: map[string]int32{}, navHover: -1}
	n.s = newSession(opt, n)
	n.place = opt.App.Place()
	if err := n.panels(); err != nil {
		w.destroy()
		return nil, err
	}
	w.onLayout = func() { n.closeOverlay(); n.layout() }
	w.onRestyle = func(bool) { n.remake() }
	w.onClose = n.close
	w.onMessage = n.message
	w.onDestroy = func() { n.ended = true }
	return n, nil
}

// panels creates the parts of the window, empty.
func (n *native) panels() error {
	pal := n.w.theme.Palette
	for _, p := range []struct {
		to   **widget.Panel
		back widget.Color
	}{{&n.side, pal.SurfaceAlt}, {&n.head, pal.Surface}, {&n.bar, pal.Surface}, {&n.body, pal.Surface}} {
		q, err := widget.NewPanel(n.w.theme, n.w.hwnd, 0, widget.PanelStyle{Back: p.back})
		if err != nil {
			return err
		}
		win32.SetStyle(q.HWND(), win32.Style(q.HWND())|win32.WS_CLIPSIBLINGS)
		*p.to = q
	}
	n.brand = n.side.Label("TidySafe", widget.TextTitle, pal.Text)
	var items []widget.SidebarItem
	for i, v := range view.Nav {
		items = append(items, widget.SidebarItem{Glyph: navGlyphs[i], Text: v.Text})
	}
	nav, err := widget.NewSidebar(n.w.theme, n.side.HWND(), 0, items)
	if err != nil {
		return err
	}
	n.nav = nav
	n.side.Adopt(nav.HWND())
	nav.OnSelect = func(i int) { n.s.goTo(wire.Target{Page: view.Nav[i].Page}) }
	nav.OnHover = func(i int) {
		if i != n.navHover {
			n.navHover = i
			n.side.PopTip()
		}
	}
	n.side.TipFunc(nav.HWND(), n.navTip)
	const idMode = 1
	n.mode = n.side.BadgeButton("", idMode, func() (widget.Color, widget.Color) { return n.modeColors() })
	n.modeColors = func() (widget.Color, widget.Color) { return pal.Neutral, pal.NeutralBack }
	n.build = n.side.Label("", widget.TextCaption, pal.TextSecondary)
	n.side.OnCommand = func(id, code uint16) {
		if id == idMode && code == win32.BN_CLICKED {
			n.s.goTo(wire.Target{Page: wire.PageSettings})
		}
	}
	n.body.OnScroll = func() { n.closeOverlay(); n.placeBody() }
	return nil
}

var navGlyphs = []widget.Glyph{{Code: 0xE80F, Fallback: "⌂"}, {Code: 0xE8A5, Fallback: "☰"}, {Code: 0xE74D, Fallback: "×"}, widget.GlyphSettings, widget.GlyphInfo, widget.GlyphHistory}

// remake builds everything anew, after the scale or the colors changed.
func (n *native) remake() {
	n.closeOverlay()
	for _, p := range []*widget.Panel{n.side, n.head, n.bar, n.body} {
		p.Destroy()
	}
	n.headSig, n.barSig, n.bodySig = "", "", ""
	if err := n.panels(); err != nil {
		n.s.opt.Log.Error("window", "error", err.Error())
		return
	}
	n.renderNow()
}

// --- front ---

func (n *native) post(f func()) { n.w.post(f) }

// render shows the session's screen soon: once for many changes, and never inside a control's own
// message, because its control may go.
func (n *native) render() {
	if !n.dirty {
		n.dirty = true
		n.w.post(func() {
			if n.dirty && !n.ended {
				n.renderNow()
			}
		})
	}
}

func (n *native) copy(text string) {
	if err := win32.CopyText(n.w.hwnd, text); err != nil {
		n.s.opt.Log.Warn("window: not copied", "error", err.Error())
	}
}

func (n *native) ask(title, text, yes string) bool {
	n.s.open = true
	defer func() { n.s.open = false }()
	const idYes = 100
	b, _, err := win32.TaskDialog{Title: "TidySafe", Instruction: title, Content: text, Icon: win32.TD_INFORMATION_ICON,
		Buttons: []win32.TaskButton{{ID: idYes, Text: yes}, {ID: win32.IDCANCEL, Text: "Cancel"}}}.Show(n.w.hwnd)
	return err == nil && b == idYes
}

func (n *native) saveAs(name string) (string, bool) {
	n.s.open = true
	defer func() { n.s.open = false }()
	path, ok, err := win32.SaveDialog(n.w.hwnd, "Save as", name)
	if err != nil {
		n.s.opt.Log.Error("window: save dialog", "error", err.Error())
	}
	return path, ok
}

func (n *native) downloads() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Downloads, 0)
}

func (n *native) openFolder(path string) error { return win32.ShowInFolder(path) }

// --- drawing ---

func (n *native) renderNow() {
	n.dirty = false
	had := n.focused()
	old := n.cur
	n.cur = n.s.screen()
	c := n.cur
	fresh := old.key != c.key
	if fresh {
		if old.key != "" {
			n.scroll[old.key] = n.body.ScrollOffset()
		}
		n.closeOverlay()
	}
	n.filling = true
	setText(n.w.hwnd, c.page.Title+" – TidySafe")
	n.renderSide(c)
	n.renderHead(c)
	n.renderBar(c)
	n.renderBody(c, fresh)
	n.filling = false
	if h := n.bodyB.focus[n.want]; n.want != "" && h != 0 {
		n.setFocus(h)
	}
	if had != 0 && !win32.IsWindow(had) && !win32.IsWindow(n.focused()) {
		n.setFocus(n.w.hwnd) // its control is gone: the keys of the window keep working
	}
	n.layout()
	if fresh {
		n.body.ScrollTo(n.scroll[c.key])
	}
	if h := n.bodyB.focus[n.want]; n.want != "" && h != 0 {
		n.bringIntoView(h)
	}
	n.want = ""
	if n.pics != nil && c.online && !old.online {
		n.retryPics()
	}
}

func (n *native) focus(field string) { n.want = field }

func (n *native) freePics() {
	if n.pics != nil {
		n.pics.Free()
		n.pics, n.picsKey = nil, ""
	}
}

// retryPics asks again for the page images that did not come.
func (n *native) retryPics() {
	n.pics.Retry()
	if n.bodyB != nil && n.bodyB.pages != nil {
		n.bodyB.pages.Refresh()
	}
}

func (n *native) renderSide(c screen) {
	pal := n.w.theme.Palette
	n.nav.Select(c.nav)
	name := ""
	if c.shell.Waiting+c.shell.New > 0 {
		name = fmt.Sprintf("%d waiting for you, %d new since your last visit", c.shell.Waiting, c.shell.New)
	}
	n.nav.SetCounts(0, view.Short(c.shell.Waiting), view.Short(c.shell.New), name)
	setShown(n.mode, c.known)
	if !c.known {
		return
	}
	n.modeColors = func() (widget.Color, widget.Color) {
		switch c.shell.Mode {
		case wire.ModeDryRun:
			return pal.DryRun, pal.DryRunBack
		case wire.ModeSupervised:
			return pal.Warning, pal.WarningBack
		case wire.ModeLive:
			return pal.Success, pal.SuccessBack
		}
		return pal.Neutral, pal.NeutralBack
	}
	setText(n.mode, view.ModeName(c.shell.Mode))
	n.side.Tip(n.mode, c.shell.ModeText+" Click for what the modes do.")
	setText(n.build, version.Text(c.shell.Version, time.Local))
	n.side.Tip(n.build, "TidySafe on the Mac: "+c.shell.Version)
}

func (n *native) navTip() string {
	if n.navHover < 0 {
		return ""
	}
	tip := fmt.Sprintf("Alt+%d", n.navHover+1)
	if n.navHover == 0 && n.cur.known {
		tip = fmt.Sprintf("Waiting for you: %d\nNew since your last visit: %d\n%s", n.cur.shell.Waiting, n.cur.shell.New, tip)
	}
	return tip
}

func (n *native) renderHead(c screen) {
	pal := n.w.theme.Palette
	crumbs := c.page.Crumbs
	if len(crumbs) == 0 {
		crumbs = []view.Crumb{{Text: "TidySafe", To: wire.Target{Page: wire.PageDashboard}}}
	}
	sig := fmt.Sprintf("%v %q %q %v", crumbs, c.page.Title, c.page.Desc, c.online)
	if w := c.page.Walk; w != nil {
		sig += fmt.Sprint(w.Text, w.Prev, w.Next)
	}
	if sig == n.headSig {
		return
	}
	n.headSig = sig
	n.head.Clear()
	st := newStack(n.w.theme, n.head)
	b := newBuilder(n, firstHeadID)
	n.headSt, n.headB = st, b
	n.head.OnCommand = b.command
	var cells []cell
	for i, cr := range crumbs {
		l, _ := b.button(st, view.Button{ID: fmt.Sprintf("crumb%d", i), Text: cr.Text, Link: true, Offline: true, Act: view.Go(cr.To)})
		cells = append(cells, l, cell{hwnd: n.head.Label("›", widget.TextBody, pal.TextSecondary), dip: 8, height: lineHeight - 2})
	}
	cells = append(cells, cell{hwnd: n.head.Label(c.page.Title, widget.TextBody, pal.TextSecondary), fill: true, height: lineHeight - 2})
	if w := c.page.Walk; w != nil {
		for _, bt := range []view.Button{walkButton("prev", "‹ Previous", "Ctrl+Page up", w.Prev), {ID: "at", Text: w.Text, Label: true}, walkButton("next", "Next ›", "Ctrl+Page down", w.Next)} {
			l, _ := b.button(st, bt)
			cells = append(cells, l)
		}
	}
	st.add(0, lineHeight, cells...)
	st.para(4, c.page.Title, widget.TextHero, pal.Text)
	if c.page.Desc != "" {
		st.para(2, c.page.Desc, widget.TextBody, pal.TextSecondary)
	}
	win32.RedrawAll(n.head.HWND())
}

func walkButton(id, text, tip string, to *wire.Target) view.Button {
	b := view.Button{ID: id, Text: text, Tip: tip, Link: true, Disabled: to == nil}
	if to != nil {
		b.Act = view.Go(*to)
	}
	return b
}

func (n *native) renderBar(c screen) {
	pal := n.w.theme.Palette
	sig := ""
	if c.bar != nil {
		sig = fmt.Sprintf("%+v", *c.bar)
	}
	if sig == n.barSig {
		return
	}
	n.barSig, n.barSt, n.barB = sig, nil, nil
	n.bar.Clear()
	if c.bar == nil {
		return
	}
	back := pal.NeutralBack
	if !c.bar.Quiet {
		switch c.bar.Tone {
		case wire.ToneOK:
			back = pal.SuccessBack
		case wire.ToneWarning:
			back = pal.WarningBack
		case wire.ToneCritical:
			back = pal.ErrorBack
		case wire.ToneInfo:
			back = pal.Selection
		}
	}
	n.bar.SetBack(back)
	st := newStack(n.w.theme, n.bar)
	b := newBuilder(n, firstHeadID+100)
	n.barSt, n.barB = st, b
	n.bar.OnCommand = b.command
	g, color, name := toneGlyph(pal, c.bar.Tone)
	if c.bar.Quiet {
		color = pal.Neutral
	}
	i, _ := st.icon(g, color, name)
	t := st.text(strings.TrimSpace(c.bar.Title+" "+c.bar.Text), widget.TextBody, pal.Text)
	n.bar.Tip(t.hwnd, c.bar.Tip)
	cells := []cell{i, t}
	for _, bt := range c.bar.Buttons {
		l, _ := b.button(st, bt)
		if bt.ID == "bar_close" {
			win32.SetAccessibleName(l.hwnd, "Close")
		}
		cells = append(cells, l)
	}
	st.add(0, lineHeight, cells...)
	win32.RedrawAll(n.bar.HWND())
}

func (n *native) renderBody(c screen, fresh bool) {
	blocks := c.page.Blocks
	if c.middle != "" {
		blocks = []view.Block{view.Text{ID: "middle", Text: c.middle, Quiet: true}}
	}
	sig := c.key + signature(blocks)
	if sig == n.bodySig && n.bodyB != nil {
		n.bodyB.update(blocks)
		return
	}
	n.bodySig = sig
	had, from, to, inBody := "", 0, 0, false
	tops := map[string][2]int{}
	if n.bodyB != nil && !fresh {
		h := n.focused()
		if had, inBody = n.bodyB.keys[h]; inBody && n.bodyB.fields[h] != nil && isText(n.bodyB.fields[h].v.Kind) {
			from, to = win32.Selection(h)
		}
		for _, g := range n.bodyB.grids {
			top, page := win32.ListTop(g.hwnd)
			tops[g.v.ID] = [2]int{top, page}
		}
	}
	if n.overlay != nil {
		n.closeOverlay() // its field goes
	}
	win32.SendMessage(n.body.HWND(), win32.WM_SETREDRAW, 0, 0)
	n.body.Clear()
	if fresh {
		n.freePics()
	}
	n.bodySt = newStack(n.w.theme, n.body)
	n.bodyB = newBuilder(n, firstBodyID)
	n.body.OnCommand, n.body.OnNotify = n.bodyB.command, n.bodyB.notify
	n.bodyB.blocks(n.bodySt, blocks)
	win32.SendMessage(n.body.HWND(), win32.WM_SETREDRAW, 1, 0)
	for _, g := range n.bodyB.grids {
		if t, ok := tops[g.v.ID]; ok {
			g.scrollTo(t[0], t[1])
		}
	}
	switch h := n.bodyB.focus[had]; {
	case h != 0 && inBody:
		n.setFocus(h)
		if f := n.bodyB.fields[h]; f != nil && isText(f.v.Kind) {
			win32.SetSelection(h, from, to)
		}
	case inBody || fresh && n.focused() != n.nav.HWND():
		n.focusPage()
	}
	win32.RedrawAll(n.body.HWND())
}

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

func (n *native) layout() {
	if n.headSt == nil || win32.IsMinimized(n.w.hwnd) {
		return
	}
	sc := n.w.theme.Scale
	area := widget.NewArea(sc, win32.ClientRect(n.w.hwnd))
	side := area.Left(widget.SidebarWidth)
	resized := win32.WindowRect(n.side.HWND()).Height() != side.Height()
	win32.SetWindowPos(n.side.HWND(), side)
	h := side.Height()
	pad := sc.Px(12)
	win32.SetWindowPos(n.brand, win32.Rect{Left: pad + sc.Px(4), Top: pad, Right: side.Width() - pad, Bottom: pad + sc.Px(28)})
	foot := sc.Px(64)
	win32.SetWindowPos(n.nav.HWND(), win32.Rect{Top: pad + sc.Px(34), Right: side.Width(), Bottom: h - foot})
	mw, _ := n.w.theme.Fonts.Measure(win32.Text(n.mode), widget.TextCaption)
	win32.SetWindowPos(n.mode, win32.Rect{Left: pad, Top: h - foot + sc.Px(8), Right: pad + mw + sc.Px(18), Bottom: h - foot + sc.Px(28)})
	win32.SetWindowPos(n.build, win32.Rect{Left: pad, Top: h - foot + sc.Px(34), Right: side.Width() - sc.Px(4), Bottom: h - foot + sc.Px(52)})
	if resized {
		// As in stack.place: a control that moves takes along the pixels of the one that moved over it.
		win32.InvalidateAll(n.side.HWND())
	}

	padX, padY := sc.Px(widget.ContentPaddingX), sc.Px(widget.ContentPaddingY)
	width := area.Rest().Width() - 2*padX
	hh := n.headSt.height(width) + padY + sc.Px(8)
	win32.SetWindowPos(n.head.HWND(), area.TopPx(hh))
	n.headSt.place(padX, padY-sc.Px(4), width)
	barH := int32(0)
	if n.barSt != nil {
		in := sc.Px(10)
		barH = n.barSt.height(width-2*in) + 2*sc.Px(8)
		r := area.TopPx(barH + sc.Px(8))
		r.Left, r.Right, r.Bottom = r.Left+padX, r.Right-padX, r.Bottom-sc.Px(8)
		win32.SetWindowPos(n.bar.HWND(), r)
		n.barSt.place(in, sc.Px(8), width-2*in)
	}
	win32.SetVisible(n.bar.HWND(), n.barSt != nil)
	win32.SetWindowPos(n.body.HWND(), area.Rest())
	n.layoutBody()
}

// bodyWidth is the width the page gets, beside the scroll bar if there is one.
func (n *native) bodyWidth(scrolls bool) int32 {
	sc := n.w.theme.Scale
	w := win32.WindowRect(n.body.HWND()).Width() - 2*sc.Px(widget.ContentPaddingX)
	if scrolls {
		w -= win32.SystemMetric(win32.SM_CXVSCROLL, uint32(sc)) - sc.Px(4)
	}
	return max(w, 1)
}

func (n *native) layoutBody() {
	if n.bodySt == nil {
		return
	}
	sc := n.w.theme.Scale
	view := win32.WindowRect(n.body.HWND()).Height()
	bottom := sc.Px(widget.ContentPaddingY)
	if g := n.bodyB.fill; g != nil {
		g.extra = 0
	}
	h := n.bodySt.height(n.bodyWidth(false)) + bottom
	if g := n.bodyB.fill; g != nil && h < view {
		g.extra = view - h
		h = view
	}
	if n.scrolls = h > view; n.scrolls {
		h = n.bodySt.height(n.bodyWidth(true)) + bottom
	}
	n.body.SetScroll(h)
	n.placeBody()
}

func (n *native) placeBody() {
	if n.bodySt == nil {
		return
	}
	n.bodySt.place(n.w.theme.Scale.Px(widget.ContentPaddingX), -n.body.ScrollOffset(), n.bodyWidth(n.scrolls))
}

// --- what the user does ---

func (n *native) message(msg uint32, wparam, lparam uintptr) (uintptr, bool) {
	switch msg {
	case win32.WM_ACTIVATE:
		if wparam&0xffff == 0 {
			if !n.away {
				n.kept, n.away = win32.Focus(), true
			}
			return 0, true
		}
		if wparam>>16 != 0 { // still minimized
			return 0, true
		}
		if n.away {
			n.away = false
			if !win32.IsWindow(n.kept) {
				n.kept = n.w.hwnd
			}
			win32.SetFocus(n.kept)
			return 0, true
		}
	case win32.WM_COMMAND:
		return 0, true // Esc and Enter of the dialog manager do nothing here
	case win32.DM_GETDEFID:
		return 0, true
	case win32.WM_TIMER:
		if wparam == refreshTimer && !win32.IsMinimized(n.w.hwnd) {
			n.s.tick()
		}
		return 0, true
	case win32.WM_CONTEXTMENU:
		if n.bodyB != nil {
			if g := n.bodyB.grids[win32.HWND(wparam)]; g != nil {
				g.menu(win32.PointParam(lparam))
				return 0, true
			}
		}
	case win32.WM_ENTERSIZEMOVE:
		n.closeOverlay()
	case win32.WM_EXITSIZEMOVE:
		n.savePlace()
	case win32.WM_ENDSESSION:
		n.savePlace()
	}
	return 0, false
}

func (n *native) menu(at win32.Point, items []win32.MenuItem) uint16 {
	n.s.open = true
	defer func() { n.s.open = false }()
	return win32.ShowMenu(n.w.hwnd, at, items)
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
	ctrl, alt, shift := win32.KeyDown(win32.VK_CONTROL), m.Message == win32.WM_SYSKEYDOWN, win32.KeyDown(win32.VK_SHIFT)
	h := win32.Focus()
	if n.overlay != nil && n.overlay.key(m) {
		return true
	}
	switch k := m.WParam; {
	case alt && !ctrl && k >= '1' && k < '1'+uintptr(len(view.Nav)):
		n.s.goTo(wire.Target{Page: view.Nav[k-'1'].Page})
	case alt && !ctrl && k == win32.VK_LEFT:
		n.s.goBack()
	case alt:
		return false
	case k == win32.VK_F5:
		n.s.act(view.Act{Name: view.ActReload})
		if n.pics != nil {
			n.retryPics()
		}
	case ctrl && n.zoom(k):
	case k == win32.VK_DOWN && n.fieldOf(h) != nil && n.fieldOf(h).v.Kind == view.Suggest:
		n.allSuggestions(n.fieldOf(h))
	case ctrl && k == 'F':
		n.find()
	case ctrl && (k == win32.VK_PRIOR || k == win32.VK_NEXT):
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
	case ctrl && k == win32.VK_RETURN:
		n.primary()
	case k == win32.VK_ESCAPE:
		// Esc never leaves a page; the dialog manager must not see it.
	case k == win32.VK_RETURN && !ctrl && !shift:
		if g := n.gridOf(h); g != nil {
			g.open(win32.ListSelected(h))
			return true
		}
		if f := n.fieldOf(h); f != nil {
			f.changed(true)
			return true
		}
		return false
	case (k == win32.VK_PRIOR || k == win32.VK_NEXT) && n.gridOf(h) == nil && n.fieldOf(h) == nil && win32.Style(h)&win32.WS_VSCROLL == 0:
		view := win32.ClientRect(n.body.HWND()).Height() * 9 / 10
		if k == win32.VK_PRIOR {
			view = -view
		}
		n.body.ScrollTo(n.body.ScrollOffset() + view)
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

func (n *native) savePlace() {
	r, max := win32.NormalPlace(n.w.hwnd)
	if r.Width() <= 0 {
		return
	}
	n.s.opt.App.SetPlace(pcapp.WindowPlace{X: int(r.Left), Y: int(r.Top), Width: int(r.Width()), Height: int(r.Height()), Maximized: max})
}

func (n *native) toFront() {
	if win32.IsMinimized(n.w.hwnd) {
		win32.ShowWindow(n.w.hwnd, win32.SW_RESTORE)
	}
	win32.SetForeground(n.w.hwnd)
}

func (n *native) close() {
	n.savePlace()
	n.closeOverlay()
	n.w.destroy()
	n.freePics()
}
