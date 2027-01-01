package pcgui

import (
	"fmt"
	"strings"

	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
)

// input is a field of a form with its control.
type input struct {
	n       *native
	panel   *widget.Panel
	hwnd    win32.HWND
	buttons []win32.HWND // next to it
	v       view.Field
	said    string // the problem that screen readers know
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
	f := &input{n: b.n, panel: p, v: v}
	var buttons []cell
	size := cell{fill: v.Width == 0, dip: int32(v.Width), weight: int32(v.Weight), height: widget.EditHeight}
	switch v.Kind {
	case view.Choice:
		b.choice(f)
	case view.Check:
		size.height, size.size = 0, b.check(f)
	default:
		buttons = b.edit(f)
		if v.Kind == view.Date && v.Width > 0 {
			size.dip -= widget.EditHeight + 2 + cellGap
		}
	}
	size.hwnd = f.hwnd
	b.fields[f.hwnd] = f
	b.named(v.ID, f.hwnd)
	f.set(v)
	return append([]cell{size}, buttons...), f
}

// choice makes the drop-down list of f.
func (b *builder) choice(f *input) {
	f.hwnd = f.panel.Combo(uintptr(b.id(func(code uint16) {
		switch code {
		case win32.CBN_SELCHANGE:
			f.changed(true)
		case win32.CBN_DROPDOWN:
			b.n.s.open = true
		case win32.CBN_CLOSEUP:
			b.n.s.open = false
		}
	})))
}

// check makes the check box of f, whose label breaks into lines, and returns the height it needs.
func (b *builder) check(f *input) (height func(w int32) int32) {
	label := f.v.Label
	f.hwnd = f.panel.Checkbox(strings.ReplaceAll(label, "&", "&&"), uintptr(b.id(func(code uint16) {
		if code == win32.BN_CLICKED {
			f.changed(true)
		}
	})))
	win32.SetStyle(f.hwnd, win32.Style(f.hwnd)|win32.BS_MULTILINE)
	t := b.n.w.theme
	return func(w int32) int32 {
		return max(t.Fonts.MeasureWrapped(label, widget.TextBody, max(w-t.Scale.Px(22), t.Scale.Px(40)))+t.Scale.Px(4), t.Scale.Px(lineHeight+4))
	}
}

// edit makes the text field of f and returns the cells of the buttons next to it.
func (b *builder) edit(f *input) (buttons []cell) {
	v := f.v
	f.hwnd = f.panel.Edit(win32.ES_AUTOHSCROLL, widget.TextBody, uintptr(b.id(func(code uint16) {
		switch code {
		case win32.EN_MAXTEXT: // comes before the change
			f.setCut(true)
		case win32.EN_CHANGE:
			f.setCut(b.n.cut[f.v.ID] && f.full())
			f.changed(false)
			b.n.suggest(f)
		case win32.EN_KILLFOCUS:
			f.changed(true)
		}
	})))
	limit := v.Max
	if limit == 0 {
		limit = 500
	}
	win32.SendMessage(f.hwnd, win32.EM_SETLIMITTEXT, uintptr(max(limit, 1)), 0)
	if v.Kind == view.Date {
		buttons = append(buttons, b.fieldButton(f, widget.GlyphCalendar, "Choose a date", b.n.calendar))
	}
	if v.Kind == view.Suggest && len(v.Suggest) > 0 {
		buttons = append(buttons, b.fieldButton(f, widget.GlyphChevronDown, "Suggestions for "+v.Label, b.n.allSuggestions))
	}
	return buttons
}

// full reports whether the control has no room left. Half of a character that did not fit leaves room for one.
func (f *input) full() bool {
	const getTextLength = 0x000E // WM_GETTEXTLENGTH
	return int(win32.SendMessage(f.hwnd, getTextLength, 0, 0))+1 >= win32.TextLimit(f.hwnd)
}

// setCut keeps whether the control had no room for all of the input. The message goes when there is room again.
func (f *input) setCut(on bool) {
	if f.n.cut[f.v.ID] == on {
		return
	}
	f.n.cut[f.v.ID] = on
	f.n.render()
}

// problem is what stands below the field: that some of the input is missing (C224), and what is wrong with it.
func (f *input) problem() string {
	if !f.n.cut[f.v.ID] {
		return f.v.Error
	}
	return strings.TrimSpace(fmt.Sprintf("Only %d characters fit here. The rest was left out. %s", win32.TextLimit(f.hwnd), f.v.Error))
}

// fieldButton makes a button that belongs to f.
func (b *builder) fieldButton(f *input, g widget.Glyph, name string, do func(*input)) cell {
	h := f.panel.GlyphButton(g, name, uintptr(b.id(func(code uint16) {
		if code == win32.BN_CLICKED {
			do(f)
		}
	})))
	f.buttons = append(f.buttons, h)
	return cell{hwnd: h, dip: widget.EditHeight + 2, height: widget.EditHeight}
}

// set shows v in the control; nothing of it goes back to the session.
func (f *input) set(v view.Field) {
	old := f.v
	f.v = v
	was := f.n.filling
	f.n.filling = true
	defer func() { f.n.filling = was }()
	switch v.Kind {
	case view.Choice:
		f.setOptions(old.Options)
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
	for _, h := range append([]win32.HWND{f.hwnd}, f.buttons...) {
		if win32.IsEnabled(h) == v.Disabled {
			win32.Enable(h, !v.Disabled)
		}
	}
	if p := f.problem(); p != f.said {
		f.said = p
		win32.SetAccessibleDescription(f.hwnd, p)
	}
	f.panel.Tip(f.hwnd, v.Tip)
}

// setOptions fills the drop-down list if its options are others than old, and selects the value.
func (f *input) setOptions(old []wire.Option) {
	index, same := -1, len(old) == len(f.v.Options)
	names := make([]string, len(f.v.Options))
	for i, o := range f.v.Options {
		names[i] = o.Label
		same = same && old[i] == o
		if o.ID == f.v.Value {
			index = i
		}
	}
	if !same || int(win32.SendMessage(f.hwnd, cbGetCount, 0, 0)) != len(names) {
		win32.ComboSet(f.hwnd, names, index)
	} else if win32.ComboSelected(f.hwnd) != index {
		win32.SendMessage(f.hwnd, win32.CB_SETCURSEL, uintptr(index), 0)
	}
}

const cbGetCount = 0x0146

const formLabel = 96

// form adds fields below each other, with room for a message below each.
func (b *builder) form(st *stack, gap int32, v view.Form) {
	pal := b.n.w.theme.Palette
	var sets []func(view.Field)
	for i, f := range v.Fields {
		cells, sign := b.label(st, f)
		if f.Kind == view.Fixed {
			color := toneColor(pal, f.Tone, false)
			c := b.quote(st, f.Label, f.Value, widget.TextBody, color)
			b.named(f.ID, c.hwnd)
			st.add(6, lineHeight, append(cells, c)...)
			sets = append(sets, func(f view.Field) {
				setText(c.hwnd, f.Value)
				if now := toneColor(pal, f.Tone, false); now != color { // it is painted again for it
					color = now
					st.panel.SetColor(c.hwnd, color)
				}
				sign(f.Framed)
			})
			continue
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
			setText(problem, in.problem())
			st.show(pr, in.problem() != "")
			setText(note, f.Note)
			st.show(nr, f.Note != "")
		}
		set(f)
		sets = append(sets, func(f view.Field) { in.set(f); set(f); sign(f.Framed) })
	}
	b.updates = append(b.updates, func(bl view.Block) {
		for i, f := range bl.(view.Form).Fields {
			sets[i](f)
		}
	})
}

// label is the left column of a form: the label of f, and for a field with a mark its sign, which the returned
// function shows or hides.
func (b *builder) label(st *stack, f view.Field) ([]cell, func(framed bool)) {
	if f.Whole {
		return nil, func(bool) {}
	}
	text := f.Label
	if f.Kind == view.Check {
		text = ""
	}
	c := cell{hwnd: st.panel.Paragraph(text, widget.TextBody, b.n.w.theme.Palette.TextSecondary), dip: formLabel, style: widget.TextBody, wrap: true}
	if f.Mark == view.NoMark {
		return []cell{c}, func(bool) {}
	}
	sign, show := b.sign(st, f.Mark, f.Framed)
	c.dip -= sign.dip + cellGap
	return []cell{c, sign}, show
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
	problem := st.panel.Paragraph("", widget.TextSmall, pal.Error)
	pr := st.add(2, 0, cell{hwnd: problem, style: widget.TextSmall, wrap: true, fill: true})
	show := func() {
		var list []string
		for _, f := range all {
			if p := f.problem(); p != "" {
				list = append(list, f.v.Label+": "+p)
			}
		}
		setText(problem, strings.Join(list, " "))
		st.show(pr, len(list) > 0)
	}
	show()
	b.updates = append(b.updates, func(bl view.Block) {
		i := 0
		for _, line := range bl.(view.Filters).Lines {
			for _, f := range line {
				all[i].set(f)
				i++
			}
		}
		show()
	})
}
