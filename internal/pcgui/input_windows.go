package pcgui

import (
	"strings"

	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
)

// input is a field of a form with its control.
type input struct {
	n    *native
	hwnd win32.HWND
	v    view.Field
	set  func(view.Field)
}

// changed sends what the control holds to the session. done: the field was left, or Enter pressed.
func (f *input) changed(done bool) {
	if f.n.filling {
		return
	}
	v := ""
	switch f.v.Kind {
	case view.Choice:
		if i := win32.ComboSelected(f.hwnd); i >= 0 && i < len(f.v.Options) {
			v = f.v.Options[i].ID
		}
	case view.Check:
		if win32.IsChecked(f.hwnd) {
			v = "1"
		}
	default:
		v = win32.Text(f.hwnd)
	}
	f.n.s.input(f.v.ID, v, done)
}

func isText(k view.Kind) bool { return k == view.Edit || k == view.Date || k == view.Suggest }

// field makes the control of v and returns the cells that hold it.
func (b *builder) field(p *widget.Panel, v view.Field) ([]cell, *input) {
	f := &input{n: b.n, v: v}
	var id uint16
	var more []cell
	var also []win32.HWND
	size := cell{fill: v.Width == 0, dip: int32(v.Width), weight: int32(v.Weight), height: widget.EditHeight}
	switch v.Kind {
	case view.Choice:
		id = b.id(func(code uint16) {
			switch code {
			case win32.CBN_SELCHANGE:
				f.changed(true)
			case win32.CBN_DROPDOWN:
				b.n.s.open = true
			case win32.CBN_CLOSEUP:
				b.n.s.open = false
			}
		})
		f.hwnd = p.Combo(uintptr(id))
	case view.Check:
		id = b.id(func(code uint16) {
			if code == win32.BN_CLICKED {
				f.changed(true)
			}
		})
		f.hwnd = p.Checkbox(strings.ReplaceAll(v.Label, "&", "&&"), uintptr(id))
		win32.SetStyle(f.hwnd, win32.Style(f.hwnd)|win32.BS_MULTILINE)
		t := b.n.w.theme
		size.height = 0
		size.size = func(w int32) int32 {
			return max(t.Fonts.MeasureWrapped(v.Label, widget.TextBody, max(w-t.Scale.Px(22), t.Scale.Px(40)))+t.Scale.Px(4), t.Scale.Px(lineHeight+4))
		}
	default:
		id = b.id(func(code uint16) {
			switch code {
			case win32.EN_CHANGE:
				f.changed(false)
				b.n.suggest(f)
			case win32.EN_KILLFOCUS:
				f.changed(true)
			}
		})
		f.hwnd = p.Edit(win32.ES_AUTOHSCROLL, widget.TextBody, uintptr(id))
		win32.SendMessage(f.hwnd, win32.EM_SETLIMITTEXT, uintptr(max(v.Max, 1)), 0)
		if v.Max == 0 {
			win32.SendMessage(f.hwnd, win32.EM_SETLIMITTEXT, 500, 0)
		}
		if v.Kind == view.Date {
			cal := p.GlyphButton(widget.GlyphCalendar, "Choose a date", uintptr(b.id(func(code uint16) {
				if code == win32.BN_CLICKED {
					b.n.calendar(f)
				}
			})))
			also = append(also, cal)
			more = append(more, cell{hwnd: cal, dip: widget.EditHeight + 2, height: widget.EditHeight})
			if v.Width > 0 {
				size.dip -= widget.EditHeight + 2 + cellGap
			}
		}
		if v.Kind == view.Suggest && len(v.Suggest) > 0 {
			all := p.GlyphButton(widget.GlyphChevronDown, "Suggestions for "+v.Label, uintptr(b.id(func(code uint16) {
				if code == win32.BN_CLICKED {
					b.n.allSuggestions(f)
				}
			})))
			also = append(also, all)
			more = append(more, cell{hwnd: all, dip: widget.EditHeight + 2, height: widget.EditHeight})
		}
	}
	size.hwnd = f.hwnd
	b.fields[f.hwnd] = f
	b.named(v.ID, f.hwnd)
	f.set = func(v view.Field) {
		old := f.v
		f.v = v
		was := b.n.filling
		b.n.filling = true
		defer func() { b.n.filling = was }()
		switch v.Kind {
		case view.Choice:
			index, same := -1, len(old.Options) == len(v.Options)
			names := make([]string, len(v.Options))
			for i, o := range v.Options {
				names[i] = o.Label
				same = same && old.Options[i] == o
				if o.ID == v.Value {
					index = i
				}
			}
			if !same || int(win32.SendMessage(f.hwnd, cbGetCount, 0, 0)) != len(names) {
				win32.ComboSet(f.hwnd, names, index)
			} else if win32.ComboSelected(f.hwnd) != index {
				win32.SendMessage(f.hwnd, win32.CB_SETCURSEL, uintptr(index), 0)
			}
		case view.Check:
			if on := v.Value != ""; win32.IsChecked(f.hwnd) != on {
				win32.SetChecked(f.hwnd, on)
			}
		default:
			setText(f.hwnd, v.Value)
			if old.Cue != v.Cue || v.Cue != "" && old.Value == v.Value {
				win32.SetCue(f.hwnd, v.Cue)
			}
		}
		for _, h := range append([]win32.HWND{f.hwnd}, also...) {
			if win32.IsEnabled(h) == v.Disabled {
				win32.Enable(h, !v.Disabled)
			}
		}
		if v.Error != old.Error {
			win32.SetAccessibleDescription(f.hwnd, v.Error)
		}
		p.Tip(f.hwnd, v.Tip)
	}
	f.set(v)
	return append([]cell{size}, more...), f
}

const cbGetCount = 0x0146

const formLabel = 96

// form adds fields below each other, with room for a message below each.
func (b *builder) form(st *stack, gap int32, v view.Form) {
	pal := b.n.w.theme.Palette
	var sets []func(view.Field)
	for i, f := range v.Fields {
		label := ""
		if f.Kind != view.Check {
			label = f.Label
		}
		var cells []cell
		if !f.Whole {
			cells = []cell{{hwnd: st.panel.Paragraph(label, widget.TextBody, pal.TextSecondary), dip: formLabel, style: widget.TextBody, wrap: true}}
		}
		ctl, in := b.field(st.panel, f)
		cells = append(cells, ctl...)
		if f.Width > 0 {
			cells = append(cells, cell{fill: true})
		}
		g := int32(6)
		if i == 0 {
			g = gap
		}
		st.add(g, widget.EditHeight, cells...)
		problem := st.panel.Paragraph("", widget.TextSmall, pal.Error)
		pr := st.add(2, 0, cell{dip: formLabel}, cell{hwnd: problem, style: widget.TextSmall, wrap: true, fill: true})
		note := st.panel.Paragraph("", widget.TextSmall, pal.TextSecondary)
		nr := st.add(2, 0, cell{dip: formLabel}, cell{hwnd: note, style: widget.TextSmall, wrap: true, fill: true})
		set := func(f view.Field) {
			setText(problem, f.Error)
			st.show(pr, f.Error != "")
			setText(note, f.Note)
			st.show(nr, f.Note != "")
		}
		set(f)
		sets = append(sets, func(f view.Field) { in.set(f); set(f) })
	}
	b.updates = append(b.updates, func(bl view.Block) {
		for i, f := range bl.(view.Form).Fields {
			sets[i](f)
		}
	})
}

// filters adds lines of fields with their labels in front.
func (b *builder) filters(st *stack, gap int32, v view.Filters) {
	pal := b.n.w.theme.Palette
	var all []*input
	for i, line := range v.Lines {
		var cells []cell
		for _, f := range line {
			cells = append(cells, cell{hwnd: st.panel.Label(f.Label, widget.TextBody, pal.TextSecondary), auto: true, pad: 2, style: widget.TextBody, height: lineHeight - 2})
			ctl, in := b.field(st.panel, f)
			cells, all = append(cells, ctl...), append(all, in)
		}
		if i == len(v.Lines)-1 && v.Clear != nil {
			c, _ := b.button(st, *v.Clear)
			cells = append(cells, c)
		}
		if i > 0 {
			gap = 6
		}
		st.add(gap, widget.EditHeight, cells...)
	}
	b.updates = append(b.updates, func(bl view.Block) {
		i := 0
		for _, line := range bl.(view.Filters).Lines {
			for _, f := range line {
				all[i].set(f)
				i++
			}
		}
	})
}
