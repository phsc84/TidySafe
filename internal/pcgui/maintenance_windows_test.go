package pcgui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/pcsetup"

	"github.com/phsc84/safekit/guitest"
	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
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
	Notes: []string{"The connection from this PC does not work yet: no answer."}, Details: "raw", Again: "Try again",
	Track: &pcsetup.Track{Title: "Setting up TidySafe", Steps: testProgress(nil).Steps, Groups: testProgress(nil).Groups, Show: func(p pcsetup.Progress) {
		p.Begin("copy")
		p.Begin("program")
		p.Warn("One folder is missing: it is created when the first document is filed there.")
		p.Begin("model")
		p.Info("3.1 GB downloaded")
		p.Fail()
	}}}

var testReady = pcsetup.ResultPage{Kind: pcsetup.ResultDone, Title: "TidySafe is ready", Open: true, Details: "raw",
	Done: []string{"TidySafe runs supervised: nothing is filed without your approval.",
		"TidySafe runs in the tray, starts when you log on, and has a shortcut on the desktop and in the Start menu.",
		"A test notification has just been shown. If you did not see it, look in Windows under Settings, System, Notifications."},
	Track: &pcsetup.Track{Title: "Setting up TidySafe", Steps: testProgress(nil).Steps, Groups: testProgress(nil).Groups, Show: func(p pcsetup.Progress) {
		for _, s := range testProgress(nil).Steps {
			p.Begin(s.ID)
		}
		p.Done()
	}}}

func testProgress(stop func()) pcsetup.ProgressPage {
	return pcsetup.ProgressPage{Title: "Setting up TidySafe", StopText: "Really?", Stop: stop,
		Groups:  map[string]string{"copy": "The Mac", "windows": "Finish"},
		Details: func() string { return strings.Repeat("== Prepare the Mac\n  ok: a line of the output\n", 30) },
		Steps:   append([]pcsetup.InstallStep{{ID: "copy", Title: "Copy TidySafe to the Mac"}}, append(slices.Clone(pcsetup.InstallSteps), pcsetup.InstallStep{ID: "windows", Title: "Set up Windows"})...)}
}

var testForm = pcsetup.FormPage{Title: "Your Mac", Text: "TidySafe connects to the Mac on which your documents are filed.", Button: "Next",
	Note: "The address and the key of the Mac are saved on this PC once you have confirmed that it is your Mac.",
	Fields: []pcsetup.FormField{{ID: "host", Label: "Address", Hint: "The IP address or the name of the Mac, e.g. 192.0.2.10"},
		{ID: "user", Label: "User", Value: "A b", Hint: "The short name of your administrator on the Mac. Terminal on the Mac shows it with: whoami", Check: func(v string) string {
			if v == "" || strings.Contains(v, " ") {
				return "This is not a short name. It has small letters and digits, no spaces."
			}
			return ""
		}}}}

var testUninstall = pcsetup.FormPage{Title: "Remove TidySafe from the Mac and this PC", Button: "Next", Careful: true, Text: "Next, the Mac asks for your password and shows what will be removed. Nothing is removed before you agree there.",
	Blocks: []pcsetup.Block{{Text: "This removes the programs, settings, keys, hidden users, access rights and the language model."},
		{Kind: pcsetup.BlockWarning, Text: "It also deletes the journal, the only record of what TidySafe filed, and when. This cannot be undone."}},
	Fields: []pcsetup.FormField{{ID: "history", Label: "Save the history first, in a folder on the Mac (journal, rules, settings)", Box: true},
		{ID: "tools", Label: "Also remove Ollama, Poppler and Tesseract, if no other program needs them", Box: true}}}

var testUpdate = pcsetup.ChoicePage{Title: "Update TidySafe on this PC", Primary: 1, Cancel: -1, Buttons: []string{"Cancel", "Update"}, Blocks: []pcsetup.Block{
	{Kind: pcsetup.BlockFact, Name: "Program", Text: `C:\Program Files\TidySafe`}, {Kind: pcsetup.BlockFact, Name: "Settings", Text: `C:\Users\me\AppData\Local\TidySafe`},
	{Kind: pcsetup.BlockFact, Name: "Current version", Text: "23 December 2026, 22:36"}, {Kind: pcsetup.BlockFact, Name: "New version", Text: "24 December 2026, 04:08"},
	{Text: "Update replaces the program."}}}

var testRemove = pcsetup.ChoicePage{Title: "Remove TidySafe", Primary: -1, Buttons: []string{"Cancel", "Only this PC…", "The Mac and this PC…"}, Blocks: []pcsetup.Block{
	{Text: "Your documents are never deleted, whatever you choose."},
	{Kind: pcsetup.BlockFact, Name: "Only this PC", Text: "The app goes from this PC. TidySafe on the Mac goes on filing, and other PCs can still use it."},
	{Kind: pcsetup.BlockFact, Name: "The Mac and this PC", Text: "TidySafe goes completely. Nothing files your documents any more."}}}

var testRemoved = pcsetup.ResultPage{Kind: pcsetup.ResultDone, Title: "TidySafe is removed", Done: []string{"The app is removed from this PC."},
	Kept: []string{"Documents that TidySafe had not filed (3): /Volumes/Data/TidySafe – not filed"}, Save: "line 1\nline 2\n",
	Todo: []string{"At the Mac's screen, in System Settings, Privacy & Security, Full Disk Access: select tidysafe and remove it with the minus button.",
		`TidySafe still runs on the Mac. To remove it there, enter this in PowerShell: ssh -t admin@192.0.2.10 "sudo bash ~/tidysafe-install/uninstall.sh"`}}

var testFingerprint = pcsetup.ChoicePage{Title: "The Mac's identity has changed", Primary: -1, Cancel: -1, Buttons: []string{"They differ", "Both are the same"}, Blocks: []pcsetup.Block{
	{Kind: pcsetup.BlockWarning, Text: "The Mac at 192.0.2.10 shows another key than the one this PC knows. That is expected after the Mac was reinstalled or replaced. Otherwise somebody may be between this PC and the Mac."},
	{Text: "Shown by the Mac now:"}, {Kind: pcsetup.BlockMono, Text: "SHA256: abcd efgh ijkl mnop qrst uvwx yzAB CDEF GHIJ KLMN OPQ"},
	{Text: "Compare it with the fingerprint at the Mac itself, not over the network. Open Terminal there and enter:"},
	{Kind: pcsetup.BlockCode, Text: "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub"}, {Kind: pcsetup.BlockBullet, Text: "runtime.mode"}}}

var testEdit = pcsetup.EditPage{Title: "Rules", Text: "These are the rules in force. TidySafe checks them before it saves them, and records every change.",
	Above: "The next free rule ID is r-0008.", Content: strings.Repeat("version: 1\nrules:\n  - id: r-0001\n    enabled: true\n", 20), Button: "Save",
	Check: func(_ context.Context, text string) pcsetup.EditAnswer {
		return pcsetup.EditAnswer{Problems: []pcsetup.Problem{{Line: 70, Text: "rules[3].category: the category rechnugen is not in the settings. Possible are the categories that stand there under categories"}, {Text: "no rules"}}}
	},
	Save: func(_ context.Context, text string) pcsetup.EditAnswer {
		return pcsetup.EditAnswer{Conflict: true, Text: "The rules were changed on the Mac while you were editing. Nothing was saved."}
	},
	Load: func(context.Context) (string, pcsetup.EditAnswer) {
		return "new\n", pcsetup.EditAnswer{Loaded: true, Good: true, Text: "This is the text on the Mac now."}
	}}

// checkPage finds text that is cut off, controls outside the window and controls Tab does not reach.
func checkPage(t *testing.T, m *maintenance) {
	t.Helper()
	f := m.w.theme.Fonts
	stops := guitest.TabStops(m.w.hwnd)
	stacks := []*stack{m.headSt, m.bodySt, m.footSt}
	if e := m.page.editor; e != nil {
		stacks = append(stacks, e.low)
		if r := win32.ClientRect(e.edit.Field()); r.Height() < m.w.theme.Scale.Px(60) || !slices.Contains(stops, e.edit.Field()) {
			t.Errorf("the text field is %d px high; reached with Tab: %v", r.Height(), slices.Contains(stops, e.edit.Field()))
		}
	}
	for _, st := range stacks {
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
		if win32.Class(h) == "SafekitExpander" {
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
		{"form", func(ui pcsetup.UI) { ui.Form(ctx, testForm) }},
		{"uninstall", func(ui pcsetup.UI) { ui.Form(ctx, testUninstall) }},
		{"remove", func(ui pcsetup.UI) { ui.Choose(ctx, testRemove) }},
		{"removed", func(ui pcsetup.UI) { ui.Result(ctx, testRemoved) }},
		{"fingerprint", func(ui pcsetup.UI) { ui.Choose(ctx, testFingerprint) }},
		{"password", func(ui pcsetup.UI) { ui.Password(ctx, testPassword) }},
		{"overview", func(ui pcsetup.UI) { ui.Overview(ctx, testOverview) }},
		{"disk", func(ui pcsetup.UI) { ui.Choose(ctx, testDisk) }},
		{"update", func(ui pcsetup.UI) { ui.Choose(ctx, testUpdate) }},
		{"result", func(ui pcsetup.UI) { ui.Result(ctx, testResult) }},
		{"ready", func(ui pcsetup.UI) { ui.Result(ctx, testReady) }},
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
				resize(t, m.w, dpi, 760, 560)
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

// A step whose text gets shorter moves the steps below it: nothing of their old places stays on the screen.
func TestProgressLeavesNoTraces(t *testing.T) {
	m := testWindow(t)
	win32.ShowWindow(m.w.hwnd, win32.SW_SHOWNORMAL)
	settle := func() { // until the screen stays the same, which takes longer on a busy PC
		var last []byte
		for range 20 {
			end := time.Now().Add(150 * time.Millisecond)
			pump(t, m, func() bool { return time.Now().After(end) })
			now, _ := guitest.Screen(m.w.hwnd)
			if slices.Equal(now, last) {
				return
			}
			last = now
		}
	}
	before := m.page
	p := pageUI{m}.Progress(testProgress(func() {}))
	pump(t, m, func() bool { return m.page != before })
	p.Begin("prepare")
	settle()
	for i, info := range []string{strings.Repeat("a long text that needs more than one line ", 4), "short", strings.Repeat("long again ", 12), "short"} {
		p.Info(info)
		settle()
		got, width := guitest.Screen(m.w.hwnd)
		win32.RedrawAll(m.w.hwnd)
		want, _ := guitest.Screen(m.w.hwnd)
		for j := range got {
			if got[j] != want[j] {
				t.Errorf("text %d: the screen differs from a new painting at (%d, %d)", i, j/4%width, j/4/width)
				break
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

// Enter on the overview installs, but not the Enter that is still held down from the page before (C262).
func TestOverviewEnter(t *testing.T) {
	m := testWindow(t)
	win32.ShowWindow(m.w.hwnd, win32.SW_SHOWNORMAL)
	c := start(t, m, func(ui pcsetup.UI) error { return ui.Overview(context.Background(), testOverview) })
	for range 3 {
		win32.PostMessage(win32.Focus(), win32.WM_KEYDOWN, win32.VK_RETURN, keyRepeat) //nolint:errcheck // a test
	}
	end := time.Now().Add(200 * time.Millisecond)
	pump(t, m, func() bool { return time.Now().After(end) })
	if len(c) != 0 {
		t.Fatal("an Enter that was held down answered the overview")
	}
	key(m, win32.VK_RETURN)
	if err := wait(t, m, c); err != nil {
		t.Errorf("Enter: %v", err)
	}
}

// Enter on a careful overview does nothing until the user has moved to the button (C82).
func TestOverviewStrayEnter(t *testing.T) {
	m := testWindow(t)
	win32.ShowWindow(m.w.hwnd, win32.SW_SHOWNORMAL)
	careful := testOverview
	careful.Careful = true
	call := func(ui pcsetup.UI) error { return ui.Overview(context.Background(), careful) }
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

// The last page of a removal can be saved, because the app is gone afterwards (§20.3.3).
func TestSaveResult(t *testing.T) {
	m := testWindow(t)
	start(t, m, func(ui pcsetup.UI) error { _, err := ui.Result(t.Context(), testRemoved); return err })
	path, ok := filepath.Join(t.TempDir(), "a.txt"), false
	m.saveAs = func(win32.HWND, string, string) (string, bool, error) { return path, ok, nil }
	m.page.left.press()
	if _, err := os.Stat(path); err == nil || win32.Text(m.page.left.hwnd) != "Save as text…" {
		t.Error("saved although canceled")
	}
	ok = true
	m.page.left.press()
	if b, _ := os.ReadFile(path); string(b) != "line 1\r\nline 2\r\n" || win32.Text(m.page.left.hwnd) != "Saved" {
		t.Errorf("%q, button %q", b, win32.Text(m.page.left.hwnd))
	}
}

// The result stands below the steps, which are all shown, and is in view at once (C142).
func TestResultBelowSteps(t *testing.T) {
	m := testWindow(t)
	resize(t, m.w, m.w.theme.Scale, 760, 420)
	win32.ShowWindow(m.w.hwnd, win32.SW_SHOWNORMAL)
	for _, r := range []pcsetup.ResultPage{testReady, testResult} {
		start(t, m, func(ui pcsetup.UI) error { _, err := ui.Result(t.Context(), r); return err })
		if got := win32.Text(m.headSt.rows[0].cells[0].hwnd); got != "Setting up TidySafe" {
			t.Errorf("the page has the title %q", got)
		}
		var texts []string
		checks := 0
		for _, row := range m.bodySt.rows {
			if row.hidden {
				t.Error("a row is hidden")
			}
			for _, c := range row.cells {
				texts = append(texts, win32.Text(c.hwnd))
			}
			if len(row.cells) == 2 && win32.Class(row.cells[0].hwnd) == "SafekitIcon" && slices.Contains(r.Done, texts[len(texts)-1]) {
				checks++
			}
		}
		if checks != len(r.Done) {
			t.Errorf("%d of %d lines have a check mark: %q", checks, len(r.Done), texts)
		}
		if last := slices.Index(texts, "Set up Windows"); last < 0 || last > slices.Index(texts, r.Title) {
			t.Errorf("the result is not below the steps: %q", texts)
		}
		title, view := win32.WindowRect(m.page.start()), win32.WindowRect(m.body.HWND())
		if win32.Text(m.page.start()) != r.Title || title.Top < view.Top || title.Bottom > view.Bottom || m.body.ScrollOffset() == 0 {
			t.Errorf("%q is not scrolled into view", r.Title)
		}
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

	m.confirm = func(question) bool { return false }
	m.w.onClose()
	if stopped != 0 {
		t.Error("stopped without the user's yes")
	}
	if win32.SendMessage(m.w.hwnd, win32.WM_QUERYENDSESSION, 0, 0) != 0 {
		t.Error("Windows may end the session during the installation")
	}
	m.confirm = func(question) bool { return true }
	m.w.onClose()
	if stopped != 1 {
		t.Errorf("stopped %d times", stopped)
	}
	p.Fail()
	settle()
	expect(map[string]string{"access": "Failed|failed"})
	// The same step once more starts afresh (C140).
	p.Begin("program")
	p.End()
	settle()
	expect(map[string]string{"program": "Done|", "access": "Failed|failed"})
}

// In a low window the running step comes into view (C140).
func TestProgressFollowsStep(t *testing.T) {
	m := testWindow(t)
	resize(t, m.w, m.w.theme.Scale, 760, 300)
	win32.ShowWindow(m.w.hwnd, win32.SW_SHOWNORMAL)
	p := <-start(t, m, func(ui pcsetup.UI) *progress { return ui.Progress(testProgress(func() {})).(*progress) })
	for _, id := range []string{"windows", "copy"} {
		p.Begin(id)
		done := false
		m.w.post(func() { done = true })
		pump(t, m, func() bool { return done })
		r, view := win32.WindowRect(p.running().note), win32.WindowRect(m.body.HWND())
		if p.running().def.ID != id || r.Top < view.Top || r.Bottom > view.Bottom {
			t.Errorf("%s is at %d to %d, the content at %d to %d", id, r.Top, r.Bottom, view.Top, view.Bottom)
		}
	}
	if m.body.ScrollTo(1000); m.body.ScrollOffset() == 0 {
		t.Error("the window was not low")
	}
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
