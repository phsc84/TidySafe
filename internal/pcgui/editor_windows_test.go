package pcgui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pcsetup"

	"github.com/phsc84/safekit/guitest"
	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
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
		resize(t, m.w, dpi, 760, 560)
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
	expect := func(what, want string) {
		t.Helper()
		if got := e.edit.Text(); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	if win32.Focus() != e.edit.Field() {
		t.Error("the text has not the focus")
	}
	e.key(win32.VK_TAB)
	expect("Tab", "  one\ntwo\nthree\nTwo\n")
	win32.SelectRange(e.edit.Field(), 3, 10) // from the first line into the third
	e.key(win32.VK_TAB)
	expect("Tab with a selection", "    one\n  two\nthree\nTwo\n")
	const undo = 0x0304 // WM_UNDO
	win32.SendMessage(e.edit.Field(), undo, 0, 0)
	win32.SendMessage(e.edit.Field(), undo, 0, 0)
	expect("two steps back", p.Content)

	win32.SelectRange(e.edit.Field(), 0, 0)
	win32.SetText(e.edit.Find(), "TWO")
	at := func(want int) {
		t.Helper()
		if from, to := win32.TextRange(e.edit.Field()); from != want || to != want+3 {
			t.Errorf("found %d–%d, want %d", from, to, want)
		}
	}
	e.edit.Search(false)
	at(4)
	e.edit.Search(false)
	at(14)
	e.edit.Search(false) // from the start again
	at(4)
	e.edit.Search(true)
	at(14)
	win32.SetText(e.edit.Find(), "nowhere")
	e.edit.Search(false)
	if e.ans.Text != "" {
		t.Errorf("not found: %+v", e.ans)
	}

	// Check: the first problem with a line has the focus; Enter goes to the line. Nothing moves.
	places := func() [2]win32.Rect {
		return [2]win32.Rect{win32.WindowRect(e.edit.Field()), win32.WindowRect(e.below.HWND())}
	}
	before := places()
	pressButton(t, m, "Check")
	if got := places(); got != before {
		t.Errorf("text and problems at %v, before the check at %v", got, before)
	}
	if win32.Focus() != e.first || e.first == 0 {
		t.Error("the problem has not the focus")
	}
	e.below.OnCommand(idProblem+1, win32.BN_CLICKED)
	if from, to := win32.TextRange(e.edit.Field()); from != 8 || to != 13 || win32.Focus() != e.edit.Field() {
		t.Errorf("line 3: %d–%d", from, to)
	}

	// Closing with changes asks; saving sends the changed text.
	win32.ReplaceSelection(e.edit.Field(), "drei")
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

// Save keeps the editor open; closing it with changes asks whether to save them (C189).
func TestEditorSavesAndCloses(t *testing.T) {
	m := testWindow(t)
	win32.ShowWindow(m.w.hwnd, win32.SW_SHOWNORMAL)
	var saved []string
	ans := pcsetup.EditAnswer{Saved: true, Good: true, Text: "Saved.", Above: "The next free rule ID is r-0009."}
	p := testEdit
	p.Content, p.Stay = "one\ntwo\n", true
	p.Save = func(_ context.Context, s string) pcsetup.EditAnswer {
		saved = append(saved, s)
		return ans
	}
	c := openEditor(t, m, p)
	e := m.page.editor
	change := func(with string) {
		win32.SelectRange(e.edit.Field(), 0, 3)
		win32.ReplaceSelection(e.edit.Field(), with)
	}
	change("ONE")
	pressButton(t, m, "Save")
	if m.page.editor != e || e.edit.Changed() || !slices.Equal(saved, []string{"ONE\ntwo\n"}) || e.ans.Text != "Saved." {
		t.Errorf("after Save: unsaved %t, saved %q, %+v", e.edit.Changed(), saved, e.ans)
	}
	checkPage(t, m)
	guitest.Shot(t, m.w.hwnd, "editor-saved")
	change("eins")
	if e.ans.Text != "" {
		t.Errorf("the message stays when the text changes: %+v", e.ans)
	}
	guitest.Shot(t, m.w.hwnd, "editor-unsaved")

	answer := keepEditing
	m.unsaved = func(string) unsavedAnswer { return answer }
	if m.w.onClose(); len(c) != 0 || len(saved) != 1 {
		t.Error("Cancel closes the editor or saves")
	}
	// Saved with a warning, which the user has to see: the editor stays open.
	answer, ans = saveFirst, pcsetup.EditAnswer{Saved: true, Warn: true, Text: "Saved, but."}
	before := m.page
	m.w.onClose()
	pump(t, m, func() bool { return m.page != before })
	if e.edit.Changed() || e.ans.Text != "Saved, but." {
		t.Errorf("with a warning: unsaved %t, %+v", e.edit.Changed(), e.ans)
	}
	// Not saved: it stays open, too.
	change("uno")
	ans, before = pcsetup.EditAnswer{Text: "Nothing was saved."}, m.page
	m.w.onClose()
	pump(t, m, func() bool { return m.page != before })
	if !e.edit.Changed() || len(saved) != 3 {
		t.Errorf("not saved: unsaved %t, %q", e.edit.Changed(), saved)
	}
	ans = pcsetup.EditAnswer{Saved: true, Good: true, Text: "Saved."}
	m.w.onClose()
	if err := wait(t, m, c); err != nil || len(saved) != 4 {
		t.Errorf("save and close: %v, %q", err, saved)
	}
	pump(t, m, func() bool { return m.editor == nil })

	c = openEditor(t, m, p)
	e = m.page.editor
	change("x")
	answer = dontSave
	m.w.onClose()
	if err := wait(t, m, c); !errors.Is(err, pcsetup.ErrCancelled) || len(saved) != 4 {
		t.Errorf("don't save: %v, %q", err, saved)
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
	win32.SelectRange(e.edit.Field(), 4, 7)
	win32.ReplaceSelection(e.edit.Field(), "2")
	pressButton(t, m, "Save")
	pump(t, m, func() bool { return m.page.title == testPassword.Title })
	if win32.IsEnabled(e.edit.HWND()) || win32.Style(e.edit.HWND())&win32.WS_VISIBLE != 0 {
		t.Error("the text is still there on the page of the password")
	}
	checkPage(t, m)
	pressButton(t, m, "Cancel")
	if m.page.editor != e || e.edit.Text() != "one\n2\n" {
		t.Errorf("after the password: %q", win32.Text(e.edit.Field()))
	}
	// Load again asks, because it replaces the text.
	asked := 0
	m.confirm = func(question) bool { asked++; return true }
	before := m.page
	m.command(idBody-1, 0)
	pump(t, m, func() bool { return m.page != before })
	if asked != 1 || e.edit.Text() != "new\n" || e.edit.Changed() {
		t.Errorf("load again: %d questions, %q", asked, win32.Text(e.edit.Field()))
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
