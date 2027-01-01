package pcgui

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

func started(t *testing.T) (*session, *fakeMac, *fakeApp, *fakeFront) {
	t.Helper()
	s, m, a, f := newTestSession(t)
	s.start(wire.Target{})
	f.until(t, "the Dashboard", s.page.loaded)
	return s, m, a, f
}

func bar(s *session) string {
	if b := s.screen().bar; b != nil {
		return b.Title + " " + b.Text
	}
	return ""
}

func count(calls []string, prefix string) (n int) {
	for _, c := range calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func TestNavigation(t *testing.T) {
	s, m, _, f := started(t)
	if c := s.screen(); c.page.Title != "Dashboard" || c.nav != 0 || !c.online || c.shell.Waiting != 2 {
		t.Errorf("%+v", c)
	}
	s.goTo(wire.Target{Page: wire.PageDocuments, With: map[string]string{"result": "blocked", "nonsense": "x"}})
	f.until(t, "Documents", s.page.loaded)
	if !slices.Contains(m.called(), "GET /v1/documents?result=blocked") {
		t.Errorf("%v", m.called())
	}
	s.input("method", "rule", true)
	f.until(t, "the filter", func() bool { return strings.Contains(m.called()[len(m.called())-1], "method=rule") })
	s.goBack()
	if s.at.Page != wire.PageDashboard || len(s.back) != 0 {
		t.Errorf("back: %+v", s.at)
	}
	s.goTo(wire.Target{Page: wire.PageDocuments}) // it remembers its filters
	if d := s.page.(*documentsPage); d.filter.Result != "blocked" || d.filter.Method != "rule" {
		t.Errorf("%+v", d.filter)
	}
	at := s.at
	for _, bad := range []wire.Target{{Page: "http://example.org"}, {Page: wire.PageWaiting, ID: "../x"}, {Page: wire.PageDocument}, {}} {
		s.goTo(bad)
		if keyOf(s.at) != keyOf(at) {
			t.Errorf("went to %+v", bad)
		}
	}
}

// Half a date is no filter, typed text waits for a pause, the same column again turns the order.
func TestListInput(t *testing.T) {
	s, m, _, f := started(t)
	s.goTo(wire.Target{Page: wire.PageDocuments})
	f.until(t, "Documents", s.page.loaded)
	n := len(m.called())
	s.input("from", "2026-1", false)
	s.input("q", "m", false)
	s.input("q", "mu", false)
	if len(m.called()) != n {
		t.Error("asked while typing")
	}
	f.until(t, "the pause", func() bool { return len(m.called()) == n+1 })
	if last := m.called()[n]; !strings.Contains(last, "q=mu") {
		t.Errorf("%q", last)
	}
	s.input("q", "mu", true) // the field is left: nothing new
	if len(m.called()) != n+1 {
		t.Error("asked without a change")
	}
	m.set(func() {
		m.answer["/v1/documents"] = `{"api":1,"shell":{},"page":{"filter":{"sort":"sender","desc":false},"at":{"page":1,"pages":1}}}`
	})
	s.input(inputSort+"documents", "sender", true)
	f.until(t, "the order", func() bool { return len(m.called()) == n+2 && s.page.(*documentsPage).d.Filter.Sort == "sender" })
	p := s.page.(*documentsPage)
	if p.filter.Sort != "sender" || p.filter.Desc {
		t.Errorf("%+v", p.filter)
	}
	s.input(inputSort+"documents", "sender", true)
	if !p.filter.Desc {
		t.Error("the second click turns the order")
	}
	s.act(view.Act{Name: view.ActClear})
	if view.FilterSet(p.filter) || p.filter.Sort != "sender" {
		t.Errorf("%+v", p.filter)
	}
}

// Without a connection the page stays, the bar says so, and it loads again when the Mac is back.
func TestOffline(t *testing.T) {
	s, m, a, f := started(t)
	since := testNow.Add(-time.Hour)
	a.set(pcapp.Link{State: pcapp.LinkOffline, Since: since})
	f.until(t, "offline", func() bool { return !s.online() })
	c := s.screen()
	if len(c.page.Blocks) == 0 || c.bar == nil || c.bar.Title != "The Mac is not reachable since 11:00." || c.bar.Text != "What you see is from 12:00." {
		t.Errorf("%+v", c.bar)
	}
	n := len(m.called())
	s.run(action{name: "x", path: "/v1/seen"})
	s.goTo(wire.Target{Page: wire.PageDocuments})
	if c := s.screen(); len(m.called()) != n || c.middle == "" || c.page.Title != "Documents" {
		t.Errorf("%d requests, %+v", len(m.called())-n, c)
	}
	a.set(pcapp.Link{State: pcapp.LinkUp, Tail: 42})
	f.until(t, "Documents", s.page.loaded)
	if bar(s) != "" {
		t.Errorf("%q", bar(s))
	}
	for _, l := range []pcapp.LinkState{pcapp.LinkDaemonDown, pcapp.LinkBlocked, pcapp.LinkError} {
		a.set(pcapp.Link{State: l, Cause: "Why."})
		f.until(t, "the bar", func() bool { return s.link.State == l })
		if b := s.screen().bar; b == nil || b.Tone != wire.ToneCritical || len(b.Buttons) != 1 || !b.Buttons[0].Offline {
			t.Errorf("%d: %+v", l, b)
		}
	}
	s.act(view.Act{Name: view.ActSetup})
	if !slices.Equal(a.maintain, []Request{RequestSetup}) {
		t.Errorf("%v", a.maintain)
	}
}

func TestLoadFailures(t *testing.T) {
	s, m, a, f := started(t)
	fails := func(err error, want string) {
		t.Helper()
		m.set(func() { m.fail["GET /v1/dashboard"] = err })
		s.act(view.Act{Name: view.ActReload})
		f.until(t, want, func() bool { return strings.Contains(bar(s), want) })
		if len(s.screen().page.Blocks) == 0 {
			t.Errorf("%v: the page is gone", err)
		}
	}
	fails(pcapp.ErrMacOlder, "TidySafe on the Mac is older than this app.")
	fails(pcapp.ErrMacNewer, "This app is older than TidySafe on the Mac.")
	fails(refusedWith(wire.CodeUnavailable, ""), "Try again in a moment.")
	fails(refusedWith(wire.CodeBadRequest, "x"), strange)
	fails(refusedWith(wire.CodeNotFound, ""), "This page could not be loaded.")
	m.set(func() { m.fail = map[string]error{} })
	s.reload() // by itself: the message goes with its cause
	f.until(t, "the page", func() bool { return bar(s) == "" })
	fails(errors.New("reset"), "The Mac is not reachable")
	if a.asked == 0 {
		t.Error("the poller was not told")
	}
	m.set(func() { m.fail = map[string]error{} })
	s.act(view.Act{Name: view.ActReload})
	f.until(t, "back", func() bool { return bar(s) == "" })
	fails(pcapp.ErrTokenRejected, "cannot sign in")
}

// An answer to an earlier page is dropped.
func TestLateAnswer(t *testing.T) {
	s, m, _, f := started(t)
	hold := make(chan struct{})
	m.set(func() { m.hold = hold })
	s.goTo(wire.Target{Page: wire.PageDocuments})
	docs := s.page
	f.until(t, "Loading…", func() bool { return s.screen().middle == "Loading…" })
	s.goTo(wire.Target{Page: wire.PageDashboard})
	close(hold)
	f.until(t, "the Dashboard", func() bool { return count(m.called(), "GET /v1/dashboard") == 2 && len(f.posted) == 0 })
	time.Sleep(20 * time.Millisecond)
	for len(f.posted) > 0 {
		(<-f.posted)()
	}
	if docs.loaded() || s.screen().page.Title != "Dashboard" {
		t.Error("the late answer was shown")
	}
}

func approveBlock(s *session) view.Button {
	for _, b := range view.ButtonsOf(s.screen().page.Blocks) {
		if b.ID == "approve" {
			return b
		}
	}
	return view.Button{}
}

func TestApprove(t *testing.T) {
	s, m, _, f := started(t)
	if b := approveBlock(s); !b.Disabled || b.Primary {
		t.Errorf("%+v", b)
	}
	s.input(inputCheck+"rv-000001", "1", true)
	s.input(inputCheck+"rv-000002", "1", true) // incomplete: it cannot be approved
	b := approveBlock(s)
	if b.Disabled || !b.Primary || b.Text != "Approve 1 selected" {
		t.Errorf("%+v", b)
	}
	if s.page.(*dashboardPage).mayRefresh(s) {
		t.Error("the list must not move below checked rows")
	}
	m.set(func() {
		m.posted = `{"api":1,"shell":{"mode":"supervised","waiting":1},"page":{"message":"1 document was filed.","filed":1}}`
	})
	s.act(b.Act)
	s.act(b.Act) // a second click while it runs
	if b := approveBlock(s); !b.Disabled || b.Text != "Filing…" {
		t.Errorf("%+v", b)
	}
	f.until(t, "filed", func() bool { return s.running == "" })
	if n := count(m.called(), "POST"); n != 1 || !strings.Contains(bar(s), "1 document was filed.") {
		t.Errorf("%d actions, %q", n, bar(s))
	}
	place, _ := json.Marshal(s.page.(*dashboardPage).d.Waiting[0].Place.Full) // as the list shows it (C221)
	if i := slices.Index(m.called(), "POST /v1/waiting/approve"); i < 0 || m.sent()[i] != `{"items":[{"id":"rv-000001","version":3,"expect":`+string(place)+`}]}` {
		t.Errorf("%v", m.sent())
	}
}

func TestSeen(t *testing.T) {
	s, m, _, f := started(t)
	m.set(func() { m.posted = `{"api":1,"shell":{},"page":{"message":""}}` })
	s.act(view.Act{Name: view.ActSeen, Arg: "42"})
	f.until(t, "seen", func() bool { return s.running == "" && count(m.called(), "GET /v1/dashboard") == 2 })
	if i := slices.Index(m.called(), "POST /v1/seen"); m.sent()[i] != `{"to_seq":42}` {
		t.Errorf("%v", m.sent())
	}
}

// What the Dashboard announced is bold in the Log during the visit, and seen once it was shown (C243).
func TestLogSeen(t *testing.T) {
	logOf := func(fresh, rows string) string {
		return `{"api":1,"shell":{},"page":{"filter":{"sort":"time","desc":true},"at":{"page":1,"pages":2},"new":` + fresh + `,"rows":` + rows + `}}`
	}
	s, m, _, f := started(t)
	m.set(func() {
		m.posted = `{"api":1,"shell":{},"page":{"message":""}}`
		m.answer["/v1/log"] = logOf("[40,42]", `[{"seq":42,"text":"b"},{"seq":41,"text":"x"}]`)
	})
	bold := func() (out string) {
		view.Walkthrough(s.screen().page.Blocks, func(b view.Block) {
			if t, ok := b.(view.Table); ok {
				for _, r := range t.Rows {
					if r.Cells[2].Strong {
						out += r.Key + " "
					}
				}
			}
		})
		return out
	}
	s.goTo(wire.Target{Page: wire.PageLog, With: map[string]string{"q": "b"}})
	s.goBack()
	link := button(t, s, "new_changes").Act
	s.act(link)
	if s.page.(*overviewPage).filter.Q != "" {
		t.Error("a filter of an earlier visit hides what is new")
	}
	f.until(t, "the Log", func() bool { return bold() == "42 " })
	if n := count(m.called(), "POST /v1/seen"); n != 0 {
		t.Errorf("seen %d times although one entry is on the next page", n)
	}
	m.set(func() {
		m.answer["/v1/log"] = logOf("[40,42]", `[{"seq":40,"text":"a"}]`)
		m.fail["POST /v1/seen"] = errors.New("x")
	})
	s.reload()
	f.until(t, "a failed try", func() bool { return count(m.called(), "POST /v1/seen") == 1 && s.page.(*overviewPage).sent == 0 })
	m.set(func() { delete(m.fail, "POST /v1/seen") })
	s.reload()
	board := s.pages[keyOf(wire.Target{Page: wire.PageDashboard})].(*dashboardPage)
	f.until(t, "seen", func() bool { return board.d.Changes == 0 })
	if i := slices.Index(m.called(), "POST /v1/seen"); m.sent()[i] != `{"to_seq":42,"log":true}` {
		t.Errorf("%v", m.sent())
	}
	m.set(func() {
		m.answer["/v1/log"] = logOf("[]", `[{"seq":42,"text":"b"},{"seq":41,"text":"x"},{"seq":40,"text":"a"}]`)
	})
	s.reload()
	f.until(t, "both stay bold on this visit", func() bool { return bold() == "42 40 " })
	s.goTo(wire.Target{Page: wire.PageDashboard})
	s.goTo(wire.Target{Page: wire.PageLog})
	if got := bold(); got != "" {
		t.Errorf("bold on the next visit: %s", got)
	}
	if n := count(m.called(), "POST /v1/seen"); n != 2 {
		t.Errorf("sent %d times", n)
	}
}

// A lost answer: the action is never repeated, the app looks what became of it.
func TestLostAnswer(t *testing.T) {
	s, m, _, f := started(t)
	try := func(done bool) string {
		t.Helper()
		looked := 0
		s.run(action{name: "x", path: "/v1/seen", done: func(wire.Done) {}, probe: func(context.Context) (bool, string, error) {
			looked++
			return done && looked == 3, "It was filed.", nil
		}})
		f.until(t, "the message", func() bool { return strings.Contains(bar(s), "still working") })
		f.until(t, "the end", func() bool { return s.running == "" })
		return bar(s)
	}
	for _, err := range []error{pcapp.ErrLost, refusedWith(wire.CodePending, "")} {
		m.set(func() { m.calls = nil; m.bodies = nil; m.fail["POST /v1/seen"] = err })
		if got := try(true); !strings.Contains(got, "It was filed.") {
			t.Errorf("%q", got)
		}
		if got := try(false); !strings.Contains(got, "This was not done, as far as the Mac knows. Try again.") {
			t.Errorf("%q", got)
		}
		if n := count(m.called(), "POST"); n != 2 {
			t.Errorf("%d requests for 2 actions", n)
		}
	}
}

func TestRefusals(t *testing.T) {
	s, m, _, f := started(t)
	for code, want := range map[string]string{wire.CodeStopped: "Nothing was changed. TidySafe is stopped on the Mac.",
		wire.CodeConflict: "What the Mac says.", wire.CodeFields: "What the Mac says.", wire.CodeBusy: "Nothing was changed. Try again in a moment.", wire.CodeInternal: strange} {
		m.set(func() { m.fail["POST /v1/seen"] = refusedWith(code, "What the Mac says.") })
		s.run(action{name: "x", path: "/v1/seen"})
		f.until(t, code, func() bool { return s.running == "" })
		if !strings.Contains(bar(s), want) {
			t.Errorf("%s: %q", code, bar(s))
		}
	}
	s.act(view.Act{Name: view.ActCloseBar})
	if bar(s) != "" {
		t.Errorf("%q", bar(s))
	}
}

func TestRefresh(t *testing.T) {
	s, m, a, f := started(t)
	n := count(m.called(), "GET /v1/dashboard")
	a.set(pcapp.Link{State: pcapp.LinkUp, Tail: 43})
	f.until(t, "something new", func() bool { return count(m.called(), "GET /v1/dashboard") == n+1 })
	s.open = true // a menu
	a.set(pcapp.Link{State: pcapp.LinkUp, Tail: 44})
	f.until(t, "44", func() bool { return s.link.Tail == 44 })
	if count(m.called(), "GET /v1/dashboard") != n+1 {
		t.Error("the page moved below an open menu")
	}
}

// The page loads again by itself after the time that the Mac says, not before and not while a menu is open.
func TestTick(t *testing.T) {
	s, m, _, f := started(t)
	s.shell.Refresh = 60
	now := testNow
	s.opt.Now = func() time.Time { return now }
	s.times[keyOf(s.at)] = testNow
	n := len(m.called())
	now = testNow.Add(59 * time.Second)
	s.tick()
	s.open = true
	now = testNow.Add(61 * time.Second)
	s.tick()
	if len(m.called()) != n {
		t.Fatal("too early")
	}
	s.open = false
	now = testNow.Add(3 * time.Minute)
	s.tick()
	f.until(t, "the page again", func() bool { return len(m.called()) == n+1 })
}

// *Check for uploads*: the page looks more often until there is a new document (C236).
func TestCheckForUploads(t *testing.T) {
	s, m, _, f := started(t)
	m.set(func() { m.posted = `{"api":1,"shell":{},"page":{"message":"The Mac is looking."}}` })
	s.act(button(t, s, "look").Act)
	f.until(t, "the look", func() bool { return s.running == "" })
	if b := button(t, s, "look"); !b.Disabled || b.Text != "Checking…" || !strings.Contains(bar(s), "looking") {
		t.Errorf("%+v %q", b, bar(s))
	}
	p := s.page.(*dashboardPage)
	loads := count(m.called(), "GET /v1/dashboard")
	f.until(t, "the page again", func() bool { return count(m.called(), "GET /v1/dashboard") > loads })
	f.until(t, "the answer", func() bool { return p.d != nil })
	p.d.NewAt.Total++
	p.follow(s, p.d.NewAt.Total-1, s.opt.Now().Add(followFor))
	if button(t, s, "look").Disabled || s.message != nil {
		t.Errorf("after the document has come: %+v %q", button(t, s, "look"), bar(s))
	}
	p.Looking = true
	p.follow(s, p.d.NewAt.Total, s.opt.Now())
	if button(t, s, "look").Disabled || !strings.Contains(bar(s), "No new document yet.") {
		t.Errorf("after the time is up: %q", bar(s))
	}
}
