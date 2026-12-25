package pcgui

import (
	"runtime"
	"sync"

	"golang.org/x/sys/windows"

	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
)

const (
	msgPosted  = win32.WM_APP + 1 // functions of other goroutines wait in window.posted
	appIconID  = 1                // winres.json
	frameStyle = win32.WS_OVERLAPPEDWINDOW | win32.WS_CLIPCHILDREN
	frameEx    = win32.WS_EX_CONTROLPARENT
)

// window is a top-level window with the theme at its scale. Its hooks run on the window's thread.
type window struct {
	hwnd       win32.HWND
	theme      *widget.Theme
	minW, minH int32 // client size in DIPs
	onLayout   func()
	// onRestyle is called after the scale or the colors changed; colors tells which.
	onRestyle func(colors bool)
	onClose   func()
	onMessage func(msg uint32, wparam, lparam uintptr) (uintptr, bool)
	onDestroy func()

	mu     sync.Mutex
	posted []func()
	gone   bool
}

// The registry of windows: a window procedure finds its Go object here. Only the window thread uses it.
var (
	handlers = map[win32.HWND]*window{}
	classes  = map[string]bool{}
	procPtr  uintptr
)

func windowProc(hwnd win32.HWND, msg uint32, wparam, lparam uintptr) uintptr {
	if w := handlers[hwnd]; w != nil {
		return w.message(msg, wparam, lparam)
	}
	return win32.DefWindowProc(hwnd, msg, wparam, lparam)
}

func registerClass(class string, dpi uint32) error {
	if classes[class] {
		return nil
	}
	if procPtr == 0 {
		procPtr = windows.NewCallback(windowProc)
	}
	wc := win32.WndClassEx{WndProc: procPtr, ClassName: win32.UTF16(class), Instance: win32.ModuleHandle(),
		Cursor: win32.ArrowCursor(), Background: win32.SysColorBrush(win32.COLOR_WINDOW),
		Icon:   win32.LoadIcon(appIconID, win32.SystemMetric(win32.SM_CXICON, dpi)),
		IconSm: win32.LoadIcon(appIconID, win32.SystemMetric(win32.SM_CXSMICON, dpi))}
	if err := win32.RegisterClass(&wc); err != nil {
		return err
	}
	classes[class] = true
	return nil
}

// initThread prepares the calling thread for windows; the caller has locked it.
func initThread() error {
	if err := win32.InitCommonControls(); err != nil {
		return err
	}
	if err := win32.InitCOM(); err != nil {
		return err
	}
	return win32.LoadRichEdit()
}

// newWindow creates a hidden window with a client area of width×height DIPs, centered on the monitor
// with the cursor, less on a small screen.
func newWindow(class, title string, width, height, minW, minH int32) (*window, error) {
	work, dpi := win32.CursorMonitor()
	if err := registerClass(class, dpi); err != nil {
		return nil, err
	}
	s := widget.Scale(dpi)
	frame := win32.WindowRectForClient(win32.Rect{Right: s.Px(width), Bottom: s.Px(height)}, frameStyle, frameEx, dpi)
	fw, fh := min(frame.Width(), work.Width()), min(frame.Height(), work.Height())
	x, y := work.Left+(work.Width()-fw)/2, work.Top+(work.Height()-fh)/2
	hwnd, err := win32.CreateWindow(frameEx, class, title, frameStyle, x, y, fw, fh, 0, 0)
	if err != nil {
		return nil, err
	}
	w := &window{hwnd: hwnd, minW: minW, minH: minH}
	s = widget.Scale(win32.DpiForWindow(hwnd))
	fonts, err := widget.NewFonts(s)
	if err != nil {
		win32.DestroyWindow(hwnd)
		return nil, err
	}
	w.theme = &widget.Theme{Palette: widget.CurrentPalette(), Fonts: fonts, Scale: s}
	handlers[hwnd] = w
	w.frame()
	return w, nil
}

func (w *window) frame() { widget.ApplyFrame(w.hwnd, w.theme.Palette, win32.HighContrastOn()) }

func (w *window) show() {
	win32.ShowWindow(w.hwnd, win32.SW_SHOWNORMAL)
	win32.SetForeground(w.hwnd)
}

// post runs f on the window's thread; it may be called from any goroutine. After the window is gone,
// f is dropped.
func (w *window) post(f func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gone {
		return
	}
	w.posted = append(w.posted, f)
	if len(w.posted) == 1 {
		win32.PostMessage(w.hwnd, msgPosted, 0, 0) //nolint:errcheck // the window is there
	}
}

func (w *window) runPosted() {
	w.mu.Lock()
	fs := w.posted
	w.posted = nil
	w.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

func (w *window) destroy() { win32.DestroyWindow(w.hwnd) }

func (w *window) message(msg uint32, wparam, lparam uintptr) uintptr {
	if w.onMessage != nil {
		if r, ok := w.onMessage(msg, wparam, lparam); ok {
			return r
		}
	}
	switch msg {
	case msgPosted:
		w.runPosted()
		return 0
	case win32.WM_GETMINMAXINFO:
		s := widget.Scale(win32.DpiForWindow(w.hwnd))
		r := win32.WindowRectForClient(win32.Rect{Right: s.Px(w.minW), Bottom: s.Px(w.minH)}, frameStyle, frameEx, uint32(s))
		info := win32.MinMaxInfoParam(lparam)
		info.MinTrackSize = win32.Point{X: r.Width(), Y: r.Height()}
		if w.minW == 0 { // tests: also larger than the screen, which Windows does not allow by itself
			info.MaxTrackSize = win32.Point{X: 20000, Y: 20000}
		}
		return 0
	case win32.WM_SIZE:
		w.layout()
		return 0
	case win32.WM_DPICHANGED:
		w.setScale(widget.Scale(win32.HiWord(wparam)))
		win32.SetWindowPos(w.hwnd, *win32.RectParam(lparam))
		w.layout()
		return 0
	case win32.WM_SETTINGCHANGE, win32.WM_SYSCOLORCHANGE:
		if p := widget.CurrentPalette(); p != w.theme.Palette {
			w.theme.Palette = p
			w.frame()
			if w.onRestyle != nil {
				w.onRestyle(true)
			}
			w.layout()
		}
	case win32.WM_CLOSE:
		if w.onClose != nil {
			w.onClose()
			return 0
		}
	case win32.WM_DESTROY:
		w.mu.Lock()
		w.gone, w.posted = true, nil
		w.mu.Unlock()
		if w.onDestroy != nil {
			w.onDestroy()
		}
		w.theme.Fonts.Close()
		delete(handlers, w.hwnd)
		return 0
	}
	return win32.DefWindowProc(w.hwnd, msg, wparam, lparam)
}

func (w *window) layout() {
	if w.onLayout != nil {
		w.onLayout()
	}
}

// setScale gives the window fonts at scale s; the caller lays it out.
func (w *window) setScale(s widget.Scale) {
	fonts, err := widget.NewFonts(s)
	if err != nil {
		return
	}
	old := w.theme.Fonts
	w.theme.Fonts, w.theme.Scale = fonts, s
	if w.onRestyle != nil {
		w.onRestyle(false)
	}
	old.Close()
}

// loop handles the thread's messages until end is true after one of them. pre sees each message first.
func loop(pre func(m *win32.Msg) bool, end func() bool) error {
	var m win32.Msg
	for !end() {
		ok, err := win32.GetMessage(&m)
		if err != nil || !ok {
			return err
		}
		if pre != nil && pre(&m) {
			continue
		}
		top := win32.TopWindow(m.Hwnd)
		if handlers[top] != nil && win32.IsDialogMessage(top, &m) {
			continue
		}
		win32.TranslateAndDispatch(&m)
	}
	return nil
}

// onThread runs f on a thread of its own that may create windows.
func onThread(f func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initThread(); err != nil {
		return err
	}
	return f()
}
