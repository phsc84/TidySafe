package pcgui

import (
	"context"
	"fmt"

	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
	"github.com/phsc84/tidysafe/internal/pcsetup"
)

// The editor for rules and settings in the maintenance window (§20.3.1, C136). Its controls stay while
// other pages are shown (the password after a lost connection, a question), so the text and what can be
// undone are kept. Nothing is written to the disk.

const (
	editorLimit  = 512 << 10 // characters, as the Mac accepts bytes
	maxProblems  = 50        // that are listed
	idEditorText = 300
	idEditorFind = 301
	idProblem    = 310 // the first problem
)

// editorPage belongs to the window's thread.
type editorPage struct {
	m     *maintenance
	def   pcsetup.EditPage
	src   editorText
	panel *widget.Panel // find, text, position
	below *widget.Panel // message and problems; it scrolls
	top   *stack
	pos   *stack
	low   *stack
	field win32.HWND
	find  win32.HWND
	ans   pcsetup.EditAnswer
	busy  bool
	first win32.HWND // the first problem with a line
}

// editorAction is what the user wants; text is the text as it goes to the Mac.
type editorAction struct {
	do   int
	text string
}

const (
	editCancel = iota
	editCheck
	editSave
	editLoad
)

func newEditorPage(m *maintenance, def pcsetup.EditPage) (*editorPage, error) {
	e := &editorPage{m: m, def: def}
	t, back := m.w.theme, widget.PanelStyle{Back: m.w.theme.Palette.Surface}
	var err error
	if e.panel, err = widget.NewPanel(t, m.w.hwnd, 0, back); err != nil {
		return nil, err
	}
	if e.below, err = widget.NewPanel(t, m.w.hwnd, 0, back); err != nil {
		e.panel.Destroy()
		return nil, err
	}
	pal := t.Palette
	e.top = newStack(t, e.panel)
	e.find = e.panel.Edit(win32.ES_AUTOHSCROLL, widget.TextBody, idEditorFind)
	win32.SetCue(e.find, "Find (Ctrl+F)")
	win32.SetAccessibleName(e.find, "Find")
	e.top.add(0, widget.EditHeight, e.top.text(def.Above, widget.TextBody, pal.TextSecondary), cell{hwnd: e.find, dip: 190, height: widget.EditHeight - 2})
	e.field = e.panel.TextEdit(editorLimit, idEditorText)
	win32.SetAccessibleName(e.field, def.Title)
	e.fill(def.Content)
	e.pos = newStack(t, e.panel)
	e.pos.add(4, 0, e.pos.text("Line 1, column 1", widget.TextSmall, pal.TextSecondary))
	e.panel.OnNotify = func(h *win32.NMHdr) uintptr {
		if h.HwndFrom == e.field && h.Code == win32.EN_SELCHANGE {
			e.showPosition()
		}
		return 0
	}
	e.below.OnCommand = func(id, code uint16) {
		if i := int(id) - idProblem; code == win32.BN_CLICKED && i >= 0 && i < len(e.ans.Problems) {
			e.goTo(e.ans.Problems[i].Line)
		}
	}
	e.below.OnScroll = e.placeBelow
	e.answer(pcsetup.EditAnswer{})
	e.show(false)
	return e, nil
}

func (e *editorPage) destroy() {
	if e.m.editor == e {
		e.m.editor = nil
	}
	if !e.m.ended {
		e.panel.Destroy()
		e.below.Destroy()
	}
}

func (e *editorPage) show(shown bool) {
	e.panel.Show(shown)
	e.below.Show(shown)
}

// restyle gives the panels the colors of Windows after they changed.
func (e *editorPage) restyle(colors bool) {
	e.panel.Restyle()
	e.below.Restyle()
	if colors {
		pal := e.m.w.theme.Palette
		e.panel.SetBack(pal.Surface)
		e.below.SetBack(pal.Surface)
		win32.SetTextEditColors(e.field, uint32(pal.Text), uint32(pal.Surface))
		for _, s := range []*stack{e.top, e.pos} {
			for _, r := range s.rows {
				e.panel.SetColor(r.cells[0].hwnd, pal.TextSecondary)
			}
		}
		e.answer(e.ans)
	}
}

// fill puts a text from the Mac into the field.
func (e *editorPage) fill(text string) {
	e.src = newEditorText(text)
	win32.SetTextEditText(e.field, e.src.shown())
	e.src.held = lineEnds.Replace(win32.Text(e.field))
}

func (e *editorPage) text() string { return e.src.back(win32.Text(e.field)) }

func (e *editorPage) changed() bool { return e.text() != e.src.orig }

func (e *editorPage) showPosition() {
	_, to := win32.TextRange(e.field)
	l, c := lineColumn(lineEnds.Replace(win32.Text(e.field)), to)
	win32.SetText(e.pos.rows[0].cells[0].hwnd, fmt.Sprintf("Line %d, column %d", l, c))
}

// goTo selects a line and moves the focus there.
func (e *editorPage) goTo(line int) {
	from, to := lineRange(lineEnds.Replace(win32.Text(e.field)), line)
	win32.SetFocus(e.field)
	win32.SelectRange(e.field, from, to)
}

// answer shows what Check or Save found.
func (e *editorPage) answer(a pcsetup.EditAnswer) {
	e.ans, e.first = a, 0
	e.below.Clear()
	e.below.ScrollTo(0)
	e.low = newStack(e.m.w.theme, e.below)
	pal := e.m.w.theme.Palette
	if a.Text != "" {
		g, c, name := widget.GlyphError, pal.Error, "Error"
		switch {
		case a.Good:
			g, c, name = widget.GlyphCheck, pal.Success, "Done"
		case a.Conflict:
			g, c, name = widget.GlyphWarning, pal.Warning, "Warning"
		}
		e.low.note(0, g, c, name, a.Text)
	}
	n := len(a.Problems)
	if n == 0 {
		return
	}
	title := "1 problem. Nothing was saved."
	if n > 1 {
		title = fmt.Sprintf("%d problems. Nothing was saved.", n)
	}
	e.low.note(0, widget.GlyphError, pal.Error, "Error", title)
	for i, p := range a.Problems[:min(n, maxProblems)] {
		at := cell{dip: 80}
		if p.Line > 0 {
			label := fmt.Sprintf("Line %d", p.Line)
			at.hwnd, at.height, at.top, at.style = e.below.LinkButton(label, uintptr(idProblem+i)), lineHeight, true, widget.TextBody
			win32.SetAccessibleName(at.hwnd, label+": "+p.Text)
			if e.first == 0 {
				e.first = at.hwnd
			}
		}
		e.low.add(4, lineHeight, cell{dip: iconWidth - cellGap}, at, e.low.text(p.Text, widget.TextBody, pal.Text))
	}
	if n > maxProblems {
		e.low.para(4, fmt.Sprintf("and %d more", n-maxProblems), widget.TextBody, pal.TextSecondary)
	}
}

// page is the page around the text; act gets what the user wants.
func (e *editorPage) page(act func(editorAction)) *page {
	do := func(what int) func() {
		return func() { act(editorAction{what, e.text()}) }
	}
	pg := &page{title: e.def.Title, text: e.def.Text, editor: e}
	pg.cancel = func() {
		if !e.changed() || e.m.confirm(discardQuestion) {
			act(editorAction{do: editCancel})
		}
	}
	pg.buttons = []pageButton{{text: "Cancel", do: pg.cancel}}
	if e.def.Check != nil {
		pg.buttons = append(pg.buttons, pageButton{text: "Check", do: do(editCheck)})
	}
	pg.primary = len(pg.buttons)
	pg.buttons = append(pg.buttons, pageButton{text: e.def.Button, do: do(editSave)})
	if e.ans.Conflict && e.def.Load != nil {
		pg.left = &pageButton{text: "Load again…", do: func() {
			if !e.changed() || e.m.confirm(loadQuestion) {
				act(editorAction{do: editLoad})
			}
		}}
	}
	pg.focus = func() win32.HWND {
		if e.first != 0 {
			return e.first
		}
		return e.field
	}
	return pg
}

var (
	discardQuestion = question{"Discard your changes?", "What you changed is not saved.", "Discard changes", "Keep editing"}
	loadQuestion    = question{"Replace your text?", "The text on the Mac replaces the one in this window. What you changed is lost.", "Load again", "Keep editing"}
)

func (e *editorPage) layout(r win32.Rect) {
	s := e.m.w.theme.Scale
	pad, gap := s.Px(pagePadding), s.Px(8)
	width := r.Width() - 2*pad
	low := int32(0)
	if len(e.low.rows) > 0 {
		low = min(e.low.height(width)+2*gap, r.Height()*2/5)
	}
	win32.SetWindowPos(e.panel.HWND(), win32.Rect{Left: r.Left, Top: r.Top, Right: r.Right, Bottom: r.Bottom - low})
	win32.SetWindowPos(e.below.HWND(), win32.Rect{Left: r.Left, Top: r.Bottom - low, Right: r.Right, Bottom: r.Bottom})
	h := r.Height() - low
	y := s.Px(4) + e.top.place(pad, s.Px(4), width) + gap
	pos := e.pos.height(width) + s.Px(4)
	win32.SetWindowPos(e.field, win32.Rect{Left: pad, Top: y, Right: pad + width, Bottom: max(h-pos, y+s.Px(60))})
	e.pos.place(pad, h-pos, width)
	e.placeBelow()
}

func (e *editorPage) placeBelow() {
	s := e.m.w.theme.Scale
	pad, gap := s.Px(pagePadding), s.Px(8)
	width := win32.ClientRect(e.below.HWND()).Width() - 2*pad
	e.below.SetScroll(e.low.height(width) + 2*gap)
	e.low.place(pad, gap-e.below.ScrollOffset(), win32.ClientRect(e.below.HWND()).Width()-2*pad)
}

// search selects the next place of the text in the field Find.
func (e *editorPage) search(back bool) {
	what := win32.Text(e.find)
	from, to := win32.TextRange(e.field)
	start := to
	if back {
		start = from - 1
	}
	at, size := find(lineEnds.Replace(win32.Text(e.field)), what, start, back)
	if at < 0 {
		if what != "" {
			e.answer(pcsetup.EditAnswer{Text: "“" + what + "” is not in the text."})
			e.m.layout()
		}
		return
	}
	win32.SelectRange(e.field, at, at+size)
}

// key handles the keys of the editor (§20.3.1).
func (e *editorPage) key(vk uintptr) bool {
	ctrl, shift := win32.KeyDown(win32.VK_CONTROL), win32.KeyDown(win32.VK_SHIFT)
	if win32.KeyDown(win32.VK_MENU) { // AltGr is Ctrl+Alt
		return false
	}
	at := win32.Focus()
	switch {
	case ctrl && vk == 'S':
		e.m.page.buttons[e.m.page.primary].press()
	case ctrl && vk == 'F':
		win32.SetFocus(e.find)
		win32.SetSelection(e.find, 0, 0xFFFF)
	case vk == win32.VK_F3, vk == win32.VK_RETURN && at == e.find:
		e.search(shift)
	case vk == win32.VK_ESCAPE && at == e.find:
		win32.SetFocus(e.field)
	case vk == win32.VK_ESCAPE:
		e.m.cancel()
	case vk == win32.VK_TAB && at == e.field && (ctrl || shift):
		win32.FocusNext(e.m.w.hwnd, shift)
	case vk == win32.VK_TAB && at == e.field:
		e.tab()
	default:
		return false
	}
	return true
}

// tab inserts two spaces, as YAML forbids tabs; several selected lines are indented.
func (e *editorPage) tab() {
	if e.busy {
		return
	}
	text := lineEnds.Replace(win32.Text(e.field))
	from, to := win32.TextRange(e.field)
	a, _ := lineColumn(text, from)
	b, _ := lineColumn(text, to)
	if a == b {
		win32.ReplaceSelection(e.field, "  ")
		return
	}
	from, _ = lineRange(text, a)
	if start, end := lineRange(text, b); to > start {
		to = end
	} else {
		_, to = lineRange(text, b-1) // the last line is not part of the selection
	}
	win32.SelectRange(e.field, from, to)
	lines := indent(unitsOf(text, from, to))
	win32.ReplaceSelection(e.field, lines)
	win32.SelectRange(e.field, from, from+units(lines))
}

func (e *editorPage) setBusy(on bool) {
	e.busy = on
	win32.SetReadOnly(e.field, on)
}

// Edit implements pcsetup.UI.
func (u pageUI) Edit(ctx context.Context, p pcsetup.EditPage) error {
	m := u.m
	type made struct {
		e   *editorPage
		err error
	}
	c := newAnswer[made]()
	m.w.post(func() {
		e, err := newEditorPage(m, p)
		m.editor = e
		c.give(made{e, err})
	})
	var e *editorPage
	select {
	case r := <-c.ch:
		if r.err != nil {
			return r.err
		}
		e = r.e
	case <-ctx.Done():
		return pcsetup.ErrCancelled
	}
	defer m.w.post(e.destroy)
	for {
		act, err := ask(ctx, m, func(answer func(editorAction)) *page {
			e.setBusy(false)
			return e.page(func(a editorAction) {
				if a.do != editCancel {
					e.setBusy(true)
				}
				answer(a)
			})
		})
		if err != nil {
			return err
		}
		var a pcsetup.EditAnswer
		var text string
		switch act.do {
		case editCancel:
			return pcsetup.ErrCancelled
		case editCheck:
			a = p.Check(ctx, act.text)
		case editSave:
			a = p.Save(ctx, act.text)
		case editLoad:
			text, a = p.Load(ctx)
		}
		if ctx.Err() != nil {
			return pcsetup.ErrCancelled
		}
		if a.Done {
			return nil
		}
		m.w.post(func() {
			if a.Loaded {
				e.fill(text)
			}
			e.answer(a)
		})
	}
}
