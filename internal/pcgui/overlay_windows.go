package pcgui

import (
	"strings"

	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
)

// overlay is a calendar or a list below a field. It is a child of the window in front of the page, so
// the window stays the active one.
type overlay struct {
	n     *native
	panel *widget.Panel
	ctl   win32.HWND
	field *input
	all   []string // the suggestions, nil for a calendar
}

// showOverlay opens what build makes below the field, above it if there is no room. build returns the
// control and its size.
func (n *native) showOverlay(f *input, build func(p *widget.Panel) (h win32.HWND, width, height int32)) *overlay {
	n.closeOverlay()
	pal := n.w.theme.Palette
	p, err := widget.NewPanel(n.w.theme, n.w.hwnd, 0, widget.PanelStyle{Back: pal.Lines})
	if err != nil {
		return nil
	}
	o := &overlay{n: n, panel: p, field: f}
	var w, h int32
	if o.ctl, w, h = build(p); o.ctl == 0 {
		p.Destroy()
		return nil
	}
	fr := win32.WindowRect(f.hwnd)
	at := win32.ScreenToClient(n.w.hwnd, win32.Point{X: fr.Left, Y: fr.Bottom})
	client := win32.ClientRect(n.w.hwnd)
	at.X = max(min(at.X, client.Right-w-2), 0)
	if at.Y+h+2 > client.Bottom {
		at.Y = max(at.Y-fr.Height()-h-2, 0)
	}
	win32.SetWindowPos(p.HWND(), win32.Rect{Left: at.X, Top: at.Y, Right: at.X + w + 2, Bottom: at.Y + h + 2})
	win32.SetWindowPos(o.ctl, win32.Rect{Left: 1, Top: 1, Right: w + 1, Bottom: h + 1})
	win32.BringToTop(p.HWND())
	n.overlay = o
	n.s.open = true
	return o
}

func (n *native) closeOverlay() {
	o := n.overlay
	if o == nil {
		return
	}
	n.overlay, n.s.open = nil, false
	inside := o.has(win32.Focus())
	o.panel.Destroy()
	if inside && win32.IsWindow(o.field.hwnd) {
		win32.SetFocus(o.field.hwnd)
	}
}

func (o *overlay) has(h win32.HWND) bool {
	for ; h != 0; h = win32.Parent(h) {
		if h == o.panel.HWND() || h == o.field.hwnd {
			return true
		}
		if h == o.n.w.hwnd {
			return false
		}
	}
	return false
}

// key handles Esc and Enter while it is open.
func (o *overlay) key(m *win32.Msg) bool {
	switch m.WParam {
	case win32.VK_ESCAPE:
		o.n.closeOverlay()
		return true
	case win32.VK_RETURN:
		switch {
		case win32.Focus() != o.ctl:
		case o.all != nil:
			o.pick()
			return true
		default:
			o.choose(win32.CalendarDay(o.ctl))
			return true
		}
	case win32.VK_DOWN:
		if o.all != nil && win32.Focus() == o.field.hwnd {
			win32.SetFocus(o.ctl)
			win32.SendMessage(o.ctl, win32.LB_SETCURSEL, 0, 0)
			return true
		}
	case win32.VK_UP:
		if o.all != nil && win32.Focus() == o.ctl && int32(win32.SendMessage(o.ctl, win32.LB_GETCURSEL, 0, 0)) <= 0 {
			win32.SetFocus(o.field.hwnd)
			return true
		}
	}
	return false
}

// pick takes over the selected suggestion.
func (o *overlay) pick() {
	if s := win32.ListBoxText(o.ctl, int(int32(win32.SendMessage(o.ctl, win32.LB_GETCURSEL, 0, 0)))); s != "" {
		o.choose(s)
	}
}

// choose puts a value into the field.
func (o *overlay) choose(value string) {
	f := o.field
	o.n.closeOverlay()
	was := o.n.filling
	o.n.filling = true
	win32.SetText(f.hwnd, value)
	o.n.filling = was
	win32.SetSelection(f.hwnd, len(value), len(value))
	f.changed(true)
}

// calendar opens the calendar of a date field.
func (n *native) calendar(f *input) {
	if n.overlay != nil {
		n.closeOverlay()
		return
	}
	o := n.showOverlay(f, func(p *widget.Panel) (win32.HWND, int32, int32) {
		h, r, err := win32.NewCalendar(p.HWND(), win32.Text(f.hwnd), n.w.theme.Fonts.Get(widget.TextBody))
		if err != nil {
			return 0, 0, 0
		}
		p.OnNotify = func(hdr *win32.NMHdr) uintptr {
			if win32.CalendarChosen(hdr) {
				n.w.post(func() {
					if n.overlay != nil && n.overlay.panel == p {
						n.overlay.choose(win32.CalendarDay(h))
					}
				})
			}
			return 0
		}
		return h, r.Width(), r.Height()
	})
	if o != nil {
		win32.SetFocus(o.ctl)
	}
}

// maxSuggestions are visible at once.
const maxSuggestions = 8

// matching are the suggestions with text in them, those that begin with it first.
func matching(all []string, text string) []string {
	text = strings.ToLower(strings.TrimSpace(text))
	var first, then []string
	for _, s := range all {
		switch l := strings.ToLower(s); {
		case strings.HasPrefix(l, text):
			first = append(first, s)
		case strings.Contains(l, text):
			then = append(then, s)
		}
	}
	return append(first, then...)
}

// suggest shows the list below a field while the user types.
func (n *native) suggest(f *input) {
	if f.v.Kind != view.Suggest || n.filling {
		return
	}
	text := win32.Text(f.hwnd)
	list := matching(f.v.Suggest, text)
	if len(list) == 0 || text == "" || len(list) == 1 && list[0] == text {
		if n.overlay != nil && n.overlay.field == f {
			n.closeOverlay()
		}
		return
	}
	n.suggestions(f, list)
}

// allSuggestions opens the whole list, or closes it.
func (n *native) allSuggestions(f *input) {
	if n.overlay != nil {
		n.closeOverlay()
		return
	}
	if len(f.v.Suggest) == 0 {
		return
	}
	n.suggestions(f, f.v.Suggest)
	win32.SetFocus(n.overlay.ctl)
	win32.SendMessage(n.overlay.ctl, win32.LB_SETCURSEL, 0, 0)
}

func (n *native) suggestions(f *input, list []string) {
	row := n.w.theme.Scale.Px(22)
	height := func() int32 { return row * int32(min(len(list), maxSuggestions)) }
	if o := n.overlay; o != nil && o.field == f && o.all != nil && int32(len(o.all)) >= 1 {
		if min(len(o.all), maxSuggestions) == min(len(list), maxSuggestions) { // the same size: no flicker
			o.all = list
			win32.ListBoxSet(o.ctl, list)
			return
		}
	}
	o := n.showOverlay(f, func(p *widget.Panel) (win32.HWND, int32, int32) {
		h := p.List(1)
		win32.SetAccessibleName(h, "Suggestions for "+f.v.Label)
		win32.SendMessage(h, win32.LB_SETITEMHEIGHT, 0, uintptr(row))
		win32.ListBoxSet(h, list)
		return h, win32.WindowRect(f.hwnd).Width() - 2, height()
	})
	if o != nil {
		o.all = list
	}
}
