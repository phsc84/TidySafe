package pcgui

import (
	"fmt"
	"runtime/debug"
	"sync"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
	"golang.org/x/sys/windows"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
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
	// first is the page the window being created begins with, the Dashboard if empty.
	first wire.Target
}

// NewWindow returns the window, still closed.
func NewWindow(opt Options) *Window { return &Window{opt: opt} }

// Open shows the window on the page it was on, else a new one on the Dashboard; with
// dashboard it goes there in any case (§20.4.6). It returns at once.
func (w *Window) Open(dashboard bool) {
	to := wire.Target{}
	if dashboard {
		to.Page = wire.PageDashboard
	}
	w.openAt(to)
}

// OpenPCSettings shows the window on the settings of this PC (C241).
func (w *Window) OpenPCSettings() { w.openAt(wire.Target{Page: view.PagePC}) }

func (w *Window) openAt(to wire.Target) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if n := w.open; n != nil {
		n.w.post(func() {
			n.toFront()
			n.s.openAt(to)
		})
		return
	}
	if to.Page != "" {
		w.first = to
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
		w.open, w.busy, w.first = nil, false, wire.Target{}
		w.mu.Unlock()
	}()
	err := onThread(func() error {
		n, err := newNative(w.opt)
		if err != nil {
			return err
		}
		defer n.s.close()
		w.mu.Lock()
		first := w.first
		w.open, w.busy = n, false
		w.mu.Unlock()
		n.s.start(first)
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
	cut       map[string]bool // fields of the page that had no room for all of the input, by ID (C224)
	scrolls   bool            // the page is higher than the window
	overlay   *overlay
	rendering bool          // renderNow runs: what changes the page covers it first
	cover     *widget.Cover // the page as it was, until the new one is complete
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
	n := &native{w: w, scroll: map[string]int32{}, cut: map[string]bool{}, navHover: -1}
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

func (n *native) pickFolder(title, start string) (string, bool) {
	n.s.open = true
	defer func() { n.s.open = false }()
	path, ok, err := win32.PickFolder(n.w.hwnd, title, start)
	if err != nil {
		n.s.opt.Log.Error("window: folder picker", "error", err.Error())
	}
	return path, ok
}

func (n *native) downloads() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Downloads, 0)
}

func (n *native) openFolder(path string) error { return win32.ShowInFolder(path) }

func (n *native) focus(field string) { n.want = field }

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
