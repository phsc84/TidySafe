package pcgui

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
	"github.com/phsc84/tidysafe/internal/pcsetup"
)

// The pages of the maintenance window (§20.3.1): what package pcsetup asks and shows.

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
