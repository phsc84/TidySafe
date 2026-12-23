package pcgui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/pcgui/guitest"
	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
	"github.com/phsc84/tidysafe/internal/pcsetup"
)

// testWindow is a maintenance window on the test's thread; it is not shown in the foreground.
func testWindow(t *testing.T) *maintenance {
	t.Helper()
	guitest.Thread(t)
	if err := initThread(); err != nil {
		t.Fatal(err)
	}
	m, err := newMaintenance(RequestMacUpdate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.w.destroy)
	return m
}

// pump handles messages until done, at most 10 s.
func pump(t *testing.T, m *maintenance, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	win32.SetTimer(m.w.hwnd, 99, 20) // wakes GetMessage up
	defer win32.KillTimer(m.w.hwnd, 99)
	timeout := false
	if err := loop(m.preview, func() bool {
		m.watchFocus()
		timeout = time.Now().After(deadline)
		return timeout || done()
	}); err != nil {
		t.Fatal(err)
	}
	if timeout {
		t.Fatal("the window did not get there in 10 s")
	}
}

// start runs a call of the UI in another goroutine and waits until its page is shown.
func start[T any](t *testing.T, m *maintenance, f func(pcsetup.UI) T) chan T {
	t.Helper()
	before, c := m.page, make(chan T, 1)
	go func() { c <- f(pageUI{m}) }()
	pump(t, m, func() bool { return m.page != before })
	return c
}

func wait[T any](t *testing.T, m *maintenance, c chan T) T {
	t.Helper()
	var v T
	pump(t, m, func() bool {
		select {
		case v = <-c:
			return true
		default:
			return false
		}
	})
	return v
}

func key(m *maintenance, vk uintptr) {
	h := win32.Focus()
	if h == 0 {
		h = m.w.hwnd
	}
	win32.PostMessage(h, win32.WM_KEYDOWN, vk, 0) //nolint:errcheck // a test
}

var testPassword = pcsetup.PasswordPage{Title: "Sign in to the Mac", Text: "To install the update, TidySafe needs your Mac password.",
	Facts: []pcsetup.Fact{{Name: "Mac", Value: "192.0.2.10"}, {Name: "User", Value: "admin"}}, Label: "Password",
	Note: "It is used for this run only and never saved.", Button: "Sign in", Problem: "The Mac did not accept this password. Try again."}

var testOverview = pcsetup.OverviewPage{Title: "Update TidySafe on the Mac",
	Facts:   []pcsetup.Fact{{Name: "On the Mac", Value: "21 Dec 2026, 18:40"}, {Name: "This app", Value: "22 Dec 2026, 21:01"}},
	Warning: "Installing would be a step back. Better use the newer tidysafe-pc.exe.",
	New: []string{"TidySafe is replaced by the version of 22 December", "Mode: dry run → supervised. Nothing is filed without your approval",
		"TidySafe gets write access to 7 folders in the archive, which are named in the settings under archive_folders and which already exist on the disk"},
	Same: []string{"The user tidysafe", "The firewall", "The language model"}, Names: []string{"Account: Example", "Client: Example"},
	Notes: []string{"The Mac goes to sleep when it is idle: then TidySafe does not work."}, Text: "TidySafe is stopped for a few minutes meanwhile. Your documents are not changed.",
	Button: "Install"}

var testDisk = pcsetup.ChoicePage{Title: "The Mac has to allow access to the disk", Primary: 1, Buttons: []string{"Stop", "Check again"},
	Blocks: []pcsetup.Block{{Text: "Please do this at the Mac's screen. The right page of System Settings is open there if you are logged in."},
		{Kind: pcsetup.BlockStep, Text: "Find tidysafe in the list and switch it on. Already on? Switch it off and on again."},
		{Kind: pcsetup.BlockStep, Text: "Not in the list? Press +, then Cmd+Shift+G, enter this path and choose Open:"},
		{Kind: pcsetup.BlockCode, Text: "/usr/local/bin/tidysafe"}, {Kind: pcsetup.BlockWarning, Text: "A warning."}, {Kind: pcsetup.BlockFact, Name: "Name", Text: "Value"}}}

var testResult = pcsetup.ResultPage{Kind: pcsetup.ResultIncomplete, Title: "The installation is not complete",
	Text:  []string{"The model could not be loaded.", "TidySafe does not run on the Mac at the moment.", "No document was changed. Installing again continues."},
	Notes: []string{"The connection from this PC does not work yet: no answer."}, Details: "raw", Again: "Try again"}

func testProgress(stop func()) pcsetup.ProgressPage {
	return pcsetup.ProgressPage{Title: "Installing on the Mac", StopText: "Really?", Stop: stop,
		Details: func() string { return strings.Repeat("== Prepare the Mac\n  ok: a line of the output\n", 30) },
		Steps:   append([]pcsetup.InstallStep{{ID: "copy", Title: "Copy TidySafe to the Mac"}}, pcsetup.InstallSteps...)}
}

// checkPage finds text that is cut off, controls outside the window and controls Tab does not reach.
func checkPage(t *testing.T, m *maintenance) {
	t.Helper()
	f := m.w.theme.Fonts
	stops := guitest.TabStops(m.w.hwnd)
	for _, st := range []*stack{m.headSt, m.bodySt, m.footSt} {
		for _, r := range st.rows {
			if r.hidden {
				continue
			}
			for _, c := range r.cells {
				if c.hwnd == 0 {
					continue
				}
				size, text := win32.ClientRect(c.hwnd), win32.Text(c.hwnd)
				class := win32.Class(c.hwnd)
				switch class {
				case "Static":
					if h := f.MeasureWrapped(text, c.style, size.Width()); text != "" && h > size.Height() {
						t.Errorf("%q is cut off: %d of %d px high", text, size.Height(), h)
					}
					for _, word := range strings.Fields(text) {
						if w, _ := f.Measure(word, c.style); w > size.Width() {
							t.Errorf("%q is cut off: %q needs %d of %d px", text, word, w, size.Width())
						}
					}
				case "Button":
					if w, _ := f.Measure(plainText(text), c.style); w > size.Width() {
						t.Errorf("button %q is cut off", text)
					}
				}
				if (class == "Button" || class == "Edit") && win32.IsEnabled(c.hwnd) && !slices.Contains(stops, c.hwnd) {
					t.Errorf("Tab does not reach %s %q", class, text)
				}
				if a, b := win32.WindowRect(c.hwnd), win32.WindowRect(win32.Parent(c.hwnd)); a.Left < b.Left || a.Right > b.Right {
					t.Errorf("%s %q sticks out of the window", class, text)
				}
			}
		}
	}
	if len(stops) == 0 {
		t.Error("nothing to reach with Tab")
	}
}

func openExpanders(m *maintenance) {
	for _, h := range guitest.TabStops(m.w.hwnd) {
		if win32.Class(h) == "TidySafeExpander" {
			win32.SendMessage(h, win32.WM_KEYDOWN, win32.VK_RETURN, 0)
		}
	}
}

// Every page at 100, 150 and 200 %: no text is cut off and Tab reaches every control (§23.5).
func TestMaintenancePages(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	m := testWindow(t)
	t.Cleanup(cancel)
	pages := []struct {
		name string
		show func(ui pcsetup.UI)
	}{
		{"password", func(ui pcsetup.UI) { ui.Password(ctx, testPassword) }},
		{"overview", func(ui pcsetup.UI) { ui.Overview(ctx, testOverview) }},
		{"disk", func(ui pcsetup.UI) { ui.Choose(ctx, testDisk) }},
		{"result", func(ui pcsetup.UI) { ui.Result(ctx, testResult) }},
		{"progress", func(ui pcsetup.UI) {
			p := ui.Progress(testProgress(func() {}))
			p.Begin("prepare")
			p.OK("The Mac is ready")
			p.Begin("access")
			p.Warn("One folder is missing: it is created when the first document is filed there.")
			p.Begin("model")
			p.Info("3.1 GB downloaded")
		}},
	}
	for _, pg := range pages {
		for _, dpi := range []widget.Scale{96, 144, 192} {
			// No t.Run: it uses another thread, and windows belong to the thread that made them.
			{
				t.Logf("%s at %d %%", pg.name, dpi*100/96)
				m.w.setScale(dpi)
				win32.SetWindowPos(m.w.hwnd, win32.WindowRectForClient(win32.Rect{Right: dpi.Px(760), Bottom: dpi.Px(560)}, frameStyle, frameEx, 96))
				before := m.page
				go pg.show(pageUI{m})
				pump(t, m, func() bool { return m.page != before })
				end := time.Now().Add(100 * time.Millisecond)
				pump(t, m, func() bool { return time.Now().After(end) })
				win32.ShowWindow(m.w.hwnd, win32.SW_SHOWNORMAL)
				checkPage(t, m)
				guitest.Shot(t, m.w.hwnd, fmt.Sprintf("%s-%d", pg.name, dpi))
				openExpanders(m)
				checkPage(t, m)
				guitest.Shot(t, m.w.hwnd, fmt.Sprintf("%s-open-%d", pg.name, dpi))
			}
		}
	}
}

func TestPasswordIsReadOnce(t *testing.T) {
	m := testWindow(t)
	type result struct {
		b   []byte
		err error
	}
	call := func(ui pcsetup.UI) result {
		b, err := ui.Password(context.Background(), testPassword)
		return result{b, err}
	}
	c := start(t, m, call)
	field := m.page.focus()
	m.command(idFirstButton+1, 0) // empty: nothing happens
	if len(c) != 0 {
		t.Fatal("an empty password was accepted")
	}
	win32.SetText(field, "p@ss wörd")
	m.command(idFirstButton+1, 0)
	if r := wait(t, m, c); r.err != nil || string(r.b) != "p@ss wörd" {
		t.Errorf("password %q, %v", r.b, r.err)
	}
	if got := win32.Text(field); got != "" {
		t.Errorf("the field still holds %q", got)
	}
	c = start(t, m, call)
	field = m.page.focus()
	win32.SetText(field, "secret")
	m.w.onClose()
	if r := wait(t, m, c); !errors.Is(r.err, pcsetup.ErrCancelled) {
		t.Errorf("closing the window: %v", r.err)
	}
	if got := win32.Text(field); got != "" {
		t.Errorf("after Cancel the field still holds %q", got)
	}
}

// Enter on the overview does nothing until the user has moved to the button (C82).
func TestOverviewStrayEnter(t *testing.T) {
	m := testWindow(t)
	win32.ShowWindow(m.w.hwnd, win32.SW_SHOWNORMAL)
	call := func(ui pcsetup.UI) error { return ui.Overview(context.Background(), testOverview) }
	c := start(t, m, call)
	for range 3 {
		key(m, win32.VK_RETURN)
	}
	end := time.Now().Add(200 * time.Millisecond)
	pump(t, m, func() bool { return time.Now().After(end) })
	if len(c) != 0 {
		t.Fatal("a stray Enter answered the overview")
	}
	if r := win32.SendMessage(m.w.hwnd, win32.DM_GETDEFID, 0, 0); r != 0 {
		t.Errorf("the overview has a default button: %x", r)
	}
	m.command(idFirstButton+1, 0)
	if err := wait(t, m, c); err != nil {
		t.Errorf("Install: %v", err)
	}
	c = start(t, m, call)
	win32.PostMessage(m.w.hwnd, win32.WM_COMMAND, win32.IDCANCEL, 0) //nolint:errcheck // what Esc sends
	if err := wait(t, m, c); !errors.Is(err, pcsetup.ErrCancelled) {
		t.Errorf("Esc: %v", err)
	}
}

func TestResultAnswers(t *testing.T) {
	m := testWindow(t)
	call := func(ui pcsetup.UI) pcsetup.Action {
		a, err := ui.Result(context.Background(), testResult)
		if err != nil {
			t.Error(err)
		}
		return a
	}
	c := start(t, m, call)
	if m.page.primary != 1 || win32.SendMessage(m.w.hwnd, win32.DM_GETDEFID, 0, 0) != win32.DC_HASDEFID<<16|(idFirstButton+1) {
		t.Error("Try again is not the default button")
	}
	m.command(idFirstButton+1, 0)
	if a := wait(t, m, c); a != pcsetup.ActionAgain {
		t.Errorf("Try again: %v", a)
	}
	c = start(t, m, call)
	m.w.onClose()
	if a := wait(t, m, c); a != pcsetup.ActionClose {
		t.Errorf("close button: %v", a)
	}
}

func TestProgressSteps(t *testing.T) {
	m := testWindow(t)
	stopped := 0
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	c := start(t, m, func(ui pcsetup.UI) *progress { return ui.Progress(testProgress(func() { stopped++ })).(*progress) })
	p := <-c
	settle := func() {
		done := false
		m.w.post(func() { done = true })
		pump(t, m, func() bool { return done })
	}
	m.w.post(func() { p.now = func() time.Time { return now } })
	p.Begin("copy")
	p.Begin("program")
	p.OK("Installed")
	settle()
	state := func(id string) string {
		for _, s := range p.steps {
			if s.def.ID == id {
				_, _, w := s.look(m.w.theme.Palette)
				return w + "|" + win32.Text(s.note)
			}
		}
		return "?"
	}
	expect := func(want map[string]string) {
		t.Helper()
		for id, w := range want {
			if got := state(id); got != w {
				t.Errorf("%s: %q, want %q", id, got, w)
			}
		}
	}
	expect(map[string]string{"copy": "Done|", "prepare": "Not needed|not needed", "program": "Running|Installed", "access": "Open|"})
	now = now.Add(48 * time.Second)
	p.tick()
	expect(map[string]string{"program": "Running|Installed, 0:48"})
	p.Warn("A note")
	p.Begin("access")
	settle()
	expect(map[string]string{"program": "Warning|A note", "access": "Running|"})

	m.confirm = func(string) bool { return false }
	m.w.onClose()
	if stopped != 0 {
		t.Error("stopped without the user's yes")
	}
	if win32.SendMessage(m.w.hwnd, win32.WM_QUERYENDSESSION, 0, 0) != 0 {
		t.Error("Windows may end the session during the installation")
	}
	m.confirm = func(string) bool { return true }
	m.w.onClose()
	if stopped != 1 {
		t.Errorf("stopped %d times", stopped)
	}
	p.Fail()
	settle()
	expect(map[string]string{"access": "Failed|failed"})
}

// A run in the window from start to end: the window closes when the run returns.
func TestMaintainRun(t *testing.T) {
	guitest.Thread(t)
	if err := initThread(); err != nil {
		t.Fatal(err)
	}
	m, err := newMaintenance(RequestMacUpdate)
	if err != nil {
		t.Fatal(err)
	}
	want := errors.New("the end")
	if err := m.run(func(ctx context.Context, ui pcsetup.UI) error {
		ui.Progress(pcsetup.ProgressPage{Title: "Signing in", Steps: []pcsetup.InstallStep{{ID: "login", Title: "Connect"}}}).Begin("login")
		m.w.post(m.cancel) // the close button ends the run
		<-ctx.Done()
		return want
	}); !errors.Is(err, want) {
		t.Errorf("run: %v", err)
	}
	if len(handlers) != 0 {
		t.Errorf("%d windows left", len(handlers))
	}
}
