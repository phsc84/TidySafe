package pcgui

import (
	"context"
	"fmt"
	"strings"

	"github.com/phsc84/tidysafe/internal/pcsetup"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
)

// The editor for rules and settings in the maintenance window (§20.3.1, C136). Its controls stay while
// other pages are shown (the password after a lost connection, a question), so the text and what can be
// undone are kept. Nothing is written to the disk.

const (
	editorLimit = 512 << 10 // characters, as the Mac accepts bytes
	maxProblems = 50        // that are listed
	idProblem   = 310       // the first problem
)

// editorPage belongs to the window's thread.
type editorPage struct {
	m     *maintenance
	def   pcsetup.EditPage
	edit  *widget.TextEditor
	below *widget.Panel // message and problems; it scrolls
	low   *stack
	ans   pcsetup.EditAnswer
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
	editSaveClose // and close the editor if that worked
	editLoad
)

func newEditorPage(m *maintenance, def pcsetup.EditPage) (*editorPage, error) {
	e := &editorPage{m: m, def: def}
	t, back := m.w.theme, m.w.theme.Palette.Surface
	var err error
	if e.edit, err = widget.NewTextEditor(t, m.w.hwnd, widget.EditorOptions{Name: def.Title, Above: def.Above, Limit: editorLimit, Back: back, Syntax: widget.SyntaxYAML}); err != nil {
		return nil, err
	}
	if e.below, err = widget.NewPanel(t, m.w.hwnd, 0, widget.PanelStyle{Back: back}); err != nil {
		e.edit.Destroy()
		return nil, err
	}
	e.edit.SetText(def.Content)
	e.edit.OnNotFound = func(what string) {
		e.answer(pcsetup.EditAnswer{Text: "“" + what + "” is not in the text."})
		e.m.layout()
	}
	e.edit.OnEdit = func() {
		if e.ans.Good { // "Saved" is not true any more
			e.answer(pcsetup.EditAnswer{})
			e.m.layout()
		}
	}
	e.below.OnCommand = func(id, code uint16) {
		if i := int(id) - idProblem; code == win32.BN_CLICKED && i >= 0 && i < len(e.ans.Problems) {
			e.edit.GoTo(e.ans.Problems[i].Line)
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
		e.edit.Destroy()
		e.below.Destroy()
	}
}

func (e *editorPage) show(shown bool) {
	e.edit.Show(shown)
	e.below.Show(shown)
}

// restyle gives the panels the colors of Windows after they changed.
func (e *editorPage) restyle(colors bool) {
	e.edit.Restyle()
	e.below.Restyle()
	if colors {
		back := e.m.w.theme.Palette.Surface
		e.edit.Recolor(back)
		e.below.SetBack(back)
		e.answer(e.ans)
	}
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
		case a.Conflict, a.Warn:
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
		return func() { act(editorAction{what, e.edit.Text()}) }
	}
	pg := &page{title: e.def.Title, text: e.def.Text, editor: e}
	pg.cancel = func() {
		switch {
		case !e.edit.Changed():
			act(editorAction{do: editCancel})
		case !e.def.Stay:
			if e.m.confirm(discardQuestion) {
				act(editorAction{do: editCancel})
			}
		default:
			switch e.m.unsaved("Save your changes to the " + strings.ToLower(e.def.Title) + "?") {
			case saveFirst:
				do(editSaveClose)()
			case dontSave:
				act(editorAction{do: editCancel})
			}
		}
	}
	leave := "Cancel"
	if e.def.Stay {
		leave = "Close"
	}
	pg.buttons = []pageButton{{text: leave, do: pg.cancel}}
	if e.def.Check != nil {
		pg.buttons = append(pg.buttons, pageButton{text: "Check", do: do(editCheck)})
	}
	pg.primary = len(pg.buttons)
	pg.buttons = append(pg.buttons, pageButton{text: e.def.Button, do: do(editSave)})
	if e.ans.Conflict && e.def.Load != nil {
		pg.left = &pageButton{text: "Load again…", do: func() {
			if !e.edit.Changed() || e.m.confirm(loadQuestion) {
				act(editorAction{do: editLoad})
			}
		}}
	}
	pg.focus = func() win32.HWND {
		if e.first != 0 {
			return e.first
		}
		return e.edit.Field()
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
	e.edit.Place(win32.Rect{Left: r.Left, Top: r.Top, Right: r.Right, Bottom: r.Bottom - low}, pad)
	win32.SetWindowPos(e.below.HWND(), win32.Rect{Left: r.Left, Top: r.Bottom - low, Right: r.Right, Bottom: r.Bottom})
	e.placeBelow()
}

func (e *editorPage) placeBelow() {
	s := e.m.w.theme.Scale
	pad, gap := s.Px(pagePadding), s.Px(8)
	width := win32.ClientRect(e.below.HWND()).Width() - 2*pad
	e.below.SetScroll(e.low.height(width) + 2*gap)
	e.low.place(pad, gap-e.below.ScrollOffset(), win32.ClientRect(e.below.HWND()).Width()-2*pad)
}

// key handles the keys of the editor (§20.3.1).
func (e *editorPage) key(vk uintptr) bool {
	switch {
	case e.edit.Key(vk):
	case vk == 'S' && win32.KeyDown(win32.VK_CONTROL) && !win32.KeyDown(win32.VK_MENU): // AltGr is Ctrl+Alt
		e.m.page.buttons[e.m.page.primary].press()
	case vk == win32.VK_ESCAPE && !win32.KeyDown(win32.VK_MENU):
		e.m.cancel()
	default:
		return false
	}
	return true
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
			e.edit.SetReadOnly(false)
			return e.page(func(a editorAction) {
				if a.do != editCancel {
					e.edit.SetReadOnly(true)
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
		case editSave, editSaveClose:
			a = p.Save(ctx, act.text)
		case editLoad:
			text, a = p.Load(ctx)
		}
		if ctx.Err() != nil {
			return pcsetup.ErrCancelled
		}
		if a.Done || act.do == editSaveClose && a.Saved && !a.Warn {
			return nil
		}
		m.w.post(func() {
			if a.Loaded {
				e.edit.SetText(text)
			}
			if a.Saved {
				e.edit.Saved(act.text)
			}
			if a.Above != "" {
				e.edit.SetAbove(a.Above)
			}
			e.answer(a)
		})
	}
}
