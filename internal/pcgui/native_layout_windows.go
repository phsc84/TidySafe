package pcgui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/version"
	"github.com/phsc84/tidysafe/internal/wire"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
)

// What the window shows and where: sidebar, header, bars and page (§18.4).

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
	nav, err := widget.NewSidebar(n.w.theme, n.side.HWND(), 0, widget.SidebarLayout{Row: 34, Glyph: 8, Text: 4}, items)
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

// --- drawing ---

// hold keeps the page as it is in front of the user until the end of renderNow, before something on it is made
// anew or moves (C238).
func (n *native) hold() {
	if n.rendering && n.cover == nil {
		n.cover = widget.NewCover(n.w.hwnd)
	}
}

func (n *native) renderNow() {
	n.dirty, n.rendering = false, true
	defer func() {
		n.cover.Lift()
		n.cover, n.rendering = nil, false
	}()
	had := n.focused()
	old := n.cur
	n.cur = n.s.screen()
	c := n.cur
	fresh := old.key != c.key
	if fresh {
		if old.key != "" {
			n.scroll[old.key] = n.body.ScrollOffset()
		}
		clear(n.cut)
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
	n.hold()
	n.headSig = sig
	n.head.Clear()
	st := n.newStack(n.head)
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

// newStack is a stack on a panel of the window: when a render moves its controls, the page is covered.
func (n *native) newStack(p *widget.Panel) *stack {
	st := newStack(n.w.theme, p)
	st.moving = n.hold
	return st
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
	n.hold()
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
	st := n.newStack(n.bar)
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
		blocks = append(slices.Clone(blocks), view.Text{ID: "middle", Text: c.middle, Quiet: true})
	}
	sig := c.key + signature(blocks)
	if sig == n.bodySig && n.bodyB != nil {
		n.bodyB.update(blocks)
		return
	}
	n.hold()
	n.bodySig = sig
	var was bodyPlace
	if n.bodyB != nil && !fresh {
		was = n.placeInBody()
	}
	if n.overlay != nil {
		n.closeOverlay() // its field goes
	}
	win32.SendMessage(n.body.HWND(), win32.WM_SETREDRAW, 0, 0)
	n.body.Clear()
	if fresh {
		n.freePics()
	}
	n.bodySt = n.newStack(n.body)
	n.bodyB = newBuilder(n, firstBodyID)
	n.body.OnCommand, n.body.OnNotify = n.bodyB.command, n.bodyB.notify
	n.bodyB.blocks(n.bodySt, blocks)
	// Before the caret is set, because in a field without a width it would scroll the text out of sight (C201). And while the
	// body is hidden, because moving its controls is faster then (C239).
	n.layout()
	win32.SendMessage(n.body.HWND(), win32.WM_SETREDRAW, 1, 0)
	if !n.returnTo(was) && (was.inBody || fresh && n.focused() != n.nav.HWND()) {
		n.focusPage()
	}
	win32.RedrawAll(n.body.HWND())
}

// bodyPlace is where the user is in the body, kept while its controls are made anew.
type bodyPlace struct {
	inBody   bool   // the focus is in the body
	control  string // the key of the control with the focus
	from, to int    // the selection in its text
	tops     map[string][2]int
}

func (n *native) placeInBody() bodyPlace {
	at := bodyPlace{tops: map[string][2]int{}}
	h := n.focused()
	if at.control, at.inBody = n.bodyB.keys[h]; at.inBody && n.bodyB.fields[h] != nil && isText(n.bodyB.fields[h].v.Kind) {
		at.from, at.to = win32.Selection(h)
	}
	for _, g := range n.bodyB.grids {
		top, page := win32.ListTop(g.hwnd)
		at.tops[g.v.ID] = [2]int{top, page}
	}
	return at
}

// returnTo scrolls the tables to where they were and sets the focus to the same control. false: the
// focus was not in the body, or the control is gone.
func (n *native) returnTo(at bodyPlace) bool {
	for _, g := range n.bodyB.grids {
		if t, ok := at.tops[g.v.ID]; ok {
			g.scrollTo(t[0], t[1])
		}
	}
	h := n.bodyB.focus[at.control]
	if h == 0 || !at.inBody {
		return false
	}
	n.setFocus(h)
	if f := n.bodyB.fields[h]; f != nil && isText(f.v.Kind) {
		win32.SetSelection(h, at.from, at.to)
	}
	return true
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
