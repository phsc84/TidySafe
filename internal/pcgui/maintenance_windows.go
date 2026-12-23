package pcgui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
	"github.com/phsc84/tidysafe/internal/pcsetup"
)

// The maintenance window (§20.3.1, D35): one window of a process of its own that shows the pages of
// pcsetup.UI one after the other. The run works in another goroutine and waits for the answers.

const (
	maintenanceClass = "TidySafeMaintenance"
	maintenanceMutex = `Local\TidySafePCMaintenance`

	idFirstButton = 100 // the buttons of the footer, from left to right
	idBody        = 200 // controls in the content

	pagePadding = 24
	timerTick   = 1
)

// Maintain opens the maintenance window and runs f in it. If another one is open, that one comes to
// the front instead and says so if it is busy with something else.
func Maintain(r Request, f func(ctx context.Context, ui pcsetup.UI) error) error {
	name, err := windows.UTF16PtrFromString(maintenanceMutex)
	if err != nil {
		return err
	}
	if _, err := windows.CreateMutex(nil, false, name); errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		showOther(r)
		return nil
	} else if err != nil {
		return err
	}
	return onThread(func() error {
		m, err := newMaintenance(r)
		if err != nil {
			return err
		}
		return m.run(f)
	})
}

func frontMessage() uint32 { return win32.RegisteredMessage("TidySafeMaintenanceFront") }

// showOther asks the open maintenance window to come to the front; it may still be opening.
func showOther(r Request) {
	for range 20 {
		if h := win32.FindWindow(maintenanceClass); h != 0 {
			win32.AllowForeground()
			win32.PostMessage(h, frontMessage(), uintptr(r), 0) //nolint:errcheck // it may have closed just now
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// maintenance is the window. Its fields belong to the window's thread, except where noted.
type maintenance struct {
	w       *window
	request Request
	front   uint32
	head    *widget.Panel
	body    *widget.Panel
	foot    *widget.Panel
	headSt  *stack
	bodySt  *stack
	footSt  *stack
	page    *page
	moved   bool // the user has moved the focus on this page
	focus   win32.HWND
	bodyFns map[uint16]func() // commands of controls in the content
	editFns map[uint16]func() // changes of fields in the content
	editor  *editorPage       // while a text is edited, also behind other pages
	stop    context.CancelFunc
	ended   bool
	// confirm asks a question before something is lost; tests replace it.
	confirm func(q question) bool
	// saveAs asks where to save a file; tests replace it.
	saveAs func(owner win32.HWND, title, name string) (path string, ok bool, err error)
}

// question has two answers; yes is the one that loses something, no the default.
type question struct{ title, text, yes, no string }

// page is what the window shows.
type page struct {
	title, text string
	build       func(s *stack)
	buttons     []pageButton // from left to right, at the bottom right
	left        *pageButton  // at the bottom left
	primary     int          // index in buttons, -1 = none
	// guarded: Enter does nothing until the user has moved to a button (C82).
	guarded bool
	cancel  func() // Esc and the close button
	focus   func() win32.HWND
	start   func() win32.HWND // the content is scrolled to this control at first; nil: to the top
	tick    func()            // every second
	busy    bool              // the Mac is being changed: no sleep, no silent logoff
	editor  *editorPage
}

type pageButton struct {
	text string
	do   func()
	hwnd win32.HWND
	off  bool // disabled
}

// press does what a click does.
func (b *pageButton) press() {
	if b.hwnd != 0 && win32.IsEnabled(b.hwnd) {
		b.do()
	}
}

func newMaintenance(r Request) (*maintenance, error) {
	width, height := int32(760), int32(720) // the steps of an update; less on a small screen
	if r == RequestEditRules || r == RequestEditSettings {
		width, height = 980, 760
	}
	w, err := newWindow(maintenanceClass, "TidySafe", width, height, 760, 560)
	if err != nil {
		return nil, err
	}
	m := &maintenance{w: w, request: r, front: frontMessage(), stop: func() {}}
	m.confirm, m.saveAs = m.askQuestion, win32.SaveDialog
	pal := w.theme.Palette
	for _, p := range []struct {
		to   **widget.Panel
		back widget.Color
	}{{&m.head, pal.Surface}, {&m.body, pal.Surface}, {&m.foot, pal.SurfaceAlt}} {
		if *p.to, err = widget.NewPanel(w.theme, w.hwnd, 0, widget.PanelStyle{Back: p.back}); err != nil {
			w.destroy()
			return nil, err
		}
		(*p.to).OnCommand = m.command
	}
	m.body.OnScroll = m.placeBody
	w.onLayout = m.layout
	w.onRestyle = m.restyle
	w.onClose = m.cancel
	w.onMessage = m.message
	return m, nil
}

// run shows the window and runs f until it returns.
func (m *maintenance) run(f func(ctx context.Context, ui pcsetup.UI) error) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.stop = cancel
	m.w.onDestroy = func() { m.ended = true; cancel() }
	m.w.show()
	var err error
	go func() {
		err = f(ctx, pageUI{m})
		m.w.post(m.w.destroy)
	}()
	if lerr := loop(m.preview, func() bool { m.watchFocus(); return m.ended }); lerr != nil {
		return lerr
	}
	return err
}

func (m *maintenance) message(msg uint32, wparam, lparam uintptr) (uintptr, bool) {
	switch msg {
	case win32.WM_COMMAND: // Enter and Esc, from the dialog manager
		m.command(win32.LoWord(wparam), win32.HiWord(wparam))
		return 0, true
	case win32.DM_GETDEFID:
		if p := m.page; p != nil && p.primary >= 0 && !p.guarded {
			return win32.DC_HASDEFID<<16 | uintptr(idFirstButton+p.primary), true
		}
		return 0, true
	case win32.WM_TIMER:
		if m.page != nil && m.page.tick != nil {
			m.page.tick()
		}
		return 0, true
	case win32.WM_QUERYENDSESSION:
		if m.page != nil && m.page.busy {
			return 0, true
		}
	case m.front:
		win32.ShowWindow(m.w.hwnd, win32.SW_SHOWNORMAL)
		win32.SetForeground(m.w.hwnd)
		if Request(wparam) != m.request {
			win32.TaskDialog{Title: "TidySafe", Instruction: "Finish this first", Icon: win32.TD_INFORMATION_ICON,
				Content: "TidySafe does one of these things at a time. Finish or cancel what this window shows, then start the other one again.",
				Buttons: []win32.TaskButton{{ID: win32.IDCANCEL, Text: "OK"}}}.Show(m.w.hwnd) //nolint:errcheck // nothing to do about it
		}
		return 0, true
	}
	return 0, false
}

func (m *maintenance) command(id, code uint16) {
	if code == win32.EN_CHANGE && m.page != nil && m.editFns[id] != nil {
		m.editFns[id]()
		return
	}
	if code != win32.BN_CLICKED {
		return
	}
	p := m.page
	switch {
	case p == nil:
	case id == win32.IDCANCEL:
		m.cancel()
	case id >= idFirstButton && int(id) < idFirstButton+len(p.buttons):
		p.buttons[id-idFirstButton].press()
	case p.left != nil && id == idBody-1:
		p.left.press()
	case m.bodyFns[id] != nil:
		m.bodyFns[id]()
	}
}

func (m *maintenance) cancel() {
	if m.page != nil && m.page.cancel != nil {
		m.page.cancel()
		return
	}
	m.stop()
}

// preview sees every message of the thread before the dialog manager.
func (m *maintenance) preview(msg *win32.Msg) bool {
	if win32.TopWindow(msg.Hwnd) != m.w.hwnd || m.page == nil {
		return false
	}
	switch msg.Message {
	case win32.WM_LBUTTONDOWN:
		m.moved = true
	case win32.WM_KEYDOWN:
		if m.page.editor != nil {
			if m.page.editor.key(msg.WParam) {
				return true
			}
		}
		switch msg.WParam {
		case win32.VK_RETURN:
			return m.page.guarded && !m.moved
		case win32.VK_TAB, win32.VK_LEFT, win32.VK_RIGHT, win32.VK_UP, win32.VK_DOWN:
			m.moved = true
		case win32.VK_PRIOR, win32.VK_NEXT:
			if win32.Style(win32.Focus())&win32.WS_VSCROLL != 0 {
				return false // the details scroll themselves
			}
			view := win32.ClientRect(m.body.HWND()).Height()
			if msg.WParam == win32.VK_PRIOR {
				view = -view
			}
			m.body.ScrollTo(m.body.ScrollOffset() + view)
			return true
		}
	}
	return false
}

// watchFocus scrolls the control that got the focus into view.
func (m *maintenance) watchFocus() {
	if m.ended {
		return
	}
	h := win32.Focus()
	if h == m.focus {
		return
	}
	m.focus = h
	if h != 0 && win32.Parent(h) == m.body.HWND() {
		m.reveal(h)
	}
}

// reveal scrolls a control of the content into view.
func (m *maintenance) reveal(h win32.HWND) {
	r, view := win32.WindowRect(h), win32.WindowRect(m.body.HWND())
	gap := m.w.theme.Scale.Px(cellGap)
	switch {
	case r.Top-gap < view.Top:
		m.body.ScrollTo(m.body.ScrollOffset() + r.Top - gap - view.Top)
	case r.Bottom+gap > view.Bottom:
		m.body.ScrollTo(m.body.ScrollOffset() + min(r.Bottom+gap-view.Bottom, r.Top-gap-view.Top))
	}
}

// show replaces the page.
func (m *maintenance) show(p *page) {
	m.page, m.moved, m.focus = p, false, 0
	m.bodyFns, m.editFns = map[uint16]func(){}, map[uint16]func(){}
	if m.editor != nil {
		m.editor.show(p.editor != nil)
	}
	m.body.Show(p.editor == nil)
	for _, q := range []*widget.Panel{m.head, m.body, m.foot} {
		q.Clear()
	}
	m.body.ScrollTo(0)
	t := m.w.theme
	m.headSt = newStack(t, m.head)
	m.headSt.para(0, p.title, widget.TextTitle, t.Palette.Text)
	if p.text != "" {
		m.headSt.para(6, p.text, widget.TextBody, t.Palette.TextSecondary)
	}
	m.bodySt = newStack(t, m.body)
	if p.build != nil {
		p.build(m.bodySt)
	}
	m.footSt = newStack(t, m.foot)
	var cells []cell
	if p.left != nil {
		c := m.footSt.button(p.left.text, idBody-1)
		p.left.hwnd = c.hwnd
		cells = append(cells, c)
	}
	cells = append(cells, cell{fill: true})
	for i := range p.buttons {
		b := &p.buttons[i]
		id := uintptr(idFirstButton + i)
		if i == p.primary {
			b.hwnd = m.foot.PrimaryButton(b.text, id)
		} else {
			b.hwnd = m.foot.Button(b.text, id)
		}
		win32.Enable(b.hwnd, !b.off)
		cells = append(cells, cell{hwnd: b.hwnd, auto: true, pad: 28, height: widget.ButtonHeight})
	}
	m.footSt.add(0, widget.ButtonHeight, cells...)
	m.layout()
	if p.start != nil {
		r, view := win32.WindowRect(p.start()), win32.WindowRect(m.body.HWND())
		m.body.ScrollTo(r.Top - view.Top - t.Scale.Px(cellGap))
	}
	win32.RedrawAll(m.w.hwnd)

	win32.KillTimer(m.w.hwnd, timerTick)
	if p.tick != nil {
		win32.SetTimer(m.w.hwnd, timerTick, 1000)
	}
	win32.KeepAwake(p.busy)
	if p.busy {
		win32.BlockShutdown(m.w.hwnd, "TidySafe is changing the Mac.")
	} else {
		win32.UnblockShutdown(m.w.hwnd)
	}
	m.setFocus()
}

func (m *maintenance) setFocus() {
	p := m.page
	h := win32.HWND(0)
	switch {
	case p.focus != nil:
		h = p.focus()
	case p.primary >= 0 && !p.guarded && !p.buttons[p.primary].off:
		h = p.buttons[p.primary].hwnd
	case len(p.buttons) > 0:
		h = p.buttons[0].hwnd
	}
	if h != 0 {
		win32.SetFocus(h)
	}
}

// freeze disables the buttons once the page is answered, until the next page.
func (m *maintenance) freeze() {
	for _, b := range m.page.buttons {
		win32.Enable(b.hwnd, false)
	}
	if m.page.editor != nil && m.page.left != nil {
		win32.Enable(m.page.left.hwnd, false)
	}
	m.page.cancel = func() {}
}

func (m *maintenance) layout() {
	if m.page == nil {
		return
	}
	c, s := win32.ClientRect(m.w.hwnd), m.w.theme.Scale
	pad, vpad := s.Px(pagePadding), s.Px(14)
	width := c.Width() - 2*pad
	headH := pad + m.headSt.height(width) + s.Px(4)
	footH := 2*vpad + m.footSt.height(width)
	win32.SetWindowPos(m.head.HWND(), win32.Rect{Right: c.Right, Bottom: headH})
	win32.SetWindowPos(m.foot.HWND(), win32.Rect{Top: c.Bottom - footH, Right: c.Right, Bottom: c.Bottom})
	content := win32.Rect{Top: headH, Right: c.Right, Bottom: max(c.Bottom-footH, headH)}
	win32.SetWindowPos(m.body.HWND(), content)
	if m.page.editor != nil {
		m.page.editor.layout(content)
	}
	m.headSt.place(pad, pad, width)
	m.footSt.place(pad, vpad, width)
	m.placeBody()
}

func (m *maintenance) placeBody() {
	s := m.w.theme.Scale
	pad, vpad := s.Px(pagePadding), s.Px(12)
	for range 2 { // the scroll bar takes width, which can make the content higher
		width := win32.ClientRect(m.body.HWND()).Width() - 2*pad
		m.body.SetScroll(vpad + m.bodySt.height(width) + vpad)
	}
	width := win32.ClientRect(m.body.HWND()).Width() - 2*pad
	m.bodySt.place(pad, vpad-m.body.ScrollOffset(), width)
}

func (m *maintenance) restyle(colors bool) {
	if colors { // the controls keep the colors they were made with: build the page again
		pal := m.w.theme.Palette
		m.head.SetBack(pal.Surface)
		m.body.SetBack(pal.Surface)
		m.foot.SetBack(pal.SurfaceAlt)
		if m.editor != nil {
			m.editor.restyle(true)
		}
		if m.page != nil {
			m.show(m.page)
		}
		return
	}
	for _, p := range []*widget.Panel{m.head, m.body, m.foot} {
		p.Restyle()
	}
	if m.editor != nil {
		m.editor.restyle(false)
	}
}

func (m *maintenance) askQuestion(q question) bool {
	b, _, err := win32.TaskDialog{Title: "TidySafe", Instruction: q.title, Content: q.text, Icon: win32.TD_WARNING_ICON,
		Buttons: []win32.TaskButton{{ID: 10, Text: q.yes}, {ID: 11, Text: q.no}}, Default: 11}.Show(m.w.hwnd)
	return err == nil && b == 10
}

// --- parts of a page ---

func (m *maintenance) onBody(id uint16, f func()) uint16 {
	m.bodyFns[id] = f
	return id
}

func (m *maintenance) newBodyID() uint16 { return uint16(idBody + len(m.bodyFns)) }

func (m *maintenance) facts(s *stack, facts []pcsetup.Fact) {
	for i, f := range facts {
		gap := int32(4)
		if i == 0 {
			gap = 0
		}
		name := s.text(f.Name, widget.TextBody, s.t.Palette.TextSecondary)
		name.fill, name.dip = false, 110
		s.add(gap, lineHeight, name, s.text(f.Value, widget.TextBody, s.t.Palette.Text))
	}
}

func (m *maintenance) bullets(s *stack, lines []string) (rows []*row) {
	for _, l := range lines {
		dot := s.text("•", widget.TextBody, s.t.Palette.TextSecondary)
		dot.fill, dot.dip = false, 10
		rows = append(rows, s.add(4, lineHeight, dot, s.text(l, widget.TextBody, s.t.Palette.Text)))
	}
	return rows
}

// expander adds a title that shows and hides the rows made by content.
func (m *maintenance) expander(s *stack, title string, content func() []*row, toggled func(open bool)) {
	id := m.newBodyID()
	e, err := widget.NewExpander(s.t, s.panel.HWND(), s.panel.Back(), uintptr(id))
	if err != nil {
		return
	}
	m.onBody(id, func() {})
	s.panel.Adopt(e.HWND())
	e.Set(title, false)
	s.add(14, widget.ButtonHeight, cell{fill: true, height: widget.ButtonHeight, place: func(r win32.Rect) {
		r.Right = min(r.Right, r.Left+e.Width())
		win32.SetWindowPos(e.HWND(), r)
	}})
	rows := content()
	for _, r := range rows {
		s.show(r, false)
	}
	e.OnToggle = func(open bool) {
		for _, r := range rows {
			s.show(r, open)
		}
		if toggled != nil {
			toggled(open)
		}
		m.placeBody()
		win32.RedrawAll(m.body.HWND())
	}
}

// copyButton is a cell with a button that copies text.
func (m *maintenance) copyButton(s *stack, text string, get func() string) cell {
	id := m.newBodyID()
	c := s.button(text, id)
	m.onBody(id, func() { m.copy(c.hwnd, get()) })
	return c
}

func (m *maintenance) copy(button win32.HWND, text string) {
	if win32.CopyText(m.w.hwnd, text) == nil {
		win32.SetText(button, "Copied")
		m.layout()
	}
}

// saveText saves the text of a page where the user wants it.
func (m *maintenance) saveText(button win32.HWND, text string) {
	path, ok, err := m.saveAs(m.w.hwnd, "Save as text", "TidySafe removed.txt")
	if err == nil && ok {
		err = os.WriteFile(path, []byte(strings.ReplaceAll(text, "\n", "\r\n")), 0o600)
	}
	switch {
	case err != nil:
		win32.TaskDialog{Title: "TidySafe", Instruction: "The text could not be saved", Content: err.Error(), Icon: win32.TD_WARNING_ICON,
			Buttons: []win32.TaskButton{{ID: win32.IDCANCEL, Text: "OK"}}}.Show(m.w.hwnd) //nolint:errcheck // nothing to do about it
	case ok:
		win32.SetText(button, "Saved")
		m.layout()
	}
}

// outputField is a cell with raw output: read only, monospaced, with its own scroll bars.
func (m *maintenance) outputField(s *stack) cell {
	h := s.panel.Edit(win32.ES_MULTILINE|win32.ES_READONLY|win32.ES_AUTOVSCROLL|win32.ES_AUTOHSCROLL|win32.WS_VSCROLL|win32.WS_HSCROLL, widget.TextMono, uintptr(idBody-2))
	win32.SetAccessibleName(h, "Details")
	win32.SendMessage(h, win32.EM_SETLIMITTEXT, 0, 0)
	win32.Subclass(h, func(_ win32.HWND, msg uint32, _, _ uintptr, def func() uintptr) uintptr {
		if msg == win32.WM_GETDLGCODE {
			return win32.DLGC_WANTARROWS // Tab, Enter and Esc belong to the window
		}
		return def()
	})
	return cell{hwnd: h, fill: true, height: 220}
}

// --- pcsetup.UI ---

// pageUI shows the pages; its methods are called from the goroutine of the run.
type pageUI struct{ m *maintenance }

// ask shows a page and waits for its answer. make gets the function that answers.
func ask[T any](ctx context.Context, m *maintenance, make func(answer func(T)) *page) (T, error) {
	c := newAnswer[T]()
	m.w.post(func() {
		var p *page
		p = make(func(v T) {
			if m.page == p {
				m.freeze()
				c.give(v)
			}
		})
		m.show(p)
		if !win32.IsForeground(m.w.hwnd) {
			win32.FlashUntilActive(m.w.hwnd)
		}
	})
	select {
	case v := <-c.ch:
		return v, nil
	case <-ctx.Done():
		var zero T
		return zero, pcsetup.ErrCancelled
	}
}

// answer takes the first answer of a page.
type answer[T any] struct {
	once sync.Once
	ch   chan T
}

func newAnswer[T any]() *answer[T] { return &answer[T]{ch: make(chan T, 1)} }

func (a *answer[T]) give(v T) { a.once.Do(func() { a.ch <- v }) }

type passwordAnswer struct {
	secret []byte
	ok     bool
}

// Password implements pcsetup.UI. The field is read once and overwritten (§20.3.1).
func (u pageUI) Password(ctx context.Context, p pcsetup.PasswordPage) ([]byte, error) {
	m := u.m
	a, err := ask(ctx, m, func(answer func(passwordAnswer)) *page {
		var field win32.HWND
		var bad *row
		var st *stack
		pg := &page{title: p.Title, text: p.Text, primary: 1}
		pg.build = func(s *stack) {
			st = s
			m.facts(s, p.Facts)
			if p.Problem != "" {
				s.note(12, widget.GlyphError, s.t.Palette.Error, "Error", p.Problem)
			}
			label := s.text(p.Label, widget.TextBody, s.t.Palette.TextSecondary)
			label.fill, label.dip, label.height = false, 110, lineHeight
			field = s.panel.Edit(win32.ES_PASSWORD|win32.ES_AUTOHSCROLL, widget.TextBody, uintptr(idBody-2))
			win32.SetAccessibleName(field, p.Label)
			s.add(12, widget.EditHeight, label, cell{hwnd: field, dip: 280, height: widget.EditHeight - 2})
			bad = s.note(8, widget.GlyphError, s.t.Palette.Error, "Error", "This text has a character that cannot be used. Type the password again.")
			s.show(bad, false)
			if p.Note != "" {
				s.para(12, p.Note, widget.TextSmall, s.t.Palette.TextSecondary)
			}
		}
		pg.focus = func() win32.HWND { return field }
		pg.cancel = func() { win32.OverwriteText(field); answer(passwordAnswer{}) }
		pg.buttons = []pageButton{{text: "Cancel", do: func() { pg.cancel() }}, {text: p.Button, do: func() {
			b, err := win32.ReadSecret(field)
			st.show(bad, err != nil)
			m.placeBody()
			if err != nil || len(b) == 0 {
				win32.SetFocus(field)
				return
			}
			answer(passwordAnswer{b, true})
		}}}
		return pg
	})
	if err != nil {
		return nil, err
	}
	if !a.ok {
		return nil, pcsetup.ErrCancelled
	}
	return a.secret, nil
}

// Form implements pcsetup.UI. A field says what is wrong while the user types; the button works when
// every value is right.
func (u pageUI) Form(ctx context.Context, p pcsetup.FormPage) (map[string]string, error) {
	m := u.m
	v, err := ask(ctx, m, func(answer func(map[string]string)) *page {
		type entry struct {
			def  pcsetup.FormField
			hwnd win32.HWND
			bad  *row
		}
		var fields []entry
		typed := map[string]string{} // kept when the page is built again after a change of the colors
		for _, d := range p.Fields {
			typed[d.ID] = d.Value
		}
		value := func(f entry) string { return strings.TrimSpace(typed[f.def.ID]) }
		pg := &page{title: p.Title, text: p.Text, primary: 1, guarded: p.Careful, cancel: func() { answer(nil) }}
		pg.buttons = []pageButton{{text: "Cancel", do: func() { answer(nil) }}, {text: p.Button, do: func() {
			out := map[string]string{}
			for _, f := range fields {
				out[f.def.ID] = value(f)
			}
			answer(out)
		}}}
		check := func(s *stack) {
			off := false
			for _, f := range fields {
				if f.def.Check == nil {
					continue
				}
				problem := f.def.Check(value(f))
				off = off || problem != ""
				if shown := value(f) != "" && problem != ""; f.bad != nil {
					if shown {
						win32.SetText(f.bad.cells[2].hwnd, problem)
					}
					win32.SetAccessibleDescription(f.hwnd, map[bool]string{true: problem}[shown])
					s.show(f.bad, shown)
				}
			}
			b := &pg.buttons[pg.primary]
			if b.off = off; b.hwnd != 0 {
				win32.Enable(b.hwnd, !off)
			}
		}
		pg.build = func(s *stack) {
			pal := s.t.Palette
			fields = nil
			m.blocks(s, p.Blocks)
			for i, d := range p.Fields {
				id := uint16(idBody + 50 + i)
				if d.Box {
					h := s.panel.Checkbox(d.Label, uintptr(id))
					win32.SetChecked(h, typed[d.ID] == "yes")
					m.onBody(id, func() { typed[d.ID] = map[bool]string{true: "yes"}[win32.Checked(h)] })
					s.add(16, widget.ButtonHeight, cell{hwnd: h, auto: true, pad: 28, style: widget.TextBody, height: widget.ButtonHeight}, cell{fill: true})
					fields = append(fields, entry{d, h, nil})
					continue
				}
				label := s.text(d.Label, widget.TextBody, pal.TextSecondary)
				label.fill, label.dip, label.height = false, 110, lineHeight
				h := s.panel.Edit(win32.ES_AUTOHSCROLL, widget.TextBody, uintptr(id))
				win32.SetAccessibleName(h, d.Label)
				win32.SetText(h, typed[d.ID])
				s.add([]int32{14, 6}[min(i, 1)], widget.EditHeight, label, cell{hwnd: h, dip: 320, height: widget.EditHeight - 2})
				if d.Hint != "" {
					s.add(4, 0, cell{dip: 110}, s.text(d.Hint, widget.TextSmall, pal.TextSecondary))
				}
				ic, _ := s.icon(widget.GlyphError, pal.Error, "Error")
				bad := s.add(4, lineHeight, cell{dip: 110}, ic, s.text(".", widget.TextBody, pal.Text))
				s.show(bad, false)
				fields = append(fields, entry{d, h, bad})
				m.editFns[id] = func() { typed[d.ID] = win32.Text(h); check(s); m.placeBody() }
			}
			if p.Note != "" {
				s.para(16, p.Note, widget.TextSmall, pal.TextSecondary)
			}
			check(s)
		}
		pg.focus = func() win32.HWND {
			for _, f := range fields {
				if !f.def.Box && f.def.Check != nil && f.def.Check(value(f)) != "" {
					return f.hwnd
				}
			}
			if p.Careful {
				return pg.buttons[0].hwnd
			}
			return pg.buttons[1].hwnd
		}
		return pg
	})
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, pcsetup.ErrCancelled
	}
	return v, nil
}

// Choose implements pcsetup.UI.
func (u pageUI) Choose(ctx context.Context, p pcsetup.ChoicePage) (int, error) {
	m := u.m
	return ask(ctx, m, func(answer func(int)) *page {
		pg := &page{title: p.Title, primary: p.Primary, guarded: p.Primary < 0, cancel: func() { answer(p.Cancel) }}
		if p.Cancel < 0 {
			pg.cancel = m.stop // ErrCancelled
		}
		pg.build = func(s *stack) { m.blocks(s, p.Blocks) }
		for i, b := range p.Buttons {
			pg.buttons = append(pg.buttons, pageButton{text: b, do: func() { answer(i) }})
		}
		if pg.guarded {
			pg.focus = func() win32.HWND { return pg.buttons[max(p.Cancel, 0)].hwnd }
		}
		return pg
	})
}

func (m *maintenance) blocks(s *stack, blocks []pcsetup.Block) {
	n, pal := 0, s.t.Palette
	for i, b := range blocks {
		gap := int32(10)
		if i == 0 {
			gap = 0
		}
		switch b.Kind {
		case pcsetup.BlockWarning:
			s.note(gap, widget.GlyphWarning, pal.Warning, "Warning", b.Text)
		case pcsetup.BlockStep:
			n++
			num := s.text(fmt.Sprintf("%d.", n), widget.TextBody, pal.TextSecondary)
			num.fill, num.dip = false, 16
			s.add(gap, lineHeight, num, s.text(b.Text, widget.TextBody, pal.Text))
		case pcsetup.BlockCode:
			s.add(4, widget.ButtonHeight, cell{dip: 16}, m.code(s, b.Text), m.copyButton(s, "Copy", func() string { return b.Text }))
		case pcsetup.BlockFact:
			if i > 0 && blocks[i-1].Kind == pcsetup.BlockFact {
				gap = 4
			}
			m.factRow(s, gap, b.Name, b.Text)
		case pcsetup.BlockBullet:
			m.bullets(s, []string{b.Text})
		case pcsetup.BlockMono:
			s.add(4, 0, cell{dip: 16}, s.text(b.Text, widget.TextMono, pal.Text))
		default:
			s.para(gap, b.Text, widget.TextBody, pal.Text)
		}
	}
}

func (m *maintenance) factRow(s *stack, gap int32, name, value string) {
	c := s.text(name, widget.TextBody, s.t.Palette.TextSecondary)
	c.fill, c.dip = false, 110
	s.add(gap, lineHeight, c, s.text(value, widget.TextBody, s.t.Palette.Text))
}

func (m *maintenance) code(s *stack, text string) cell {
	c := s.text(text, widget.TextMono, s.t.Palette.Text)
	c.fill, c.wrap, c.auto, c.pad, c.height = false, false, true, 8, lineHeight-2
	return c
}

// Overview implements pcsetup.UI. Enter does nothing until the user has moved to a button (C82).
func (u pageUI) Overview(ctx context.Context, p pcsetup.OverviewPage) error {
	m := u.m
	yes, err := ask(ctx, m, func(answer func(bool)) *page {
		pg := &page{title: p.Title, primary: 1, guarded: true, cancel: func() { answer(false) }}
		if p.Careful {
			pg.primary = -1
		}
		pg.buttons = []pageButton{{text: "Cancel", do: func() { answer(false) }}, {text: p.Button, do: func() { answer(true) }}}
		pg.build = func(s *stack) {
			pal := s.t.Palette
			m.facts(s, p.Facts)
			if p.Warning != "" {
				s.note(12, widget.GlyphWarning, pal.Warning, "Warning", p.Warning)
			}
			if len(p.New) > 0 {
				s.para(16, "What changes", widget.TextStrong, pal.Text)
				m.bullets(s, p.New)
			}
			for i, n := range p.Notes {
				s.note([]int32{14, 6}[min(i, 1)], widget.GlyphWarning, pal.Warning, "Warning", n)
			}
			if p.Text != "" {
				s.para(16, p.Text, widget.TextBody, pal.Text)
			}
			if len(p.Same) > 0 {
				m.expander(s, fmt.Sprintf("Already set up, only checked (%d)", len(p.Same)), func() []*row { return m.bullets(s, p.Same) }, nil)
			}
			if len(p.Names) > 0 {
				m.expander(s, "Names from your settings", func() []*row { return m.bullets(s, p.Names) }, nil)
			}
		}
		return pg
	})
	if err != nil {
		return err
	}
	if !yes {
		return pcsetup.ErrCancelled
	}
	return nil
}

// Result implements pcsetup.UI. After a run with steps the result stands below them, and the window is
// scrolled to it (C142).
func (u pageUI) Result(ctx context.Context, p pcsetup.ResultPage) (pcsetup.Action, error) {
	m := u.m
	return ask(ctx, m, func(answer func(pcsetup.Action)) *page {
		pg := &page{title: p.Title, cancel: func() { answer(pcsetup.ActionClose) }}
		heading, gap := func(*stack) {}, int32(0)
		if p.Track != nil {
			steps := newStepList(m, p.Track.Steps, p.Track.Groups)
			p.Track.Show(steps)
			var title win32.HWND
			pg.title, gap = p.Track.Title, 12
			pg.start = func() win32.HWND { return title }
			heading = func(s *stack) {
				steps.build(s)
				c := s.text(p.Title, widget.TextTitle, s.t.Palette.Text)
				title = c.hwnd
				s.add(28, 0, c)
			}
		}
		pg.build = func(s *stack) {
			pal := s.t.Palette
			g, color, name := widget.GlyphCheck, pal.Success, "Done"
			switch p.Kind {
			case pcsetup.ResultNotes:
				g, color, name = widget.GlyphWarning, pal.Warning, "Done, with notes"
			case pcsetup.ResultUnchanged:
				g, color, name = widget.GlyphInfo, pal.Neutral, "Nothing changed"
			case pcsetup.ResultIncomplete, pcsetup.ResultLost:
				g, color, name = widget.GlyphError, pal.Error, "Not complete"
			}
			heading(s)
			gap := gap // build may run again
			for _, t := range p.Done {
				s.note(gap, widget.GlyphCheck, pal.Success, "Done", t)
				gap = 8
			}
			for i, t := range p.Text {
				if i == 0 {
					s.note(gap, g, color, name, t)
					continue
				}
				s.add(8, 0, cell{dip: iconWidth - cellGap}, s.text(t, widget.TextBody, pal.Text))
			}
			for _, n := range p.Notes {
				s.note(12, widget.GlyphWarning, pal.Warning, "Warning", n)
			}
			if len(p.Kept) > 0 {
				s.para(20, "What stays", widget.TextStrong, pal.Text)
				m.bullets(s, p.Kept)
			}
			if len(p.Todo) > 0 {
				s.para(20, "What you can do yourself", widget.TextStrong, pal.Text)
				for i, t := range p.Todo {
					num := s.text(fmt.Sprintf("%d.", i+1), widget.TextBody, pal.TextSecondary)
					num.fill, num.dip = false, 20
					s.add(8, lineHeight, num, s.text(t, widget.TextBody, pal.Text))
				}
			}
		}
		if p.Save != "" {
			pg.left = &pageButton{text: "Save as text…", do: func() { m.saveText(pg.left.hwnd, p.Save) }}
		} else if p.Details != "" {
			pg.left = &pageButton{text: "Copy details", do: func() { m.copy(pg.left.hwnd, p.Details) }}
		}
		last := pageButton{text: cmp.Or(p.Close, "Close"), do: func() { answer(pcsetup.ActionClose) }}
		if p.Again != "" {
			pg.buttons = []pageButton{last, {text: p.Again, do: func() { answer(pcsetup.ActionAgain) }}}
		} else if p.Open {
			pg.buttons = []pageButton{last, {text: "Open TidySafe", do: func() { answer(pcsetup.ActionOpen) }}}
		} else {
			pg.buttons = []pageButton{last}
		}
		pg.primary = len(pg.buttons) - 1
		return pg
	})
}

// --- progress ---

type stepState int

const (
	stepOpen stepState = iota
	stepRunning
	stepDone
	stepWarned
	stepFailed
	stepSkipped
)

var (
	glyphRunning = widget.Glyph{Code: 0xE91F, Fallback: "●"}
	glyphOpen    = widget.Glyph{Code: 0xEA3A, Fallback: "○"}
	glyphSkipped = widget.Glyph{Code: 0xE738, Fallback: "–"}
)

// stepList is a list of steps, on a progress page (C136) or a result page (C140). It implements
// pcsetup.Progress on the window's thread.
type stepList struct {
	m      *maintenance
	steps  []*progressStep
	groups map[string]string
	now    func() time.Time
}

func newStepList(m *maintenance, steps []pcsetup.InstallStep, groups map[string]string) *stepList {
	l := &stepList{m: m, groups: groups, now: time.Now}
	for _, s := range steps {
		l.steps = append(l.steps, &progressStep{def: s})
	}
	return l
}

// progress is a progress page; its fields belong to the window's thread, its methods do not.
type progress struct {
	*stepList
	page  *page
	def   pcsetup.ProgressPage
	field win32.HWND // the details, when open
	shown int        // length of the details shown
}

type progressStep struct {
	def      pcsetup.InstallStep
	state    stepState
	text     string // the last "ok" or "info"
	warnings []string
	begun    time.Time

	icon *widget.Icon
	note win32.HWND
}

// Progress implements pcsetup.UI.
func (u pageUI) Progress(def pcsetup.ProgressPage) pcsetup.Progress {
	pr := &progress{stepList: newStepList(u.m, def.Steps, def.Groups), def: def}
	u.m.w.post(func() {
		pr.page = &page{title: def.Title, primary: -1, guarded: true, busy: def.Stop != nil, tick: pr.tick, build: pr.build, cancel: pr.stop}
		if def.Stop == nil {
			pr.page.cancel = nil // closing the window ends the run
		} else {
			pr.page.buttons = []pageButton{{text: "Stop…", do: pr.stop}}
		}
		u.m.show(pr.page)
	})
	return pr
}

// build adds the rows of the steps.
func (l *stepList) build(s *stack) {
	for i, st := range l.steps {
		gap := int32(8)
		if i == 0 {
			gap = 0
		}
		if g := l.groups[st.def.ID]; g != "" {
			s.para(2*gap, g, widget.TextStrong, s.t.Palette.Text)
			gap = 6
		}
		var ic cell
		ic, st.icon = s.icon(glyphOpen, s.t.Palette.TextSecondary, "Open")
		title := s.text(st.def.Title, widget.TextBody, s.t.Palette.Text)
		title.weight = 1
		note := s.text("", widget.TextBody, s.t.Palette.TextSecondary)
		note.weight = 1
		st.note = note.hwnd
		s.add(gap, lineHeight, ic, title, note)
		l.draw(st)
	}
}

func (p *progress) build(s *stack) {
	p.stepList.build(s)
	p.field, p.shown = 0, 0
	if p.def.Details == nil {
		return
	}
	var field win32.HWND
	p.m.expander(s, "Details", func() []*row {
		c := p.m.outputField(s)
		field = c.hwnd
		return []*row{s.add(6, 0, c), s.add(8, widget.ButtonHeight, cell{fill: true}, p.m.copyButton(s, "Copy", p.def.Details))}
	}, func(open bool) {
		p.field, p.shown = 0, 0
		if open {
			p.field = field
			p.refresh()
		}
	})
}

// refresh shows the newest output, unless the user is reading in the field.
func (p *progress) refresh() {
	if p.field == 0 || (p.shown > 0 && win32.Focus() == p.field) {
		return
	}
	t := p.def.Details()
	if len(t) == p.shown {
		return
	}
	p.shown = len(t)
	win32.SetText(p.field, strings.ReplaceAll(t, "\n", "\r\n"))
	end := uintptr(len(t) * 2)
	win32.SendMessage(p.field, win32.EM_SETSEL, end, end)
	win32.SendMessage(p.field, win32.EM_SCROLLCARET, 0, 0)
}

func (s *progressStep) look(pal widget.Palette) (g widget.Glyph, c widget.Color, word string) {
	switch s.state {
	case stepRunning:
		return glyphRunning, pal.AccentText, "Running"
	case stepDone:
		return widget.GlyphCheck, pal.Success, "Done"
	case stepWarned:
		return widget.GlyphWarning, pal.Warning, "Warning"
	case stepFailed:
		return widget.GlyphError, pal.Error, "Failed"
	case stepSkipped:
		return glyphSkipped, pal.TextSecondary, "Not needed"
	}
	return glyphOpen, pal.TextSecondary, "Open"
}

// line is the text beside a step.
func (s *progressStep) line(now time.Time) string {
	switch s.state {
	case stepSkipped:
		return "not needed"
	case stepFailed:
		return "failed"
	case stepOpen:
		return ""
	}
	if len(s.warnings) > 0 {
		return strings.Join(s.warnings, "\n")
	}
	if d := now.Sub(s.begun); s.state == stepRunning && d >= 10*time.Second {
		t := fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
		if s.text != "" {
			t = s.text + ", " + t
		}
		return t
	}
	return s.text
}

func (l *stepList) draw(s *progressStep) {
	if s.icon != nil {
		g, c, word := s.look(l.m.w.theme.Palette)
		s.icon.Set(g, c, widget.NoCircle, word)
	}
	if t := s.line(l.now()); s.note != 0 && win32.Text(s.note) != t {
		win32.SetText(s.note, t)
	}
}

func (p *progress) tick() {
	for _, s := range p.steps {
		if s.state == stepRunning {
			p.draw(s)
		}
	}
	p.refresh()
	p.m.placeBody()
}

// do changes the page on the window's thread, if it is still shown.
func (p *progress) do(f func()) {
	p.m.w.post(func() {
		if p.m.page != p.page {
			return
		}
		f()
		p.refresh()
		p.m.placeBody()
	})
}

func (l *stepList) running() *progressStep {
	for _, s := range l.steps {
		if s.state == stepRunning {
			return s
		}
	}
	return nil
}

// finish ends the running step.
func (l *stepList) finish(state stepState) {
	s := l.running()
	if s == nil {
		return
	}
	if state == stepDone && len(s.warnings) > 0 {
		state = stepWarned
	}
	s.state = state
	l.draw(s)
}

// skipUntil marks open steps before the step with id as not needed; "" means all.
func (l *stepList) skipUntil(id string) {
	for _, s := range l.steps {
		if s.def.ID == id {
			return
		}
		if s.state == stepOpen {
			s.state = stepSkipped
			l.draw(s)
		}
	}
}

func (l *stepList) text(f func(s *progressStep)) {
	if s := l.running(); s != nil {
		f(s)
		l.draw(s)
	}
}

func (l *stepList) Begin(id string) {
	l.finish(stepDone)
	l.skipUntil(id)
	for _, s := range l.steps {
		if s.def.ID == id {
			s.state, s.begun, s.text, s.warnings = stepRunning, l.now(), "", nil
			l.draw(s)
		}
	}
}

func (l *stepList) OK(t string)   { l.text(func(s *progressStep) { s.text = t }) }
func (l *stepList) Info(t string) { l.text(func(s *progressStep) { s.text = t }) }
func (l *stepList) Warn(t string) {
	l.text(func(s *progressStep) { s.warnings = append(s.warnings, t) })
}
func (l *stepList) End()  { l.finish(stepDone) }
func (l *stepList) Fail() { l.finish(stepFailed) }
func (l *stepList) Done() { l.finish(stepDone); l.skipUntil("") }

// Begin implements pcsetup.Progress. The step comes into view, unless the user reads the details.
func (p *progress) Begin(id string) {
	p.do(func() { p.stepList.Begin(id) })
	p.do(func() { // after the rows got their places
		if s := p.running(); s != nil && s.note != 0 && p.field == 0 {
			p.m.reveal(s.note)
		}
	})
}

// The other methods of pcsetup.Progress.
func (p *progress) OK(t string)   { p.do(func() { p.stepList.OK(t) }) }
func (p *progress) Info(t string) { p.do(func() { p.stepList.Info(t) }) }
func (p *progress) Warn(t string) { p.do(func() { p.stepList.Warn(t) }) }
func (p *progress) End()          { p.do(p.stepList.End) }
func (p *progress) Fail()         { p.do(p.stepList.Fail) }
func (p *progress) Done()         { p.do(p.stepList.Done) }

func (p *progress) stop() {
	if !p.m.confirm(question{cmp.Or(p.def.StopTitle, "Stop the installation?"), p.def.StopText, "Stop", "Continue"}) || p.m.page != p.page {
		return
	}
	p.m.freeze()
	p.def.Stop()
}
