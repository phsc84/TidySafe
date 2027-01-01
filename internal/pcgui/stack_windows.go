package pcgui

import (
	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
)

// Sizes in DIPs.
const (
	lineHeight = 20
	cellGap    = 8
	iconWidth  = 24
)

// stack lays out controls from top to bottom in rows of cells. Text is measured at the width it gets,
// so a row grows with its text and follows the width of the window and the scale.
type stack struct {
	t     *widget.Theme
	panel *widget.Panel
	rows  []*row
	// moving, when set, is called before the first control moves.
	moving func()
}

// row is a line of cells at least min DIPs high, with a gap above it.
type row struct {
	cells    []cell
	min, gap int32
	hidden   bool
}

// cell is a control in a row: of a width in DIPs, as wide as its text (auto), or filling what the
// others leave.
type cell struct {
	hwnd win32.HWND
	// text cells show the control's text in style; wrap lets it break into lines.
	style widget.TextStyle
	wrap  bool
	auto  bool
	pad   int32 // added to auto
	raw   bool  // auto: & is a character of the text
	// optional: without a text the cell takes no room, and neither does the gap beside it.
	optional bool
	dip      int32
	fill     bool
	weight   int32
	// height of a control lower than its row, in DIPs; top puts it at the row's top instead of its middle.
	height int32
	top    bool
	// size, when set, is the height in pixels the cell needs at a width.
	size func(width int32) int32
	// place, when set, places the cell instead of moving hwnd.
	place func(r win32.Rect)
}

func newStack(t *widget.Theme, p *widget.Panel) *stack { return &stack{t: t, panel: p} }

// add adds a row with gap DIPs above it.
func (s *stack) add(gap, min int32, cells ...cell) *row {
	r := &row{cells: cells, min: min, gap: gap}
	s.rows = append(s.rows, r)
	return r
}

// text is a cell of text that wraps.
func (s *stack) text(text string, style widget.TextStyle, color widget.Color) cell {
	return cell{hwnd: s.panel.Paragraph(text, style, color), style: style, wrap: true, fill: true}
}

// para adds a paragraph.
func (s *stack) para(gap int32, text string, style widget.TextStyle, color widget.Color) *row {
	return s.add(gap, 0, s.text(text, style, color))
}

// icon is a cell with a small glyph at the first line; name is what screen readers say.
func (s *stack) icon(g widget.Glyph, color widget.Color, name string) (cell, *widget.Icon) {
	i, err := widget.NewIcon(s.t, s.panel.HWND(), s.panel.Back(), widget.TextIconSmall)
	if err != nil {
		return cell{dip: iconWidth - cellGap}, nil
	}
	s.panel.Adopt(i.HWND())
	i.Set(g, color, widget.NoCircle, name)
	return cell{hwnd: i.HWND(), dip: iconWidth - cellGap, height: lineHeight, top: true}, i
}

// note adds a paragraph with a glyph in front of it.
func (s *stack) note(gap int32, g widget.Glyph, color widget.Color, name, text string) *row {
	i, _ := s.icon(g, color, name)
	return s.add(gap, lineHeight, i, s.text(text, widget.TextBody, s.t.Palette.Text))
}

// button is a cell with a push button as wide as its text.
func (s *stack) button(text string, id uint16) cell {
	return cell{hwnd: s.panel.Button(text, uintptr(id)), auto: true, pad: 28, style: widget.TextBody, height: widget.ButtonHeight}
}

// leftOut: the cell takes no room now.
func (c cell) leftOut() bool { return c.optional && win32.Text(c.hwnd) == "" }

// show shows or hides a row.
func (s *stack) show(r *row, shown bool) {
	if r == nil || r.hidden == !shown {
		return
	}
	r.hidden = !shown
	for _, c := range r.cells {
		if c.hwnd != 0 {
			setShown(c.hwnd, shown)
		}
	}
}

func (s *stack) widths(width int32, cells []cell) []int32 {
	sc := s.t.Scale
	out := make([]int32, len(cells))
	used, fills := sc.Px(cellGap)*int32(max(len(cells)-1, 0)), int32(0)
	for i, c := range cells {
		switch {
		case c.leftOut():
			used -= sc.Px(cellGap)
			continue
		case c.fill:
			fills += max(c.weight, 1)
			continue
		case c.auto:
			text := win32.Text(c.hwnd)
			if !c.raw && win32.Class(c.hwnd) == "Button" {
				text = plainText(text)
			}
			w, _ := s.t.Fonts.Measure(text, c.style)
			out[i] = w + sc.Px(c.pad)
		default:
			out[i] = sc.Px(c.dip)
		}
		used += out[i]
	}
	if fills > 0 {
		free := max(width-used, 0)
		for i, c := range cells {
			if c.fill {
				out[i] = free * max(c.weight, 1) / fills
			}
		}
	}
	return out
}

func (s *stack) heightOf(r *row, widths []int32) int32 {
	sc := s.t.Scale
	h := sc.Px(r.min)
	for i, c := range r.cells {
		h = max(h, sc.Px(c.height))
		switch {
		case c.size != nil:
			h = max(h, c.size(widths[i]))
		case c.wrap:
			if text := win32.Text(c.hwnd); text != "" {
				h = max(h, s.t.Fonts.MeasureWrapped(text, c.style, max(widths[i], sc.Px(40))))
			}
		}
	}
	return h
}

// height is the height in pixels the rows need at width.
func (s *stack) height(width int32) int32 {
	h := int32(0)
	for _, r := range s.rows {
		if !r.hidden {
			h += s.t.Scale.Px(r.gap) + s.heightOf(r, s.widths(width, r.cells))
		}
	}
	return h
}

// place lays the rows out from (left, top) at width and returns the height. When a control was not there
// yet, the panel is painted anew: Windows copies the old pixels of a control that moves, and while the rows
// move one after the other they overlap, so parts of a neighbor would stay on the screen. After scrolling
// they are there already, because the panel moves its content as a whole (C233).
func (s *stack) place(left, top, width int32) int32 {
	sc, y := s.t.Scale, top
	moved := false
	origin := win32.ClientToScreen(s.panel.HWND(), win32.Point{})
	for _, r := range s.rows {
		if r.hidden {
			continue
		}
		y += sc.Px(r.gap)
		ws := s.widths(width, r.cells)
		h, x := s.heightOf(r, ws), left
		for i, c := range r.cells {
			cr := win32.Rect{Left: x, Top: y, Right: x + ws[i], Bottom: y + h}
			if c.height > 0 {
				ch := sc.Px(c.height)
				if !c.top {
					cr.Top += (h - ch) / 2
				}
				cr.Bottom = cr.Top + ch
			}
			if c.hwnd != 0 {
				at := win32.WindowRect(c.hwnd)
				want := win32.Rect{Left: origin.X + cr.Left, Top: origin.Y + cr.Top, Right: origin.X + cr.Right, Bottom: origin.Y + cr.Bottom}
				if !moved && at != want {
					if moved = true; s.moving != nil {
						s.moving()
					}
				}
			}
			switch {
			case c.place != nil:
				c.place(cr)
			case c.hwnd != 0:
				win32.SetWindowPos(c.hwnd, cr)
			}
			if !c.leftOut() {
				x += ws[i] + sc.Px(cellGap)
			}
		}
		y += h
	}
	if moved {
		win32.InvalidateAll(s.panel.HWND())
	}
	return y - top
}

// lineCounter returns win32.EditLines for the field h. It asks Windows once for each width, until the text or the
// fonts change: the layout asks several times, and each answer moves the field (C239).
func lineCounter(h win32.HWND, t *widget.Theme) func(width int32) int32 {
	var text string
	var fonts *widget.Fonts
	var lines map[int32]int32
	return func(width int32) int32 {
		if now := win32.Text(h); lines == nil || now != text || t.Fonts != fonts {
			text, fonts, lines = now, t.Fonts, map[int32]int32{}
		}
		if lines[width] == 0 {
			lines[width] = win32.EditLines(h, width)
		}
		return lines[width]
	}
}

// setShown shows or hides a control. A hidden one is also disabled, so the dialog manager skips it.
func setShown(h win32.HWND, shown bool) {
	win32.SetVisible(h, shown)
	win32.Enable(h, shown)
}

// plainText is a button's text without the marks of access keys, as it is shown.
func plainText(s string) string {
	out := make([]rune, 0, len(s))
	amp := false
	for _, r := range s {
		if r == '&' && !amp {
			amp = true
			continue
		}
		amp = false
		out = append(out, r)
	}
	return string(out)
}
