package pcgui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

func ruleShown(t *testing.T) (*session, *fakeMac, *fakeFront, *newRulePage) {
	t.Helper()
	s, m, _, f := started(t)
	m.set(func() {
		m.answer[rv1+"/rule"], m.answer[rv1+"/rule/check"], m.answer["/v1/rules/r-0009"] = "rule_draft", "rule_draft", "rule"
	})
	s.goTo(wire.Target{Page: view.PageNewRule, ID: "rv-000001"})
	f.until(t, "the rule", s.page.loaded)
	return s, m, f, s.page.(*newRulePage)
}

// Only the rule that was checked is created, and only after what would change was looked at.
func TestCreateRule(t *testing.T) {
	s, m, f, p := ruleShown(t)
	if !button(t, s, "create").Disabled {
		t.Fatal("Create although a document would be treated differently")
	}
	s.input("accept", "1", true)
	if button(t, s, "create").Disabled {
		t.Fatal("Create is not possible")
	}
	s.input("phrase:1", "Gas", false)
	if !button(t, s, "create").Disabled || !p.st.Stale || p.st.Accept || !button(t, s, "check").Primary {
		t.Fatalf("a rule that was not checked: %+v", p.st)
	}
	s.act(view.Act{Name: view.ActCreateRule})
	s.input("use:iban", "", true)
	s.input("order", "x", true)
	s.act(view.Act{Name: view.ActCheckRule})
	if f.focused != "order" || p.st.Errors["order"] == "" || m.count("POST "+rv1+"/rule/check") != 0 {
		t.Errorf("%q %v", f.focused, p.st.Errors)
	}
	s.input("order", "50", true)
	s.act(view.Act{Name: view.ActCheckRule})
	f.until(t, "the check", func() bool { return s.running == "" })
	if b := m.sent()[len(m.sent())-1]; !strings.Contains(b, `"use":["term:Rechnung"]`) || !strings.Contains(b, `"phrases":["Strom","Gas"]`) || !strings.Contains(b, `"order":50`) {
		t.Error(b)
	}
	s.input("accept", "1", true)
	m.set(func() {
		m.posted = `{"api":1,"shell":{},"page":{"message":"Done.","next":{"page":"rule","id":"r-0009"}}}`
	})
	s.act(view.Act{Name: view.ActCreateRule})
	f.until(t, "the rule's page", func() bool { return s.at.Page == wire.PageRule && s.page.loaded() })
	if m.count("POST "+rv1+"/rule") != 1 || s.message == nil {
		t.Errorf("%v", m.called())
	}
}

func TestRuleRefused(t *testing.T) {
	s, m, f, p := ruleShown(t)
	m.set(func() {
		m.fail["POST "+rv1+"/rule/check"] = &pcapp.Refused{Status: 422, Code: wire.CodeFields, Message: "No.", Fields: map[string]string{"phrase0": "not in the document"}}
	})
	s.act(view.Act{Name: view.ActCheckRule})
	f.until(t, "the refusal", func() bool { return s.running == "" })
	if f.focused != "phrase:0" || !p.st.Stale || s.message == nil {
		t.Errorf("%q %+v", f.focused, p.st)
	}
}

func TestPlainPages(t *testing.T) {
	s, m, a, f := started(t)
	for page, title := range map[string]string{wire.PageBin: "Bin", wire.PageRules: "Rules", wire.PageSettings: "Settings", wire.PageLog: "Log", wire.PageTechnical: "Log"} {
		s.goTo(wire.Target{Page: page})
		f.until(t, page, s.page.loaded)
		if got := s.screen().page; got.Title != title || len(got.Blocks) < 2 {
			t.Errorf("%s: %q, %d blocks", page, got.Title, len(got.Blocks))
		}
	}
	s.act(view.Act{Name: view.ActEditRules})
	s.act(view.Act{Name: view.ActEditSettings})
	s.act(view.Act{Name: view.ActRemove})
	if !slices.Equal(a.maintain, []Request{RequestEditRules, RequestEditSettings, RequestUninstall}) {
		t.Error(a.maintain)
	}
	s.goTo(wire.Target{Page: wire.PageTechnical, With: map[string]string{"event": "archive_added"}})
	f.until(t, "the filter", func() bool { return m.count("GET /v1/log/technical?event=archive_added") == 1 })
	if s.screen().nav != 5 {
		t.Error("Technical belongs to Log")
	}
	s.goTo(wire.Target{Page: "http://evil.example"})
	if s.at.Page != wire.PageTechnical {
		t.Error("an unknown page")
	}
}

func TestSave(t *testing.T) {
	s, m, _, f, _ := waitingShown(t, "waiting")
	s.act(view.Act{Name: view.ActSave}) // canceled
	if s.running != "" {
		t.Fatal("canceled")
	}
	f.saved = filepath.Join(t.TempDir(), "a.pdf")
	s.act(view.Act{Name: view.ActSave})
	f.until(t, "the file", func() bool { return s.running == "" })
	if b, err := os.ReadFile(f.saved); string(b) != "content" || !strings.HasPrefix(s.message.Text, "Saved as ") {
		t.Errorf("%q %v %+v", b, err, s.message)
	}
	if m.count("FILE /v1/documents/"+strings.Repeat("a", 64)+"/original") != 1 {
		t.Error(m.called())
	}
	s.goTo(wire.Target{Page: wire.PageDocuments})
	f.until(t, "Documents", s.page.loaded)
	s.page.(*documentsPage).filter.Q = "muster"
	f.saved = filepath.Join(t.TempDir(), "a.csv")
	s.act(view.Act{Name: view.ActCSV})
	f.until(t, "the table", func() bool { return s.running == "" })
	calls := m.called()
	if last := calls[len(calls)-1]; !strings.HasPrefix(last, "FILE /v1/documents.csv?") || !strings.Contains(last, "q=muster") {
		t.Error(last)
	}
	f.saved = filepath.Join(t.TempDir(), "missing", "a.csv")
	s.act(view.Act{Name: view.ActCSV})
	f.until(t, "the failure", func() bool { return s.running == "" })
	if s.message.Tone != wire.ToneWarning || s.message.Details == "" {
		t.Errorf("%+v", s.message)
	}
}

// The path comes from the Mac: the user agrees once to the folder, and nothing outside is opened.
func TestOpenFolder(t *testing.T) {
	s, _, a, f := started(t)
	open := func(root, full string) { s.act(view.Act{Name: view.ActOpenFolder, Arg: full, Root: root}) }
	opened := func(n int) func() bool { return func() bool { return len(f.shown()) == n } }
	f.yes = false
	open(`M:\Archiv`, `M:\Archiv\a.pdf`) // a drive letter needs no question (C207)
	f.until(t, "a folder on a drive", opened(1))
	open(`\\nas\Archiv`, `\\nas\Archiv\a.pdf`)
	if len(f.asked) != 1 || a.settings.ArchiveFolder != "" || len(f.shown()) != 1 {
		t.Fatalf("%v %q", f.asked, a.settings.ArchiveFolder)
	}
	f.yes = true
	open(`\\nas\Archiv`, `\\nas\Archiv\a.pdf`)
	open(`\\nas\Archiv`, `\\nas\Archiv\b.pdf`)
	f.until(t, "three folders", opened(3))
	if len(f.asked) != 2 || a.settings.ArchiveFolder != `\\nas\Archiv` {
		t.Errorf("%v %q", f.asked, a.settings.ArchiveFolder)
	}
	for _, p := range []string{`\\evil\x\a.pdf`, `M:\Archiv\..\a.pdf`, `M:\Archiv\a.pdf:x`} {
		s.message = nil
		open(`M:\Archiv`, p)
		if s.message == nil {
			t.Errorf("%q is opened", p)
		}
	}
	open(`\\other\share`, `\\other\share\a.pdf`)
	if len(f.asked) != 3 || a.settings.ArchiveFolder != `\\other\share` {
		t.Errorf("another root is not asked for: %v", f.asked)
	}
	f.failOpen(errors.New("not found"))
	s.message = nil
	open(`\\other\share`, `\\other\share\a.pdf`)
	f.until(t, "the message", func() bool { return s.message != nil })
}

// A click on a column of Rules or Categories asks the Mac for the order (C139).
func TestSortPlainPages(t *testing.T) {
	s, m, _, f := started(t)
	click := func(table, column, want string) {
		t.Helper()
		s.input(inputSort+table, column, true)
		f.until(t, want, func() bool { return m.count("GET "+want) == 1 })
	}
	answer := func(path, page string) {
		m.set(func() { m.answer[path] = `{"api":1,"shell":{},"page":` + page + `}` })
	}
	answer("/v1/rules", `{"sort":"order","desc":false,"rows":[{"id":"r-0001"}]}`)
	s.goTo(wire.Target{Page: wire.PageRules})
	f.until(t, "Rules", s.page.loaded)
	click("rules", "order", "/v1/rules?desc=1&sort=order") // the order in force: turned
	answer("/v1/rules", `{"sort":"used","desc":true,"rows":[{"id":"r-0001"}]}`)
	click("rules", "used", "/v1/rules?desc=1&sort=used") // the most used first
	f.until(t, "the arrow", func() bool {
		for _, b := range s.screen().page.Blocks {
			if b, ok := b.(view.Table); ok {
				return b.Sort == "used" && b.Desc
			}
		}
		return false
	})
	s.act(view.Act{Name: view.ActReveal}) // the order stays
	f.until(t, "the IBANs", func() bool { return m.count("GET /v1/rules?desc=1&reveal=1&sort=used") == 1 })

	answer("/v1/settings", `{"sort":"order","desc":false}`)
	s.goTo(wire.Target{Page: wire.PageSettings})
	f.until(t, "Settings", s.page.loaded)
	click("categories", "label", "/v1/settings?desc=0&sort=label")
}

// The folder for documents moved back is chosen in Settings, and Downloads is one click away (C231).
func TestMoveBackFolder(t *testing.T) {
	s, _, a, f := started(t)
	f.down = `C:\Users\me\Downloads`
	s.goTo(wire.Target{Page: view.PagePC})
	shown := func(want string, chosen bool) {
		t.Helper()
		var text string
		view.Walkthrough(s.screen().page.Blocks, func(b view.Block) {
			if b, ok := b.(view.Facts); ok && b.ID == "pc" {
				text = b.Rows[0].Text
			}
		})
		back := slices.ContainsFunc(view.ButtonsOf(s.screen().page.Blocks), func(b view.Button) bool { return b.Act.Name == view.ActMoveBackDefault })
		if text != want || back != chosen {
			t.Errorf("%q, way back %v", text, back)
		}
	}
	shown(f.down, false)
	s.act(button(t, s, "move_back").Act) // cancelled
	if a.settings.MoveBackFolder != "" || f.start != f.down {
		t.Errorf("%q, began in %q", a.settings.MoveBackFolder, f.start)
	}
	f.picked = `C:\Users\me\iCloudDrive\Downloads`
	s.act(button(t, s, "move_back").Act)
	shown(f.picked, true)
	s.act(button(t, s, "move_back_default").Act)
	shown(f.down, false)

	a.saveErr = pcapp.ErrPath
	s.act(button(t, s, "move_back").Act)
	shown(f.down, false)
	if s.message == nil || !strings.HasPrefix(s.message.Text, "Nothing was changed.") {
		t.Errorf("%+v", s.message)
	}
	a.saveErr = errors.New("disk full")
	s.act(button(t, s, "move_back").Act)
	shown(f.picked, true)
	if s.message == nil || !strings.Contains(s.message.Text, "until TidySafe is closed") {
		t.Errorf("%+v", s.message)
	}
}

// The settings of this PC are changed in the window, without the Mac (C232).
func TestPCSettings(t *testing.T) {
	s, m, a, _ := started(t)
	s.link = pcapp.Link{State: pcapp.LinkOffline}
	s.goTo(wire.Target{Page: wire.PageSettings})
	calls := len(m.called())
	if s.page.loaded() || s.screen().middle == "" {
		t.Fatal("the way to this PC has to be there before the Mac has answered")
	}
	s.act(button(t, s, "pc").Act)
	c := s.screen()
	if s.at.Page != view.PagePC || c.nav != 4 || c.middle != "" || len(c.page.Blocks) < 5 {
		t.Fatalf("%+v: entry %d, %q, %d blocks", s.at, c.nav, c.middle, len(c.page.Blocks))
	}
	for _, b := range view.ButtonsOf(c.page.Blocks) {
		if !b.Offline {
			t.Errorf("%s needs the Mac", b.ID)
		}
	}
	for field, value := range map[string]string{view.InputNotifications: "", view.InputAtLogon: "", view.InputPoll: "30", view.InputSummary: "0", view.InputOffline: "3600"} {
		s.input(field, value, true)
	}
	if g := a.settings; g.ShowNotifications || g.OpenAtLogon || g.PollIntervalSeconds != 30 || g.NotifyMinIntervalSeconds != 0 || g.OfflineNotifyAfterSeconds != 3600 {
		t.Errorf("%+v", g)
	}
	a.settings.ArchiveFolder = `M:\Archiv` // from before C207: no agreement
	if slices.ContainsFunc(view.ButtonsOf(s.screen().page.Blocks), func(b view.Button) bool { return b.ID == "forget_archive" }) {
		t.Error("a drive letter is shown as an agreement")
	}
	a.settings.ArchiveFolder = `\\nas\Archiv`
	s.act(button(t, s, "forget_archive").Act)
	if a.settings.ArchiveFolder != "" || len(m.called()) != calls {
		t.Errorf("%q, %v", a.settings.ArchiveFolder, m.called())
	}
	for _, err := range []error{pcapp.ErrNotRead, &pcapp.ConfigError{Key: "x"}} {
		a.saveErr, s.message = err, nil
		s.input(view.InputPoll, "60", true)
		if a.settings.PollIntervalSeconds != 30 || s.message == nil || !strings.HasPrefix(s.message.Text, "Nothing was changed.") {
			t.Errorf("%v: %+v", err, s.message)
		}
	}
	if known(wire.Target{Page: view.PagePC, ID: "x"}) || (wire.Target{Page: view.PagePC}).Valid() {
		t.Error("the Mac can name the page")
	}
}

// The tray menu leads to the settings of this PC, in a new window and in an open one (C241).
func TestOpensOnPCSettings(t *testing.T) {
	pc := wire.Target{Page: view.PagePC}
	s, m, _, f := newTestSession(t)
	s.start(pc)
	f.until(t, "what the sidebar shows", func() bool { return s.known })
	if c := s.screen(); s.at.Page != pc.Page || c.middle != "" || c.bar != nil {
		t.Errorf("%+v, %q, %+v", s.at, c.middle, c.bar)
	}
	calls := len(m.called())
	s.goTo(wire.Target{Page: view.PagePC})
	if n := len(m.called()); n != calls {
		t.Errorf("the page asked the Mac again: %v", m.called())
	}
	if b := button(t, s, "copy_path"); b.Act.Arg != s.opt.ConfigPath || s.opt.ConfigPath == "" || !b.Offline {
		t.Errorf("%+v", b)
	}

	s, _, _, _ = started(t)
	s.openAt(wire.Target{}) // Open TidySafe: the page it is on
	if s.at.Page != wire.PageDashboard {
		t.Errorf("%+v", s.at)
	}
	s.open = true
	s.openAt(pc)
	s.open, s.running = false, view.ActEditRules
	s.openAt(pc)
	if s.at.Page == pc.Page {
		t.Error("left a dialog or an action")
	}
	s.running = ""
	s.openAt(pc)
	if s.at.Page != pc.Page {
		t.Errorf("%+v", s.at)
	}

	w := &Window{busy: true} // asked for while the window is being created
	w.OpenPCSettings()
	w.Open(false)
	if w.first.Page != pc.Page {
		t.Errorf("begins with %+v", w.first)
	}
}
