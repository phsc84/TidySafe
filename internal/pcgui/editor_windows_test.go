package pcgui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pcgui/guitest"
	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
	"github.com/phsc84/tidysafe/internal/pcsetup"
)

// openEditor shows p and returns the result of the call later.
func openEditor(t *testing.T, m *maintenance, p pcsetup.EditPage) chan error {
	t.Helper()
	return start(t, m, func(ui pcsetup.UI) error { return ui.Edit(context.Background(), p) })
}

// press clicks a button of the page and waits for the next page.
func pressButton(t *testing.T, m *maintenance, text string) {
	t.Helper()
	before := m.page
	for i, b := range before.buttons {
		if b.text == text {
			m.command(uint16(idFirstButton+i), 0)
			pump(t, m, func() bool { return m.page != before })
			return
		}
	}
	t.Fatalf("no button %q", text)
}

func TestEditorPages(t *testing.T) {
	m := testWindow(t)
	for _, dpi := range []widget.Scale{96, 144, 192} {
		m.w.setScale(dpi)
		win32.SetWindowPos(m.w.hwnd, win32.WindowRectForClient(win32.Rect{Right: dpi.Px(760), Bottom: dpi.Px(560)}, frameStyle, frameEx, 96))
		c := openEditor(t, m, testEdit)
		win32.ShowWindow(m.w.hwnd, win32.SW_SHOWNORMAL)
		checkPage(t, m)
		guitest.Shot(t, m.w.hwnd, fmt.Sprintf("editor-%d", dpi))
		pressButton(t, m, "Check")
		checkPage(t, m)
		guitest.Shot(t, m.w.hwnd, fmt.Sprintf("editor-problems-%d", dpi))
		pressButton(t, m, "Save")
		checkPage(t, m)
		guitest.Shot(t, m.w.hwnd, fmt.Sprintf("editor-conflict-%d", dpi))
		m.w.onClose()
		if err := wait(t, m, c); !errors.Is(err, pcsetup.ErrCancelled) {
			t.Error(err)
		}
	}
}

// What the field shows and gives back, with the control itself (§23.5).
func TestEditorKeepsText(t *testing.T) {
	m := testWindow(t)
	long := strings.Repeat("- \"Müller 😀 a line of the settings that is longer than the field is wide, so that it would wrap if it could\"\r\n", 3000)
	for _, text := range []string{"", "a", "a\nb", "a\n\n", "a\r\nb\r\n", "{\\rtf1 x}\n", "\ufeffä: 😀\n", "a\tb\u2028c\u00a0d\n", long} {
		var got string
		p := pcsetup.EditPage{Title: "Settings", Content: text, Button: "Save", Save: func(_ context.Context, s string) pcsetup.EditAnswer {
			got = s
			return pcsetup.EditAnswer{Done: true}
		}}
		c := openEditor(t, m, p)
		m.command(idFirstButton+1, 0)
		if err := wait(t, m, c); err != nil || got != text {
			t.Errorf("%.40q came back as %.40q (%d of %d bytes), %v", text, got, len(got), len(text), err)
		}
	}
}

func TestEditorKeys(t *testing.T) {
	m := testWindow(t)
	win32.ShowWindow(m.w.hwnd, win32.SW_SHOWNORMAL)
	var saved []string
	p := testEdit
	p.Content = "one\ntwo\nthree\nTwo\n"
	p.Save = func(_ context.Context, s string) pcsetup.EditAnswer {
		saved = append(saved, s)
		return pcsetup.EditAnswer{Good: true, Text: "Nothing changed."}
	}
	p.Check = func(_ context.Context, s string) pcsetup.EditAnswer {
		return pcsetup.EditAnswer{Problems: []pcsetup.Problem{{Text: "x"}, {Line: 3, Text: "wrong"}}}
	}
	c := openEditor(t, m, p)
	e := m.page.editor
	field := func() string { return lineEnds.Replace(win32.Text(e.field)) }
	expect := func(what, want string) {
		t.Helper()
		if got := field(); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	if win32.Focus() != e.field {
		t.Error("the text has not the focus")
	}
	e.key(win32.VK_TAB)
	expect("Tab", "  one\ntwo\nthree\nTwo\n")
	win32.SelectRange(e.field, 3, 10) // from the first line into the third
	e.key(win32.VK_TAB)
	expect("Tab with a selection", "    one\n  two\nthree\nTwo\n")
	const undo = 0x0304 // WM_UNDO
	win32.SendMessage(e.field, undo, 0, 0)
	win32.SendMessage(e.field, undo, 0, 0)
	expect("two steps back", p.Content)

	win32.SelectRange(e.field, 0, 0)
	win32.SetText(e.find, "TWO")
	at := func(want int) {
		t.Helper()
		if from, to := win32.TextRange(e.field); from != want || to != want+3 {
			t.Errorf("found %d–%d, want %d", from, to, want)
		}
	}
	e.search(false)
	at(4)
	e.search(false)
	at(14)
	e.search(false) // from the start again
	at(4)
	e.search(true)
	at(14)
	if got := win32.Text(e.pos.rows[0].cells[0].hwnd); got != "Line 4, column 4" {
		t.Errorf("position %q", got)
	}
	win32.SetText(e.find, "nowhere")
	e.search(false)
	if !strings.Contains(e.ans.Text, "nowhere") {
		t.Errorf("not found: %+v", e.ans)
	}

	// Check: the first problem with a line has the focus; Enter goes to the line.
	pressButton(t, m, "Check")
	if win32.Focus() != e.first || e.first == 0 {
		t.Error("the problem has not the focus")
	}
	e.below.OnCommand(idProblem+1, win32.BN_CLICKED)
	if from, to := win32.TextRange(e.field); from != 8 || to != 13 || win32.Focus() != e.field {
		t.Errorf("line 3: %d–%d", from, to)
	}

	// Closing with changes asks; saving sends the changed text.
	win32.ReplaceSelection(e.field, "drei")
	asked := 0
	m.confirm = func(q question) bool { asked++; return false }
	m.w.onClose()
	if asked != 1 || len(c) != 0 {
		t.Errorf("closed with changes, %d questions", asked)
	}
	pressButton(t, m, "Save")
	if len(saved) != 1 || saved[0] != "one\ntwo\ndrei\nTwo\n" {
		t.Errorf("saved %q", saved)
	}
	expect("after Save", "one\ntwo\ndrei\nTwo\n")
	m.confirm = func(q question) bool { return true }
	m.w.onClose()
	if err := wait(t, m, c); !errors.Is(err, pcsetup.ErrCancelled) {
		t.Error(err)
	}
}

// Another page over the editor (the password after a lost connection) keeps text, selection and undo.
func TestEditorBehindPages(t *testing.T) {
	m := testWindow(t)
	win32.ShowWindow(m.w.hwnd, win32.SW_SHOWNORMAL)
	p := testEdit
	p.Content = "one\ntwo\n"
	p.Save = func(ctx context.Context, s string) pcsetup.EditAnswer {
		if _, err := (pageUI{m}).Password(ctx, testPassword); !errors.Is(err, pcsetup.ErrCancelled) {
			t.Error(err)
		}
		return pcsetup.EditAnswer{Conflict: true, Text: "Not saved."}
	}
	c := openEditor(t, m, p)
	e := m.page.editor
	win32.SelectRange(e.field, 4, 7)
	win32.ReplaceSelection(e.field, "2")
	pressButton(t, m, "Save")
	pump(t, m, func() bool { return m.page.title == testPassword.Title })
	if win32.IsEnabled(e.panel.HWND()) || win32.Style(e.panel.HWND())&win32.WS_VISIBLE != 0 {
		t.Error("the text is still there on the page of the password")
	}
	checkPage(t, m)
	pressButton(t, m, "Cancel")
	if m.page.editor != e || lineEnds.Replace(win32.Text(e.field)) != "one\n2\n" {
		t.Errorf("after the password: %q", win32.Text(e.field))
	}
	// Load again asks, because it replaces the text.
	asked := 0
	m.confirm = func(question) bool { asked++; return true }
	before := m.page
	m.command(idBody-1, 0)
	pump(t, m, func() bool { return m.page != before })
	if asked != 1 || lineEnds.Replace(win32.Text(e.field)) != "new\n" || e.changed() {
		t.Errorf("load again: %d questions, %q", asked, win32.Text(e.field))
	}
	m.w.onClose() // no change: no question
	if err := wait(t, m, c); !errors.Is(err, pcsetup.ErrCancelled) || asked != 1 {
		t.Errorf("%v, %d questions", err, asked)
	}
	pump(t, m, func() bool { return m.editor == nil })
}

// The form: the button works when every value is right, the reason stands below the field.
func TestFormPage(t *testing.T) {
	m := testWindow(t)
	call := func(ui pcsetup.UI) map[string]string {
		v, err := ui.Form(context.Background(), testForm)
		if err != nil {
			return nil
		}
		return v
	}
	c := start(t, m, call)
	fields := []win32.HWND{}
	for _, h := range guitest.TabStops(m.w.hwnd) {
		if win32.Class(h) == "Edit" {
			fields = append(fields, h)
		}
	}
	if len(fields) != 2 || win32.IsEnabled(m.page.buttons[1].hwnd) || m.page.focus() != fields[1] {
		t.Fatal("Next works with a value that is wrong, or the wrong field has the focus")
	}
	m.command(idFirstButton+1, 0)
	if len(c) != 0 {
		t.Fatal("Next with a wrong value")
	}
	checkPage(t, m)
	win32.SetText(fields[0], " 192.0.2.10 ")
	win32.SetText(fields[1], "admin")
	if !win32.IsEnabled(m.page.buttons[1].hwnd) {
		t.Error("Next does not work with right values")
	}
	m.command(idFirstButton+1, 0)
	if v := wait(t, m, c); v["host"] != "192.0.2.10" || v["user"] != "admin" {
		t.Errorf("values %v", v)
	}
	c = start(t, m, func(ui pcsetup.UI) map[string]string {
		v, _ := ui.Form(context.Background(), testUninstall)
		return v
	})
	for _, h := range guitest.TabStops(m.w.hwnd) {
		if win32.Class(h) == "Button" && win32.Text(h) == testUninstall.Fields[0].Label {
			win32.SendMessage(h, 0x00F5, 0, 0) // BM_CLICK
		}
	}
	if win32.SendMessage(m.w.hwnd, win32.DM_GETDEFID, 0, 0) != 0 {
		t.Error("Enter would uninstall")
	}
	m.command(idFirstButton+1, 0)
	if v := wait(t, m, c); v["history"] != "yes" || v["tools"] != "" {
		t.Errorf("box %v", v)
	}
}
