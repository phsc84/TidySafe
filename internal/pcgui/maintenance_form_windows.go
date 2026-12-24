package pcgui

import (
	"context"
	"strings"

	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
	"github.com/phsc84/tidysafe/internal/pcsetup"
)

// Form implements pcsetup.UI. A field says what is wrong while the user types; the button works when
// every value is right.
func (u pageUI) Form(ctx context.Context, p pcsetup.FormPage) (map[string]string, error) {
	v, err := ask(ctx, u.m, func(answer func(map[string]string)) *page { return newForm(u.m, p, answer).pg })
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, pcsetup.ErrCancelled
	}
	return v, nil
}

// form is a page with fields.
type form struct {
	m      *maintenance
	p      pcsetup.FormPage
	pg     *page
	fields []formField
	typed  map[string]string // kept when the page is built again after a change of the colors
}

type formField struct {
	def  pcsetup.FormField
	hwnd win32.HWND
	bad  *row // says what is wrong; nil for a box
}

func newForm(m *maintenance, p pcsetup.FormPage, answer func(map[string]string)) *form {
	f := &form{m: m, p: p, typed: map[string]string{}}
	for _, d := range p.Fields {
		f.typed[d.ID] = d.Value
	}
	f.pg = &page{title: p.Title, text: p.Text, primary: 1, guarded: p.Careful, build: f.build, focus: f.focus, cancel: func() { answer(nil) }}
	f.pg.buttons = []pageButton{{text: "Cancel", do: func() { answer(nil) }}, {text: p.Button, do: func() {
		out := map[string]string{}
		for _, e := range f.fields {
			out[e.def.ID] = f.value(e)
		}
		answer(out)
	}}}
	return f
}

func (f *form) value(e formField) string { return strings.TrimSpace(f.typed[e.def.ID]) }

func (f *form) build(s *stack) {
	f.fields = nil
	f.m.blocks(s, f.p.Blocks)
	for i, d := range f.p.Fields {
		id := uint16(idBody + 50 + i)
		if d.Box {
			f.fields = append(f.fields, f.box(s, id, d))
		} else {
			f.fields = append(f.fields, f.edit(s, id, d, i == 0))
		}
	}
	if f.p.Note != "" {
		s.para(16, f.p.Note, widget.TextSmall, s.t.Palette.TextSecondary)
	}
	f.check(s)
}

func (f *form) box(s *stack, id uint16, d pcsetup.FormField) formField {
	h := s.panel.Checkbox(d.Label, uintptr(id))
	win32.SetChecked(h, f.typed[d.ID] == "yes")
	f.m.onBody(id, func() { f.typed[d.ID] = map[bool]string{true: "yes"}[win32.Checked(h)] })
	s.add(16, widget.ButtonHeight, cell{hwnd: h, auto: true, pad: 28, style: widget.TextBody, height: widget.ButtonHeight}, cell{fill: true})
	return formField{def: d, hwnd: h}
}

func (f *form) edit(s *stack, id uint16, d pcsetup.FormField, first bool) formField {
	pal := s.t.Palette
	label := s.text(d.Label, widget.TextBody, pal.TextSecondary)
	label.fill, label.dip, label.height = false, 110, lineHeight
	h := s.panel.Edit(win32.ES_AUTOHSCROLL, widget.TextBody, uintptr(id))
	win32.SetAccessibleName(h, d.Label)
	win32.SetText(h, f.typed[d.ID])
	gap := int32(6)
	if first {
		gap = 14
	}
	s.add(gap, widget.EditHeight, label, cell{hwnd: h, dip: 320, height: widget.EditHeight - 2})
	if d.Hint != "" {
		s.add(4, 0, cell{dip: 110}, s.text(d.Hint, widget.TextSmall, pal.TextSecondary))
	}
	ic, _ := s.icon(widget.GlyphError, pal.Error, "Error")
	bad := s.add(4, lineHeight, cell{dip: 110}, ic, s.text(".", widget.TextBody, pal.Text))
	s.show(bad, false)
	f.m.editFns[id] = func() { f.typed[d.ID] = win32.Text(h); f.check(s); f.m.placeBody() }
	return formField{d, h, bad}
}

// check says at each field what is wrong with it; the button is off as long as something is.
func (f *form) check(s *stack) {
	off := false
	for _, e := range f.fields {
		if e.def.Check == nil {
			continue
		}
		problem := e.def.Check(f.value(e))
		off = off || problem != ""
		if shown := f.value(e) != "" && problem != ""; e.bad != nil {
			if shown {
				win32.SetText(e.bad.cells[2].hwnd, problem)
			}
			win32.SetAccessibleDescription(e.hwnd, map[bool]string{true: problem}[shown])
			s.show(e.bad, shown)
		}
	}
	b := &f.pg.buttons[f.pg.primary]
	if b.off = off; b.hwnd != 0 {
		win32.Enable(b.hwnd, !off)
	}
}

// focus is the first field with a wrong value, else a button.
func (f *form) focus() win32.HWND {
	for _, e := range f.fields {
		if !e.def.Box && e.def.Check != nil && e.def.Check(f.value(e)) != "" {
			return e.hwnd
		}
	}
	if f.p.Careful {
		return f.pg.buttons[0].hwnd
	}
	return f.pg.buttons[1].hwnd
}
