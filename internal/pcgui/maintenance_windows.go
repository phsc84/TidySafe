package pcgui

import (
	"context"
	"errors"
	"time"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
	"golang.org/x/sys/windows"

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
	// unsaved asks what to do with the changes of the editor when it closes; tests replace it.
	unsaved func(title string) unsavedAnswer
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
	m.confirm, m.unsaved, m.saveAs = m.askQuestion, m.askUnsaved, win32.SaveDialog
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

// keyRepeat is the bit of WM_KEYDOWN that says that the key was down already.
const keyRepeat = 1 << 30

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
			if m.page.editor == nil && msg.LParam&keyRepeat != 0 {
				return true // held down since the page before: it does not answer this one (C262)
			}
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

// unsavedAnswer is what the user wants to do with unsaved changes.
type unsavedAnswer int

const (
	keepEditing unsavedAnswer = iota
	saveFirst
	dontSave
)

// askUnsaved asks before the editor closes with changes; saving is the default.
func (m *maintenance) askUnsaved(title string) unsavedAnswer {
	const save, dont = 10, 11
	b, _, err := win32.TaskDialog{Title: "TidySafe", Instruction: title, Content: "What you changed is not saved yet.", Icon: win32.TD_WARNING_ICON,
		Buttons: []win32.TaskButton{{ID: save, Text: "&Save"}, {ID: dont, Text: "Do&n't save"}, {ID: win32.IDCANCEL, Text: "Cancel"}}, Default: save}.Show(m.w.hwnd)
	switch {
	case err == nil && b == save:
		return saveFirst
	case err == nil && b == dont:
		return dontSave
	}
	return keepEditing
}

// --- parts of a page ---

func (m *maintenance) onBody(id uint16, f func()) uint16 {
	m.bodyFns[id] = f
	return id
}

func (m *maintenance) newBodyID() uint16 { return uint16(idBody + len(m.bodyFns)) }
