package pcsetup

import (
	"context"
	"slices"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// One list of steps for a whole run (§20.3.1, C140): a question replaces the list on the screen;
// afterwards it is there again with everything that happened before, and the result page has it too.

// The steps the app does itself, before and after those of the script.
const (
	stepProgram = "app"
	stepScan    = "scan"
	stepProbe   = "probe"
	stepLogin   = "login"
	stepCopy    = "copy"
	stepTest    = "test"
	stepWindows = "windows"
	stepRemove  = "remove"
)

// stepGroups are the headings, by the step that follows them.
var stepGroups = map[string]string{stepProgram: "This PC", stepScan: "Connection", stepCopy: "The Mac", stepTest: "Finish"}

// macSteps are the steps of a run that installs TidySafe on the Mac.
func macSteps() []InstallStep {
	s := []InstallStep{{stepLogin, "Sign in to the Mac"}, {stepCopy, "Copy TidySafe to the Mac"}}
	s = append(s, InstallSteps...)
	return append(s, InstallStep{stepTest, "Test the connection"})
}

// setupSteps are all steps of setup.
func setupSteps() []InstallStep {
	return slices.Concat([]InstallStep{{stepProgram, "Copy the program"}, {stepScan, "Find the Mac"}, {stepProbe, "Check the connection"}},
		macSteps(), []InstallStep{{stepWindows, "Set up Windows"}})
}

// tracked returns e with a new list of steps, which all its pages belong to.
func (e *Env) tracked(title string, steps []InstallStep) *Env {
	groups := stepGroups
	if steps[0].ID == stepLogin {
		groups = map[string]string{stepLogin: stepGroups[stepScan], stepCopy: stepGroups[stepCopy], stepTest: stepGroups[stepTest], stepRemove: stepGroups[stepProgram]}
	}
	t := &track{ui: e.UI, page: ProgressPage{Title: title, Steps: steps, Groups: groups}}
	te := *e
	te.track, te.UI = t, trackedUI{e.UI, t}
	return &te
}

// track is the list of steps of one run. It writes down what happens, so that it can be shown again.
type track struct {
	ui    UI
	page  ProgressPage
	calls []func(Progress)
	info  bool     // the last call was Info; the next one replaces it
	p     Progress // nil while another page is shown
}

// open shows the list with everything that happened until now.
func (t *track) open() {
	t.p = t.ui.Progress(t.page)
	t.replay(t.calls, t.p)
}

func (t *track) replay(calls []func(Progress), p Progress) {
	for _, c := range calls {
		c(p)
	}
}

// note writes a call down and shows it if the list is on the screen.
func (t *track) note(c func(Progress)) {
	t.calls, t.info = append(t.calls, c), false
	if t.p != nil {
		c(t.p)
	}
}

// Begin also brings the list back to the screen.
func (t *track) Begin(id string) {
	t.note(func(p Progress) { p.Begin(id) })
	if t.p == nil {
		t.open()
	}
}

// did writes down a step that an earlier try has done.
func (t *track) did(id string) {
	t.note(func(p Progress) { p.Begin(id) })
	t.End()
}

func (t *track) OK(text string)   { t.note(func(p Progress) { p.OK(text) }) }
func (t *track) Warn(text string) { t.note(func(p Progress) { p.Warn(text) }) }
func (t *track) End()             { t.note(func(p Progress) { p.End() }) }
func (t *track) Fail()            { t.note(func(p Progress) { p.Fail() }) }
func (t *track) Done()            { t.note(func(p Progress) { p.Done() }) }

func (t *track) Info(text string) {
	if t.info {
		t.calls = t.calls[:len(t.calls)-1]
	}
	t.note(func(p Progress) { p.Info(text) })
	t.info = true
}

// trackedUI are the pages of a run with a list: a question takes the list off the screen, and the result
// gets a copy of it.
type trackedUI struct {
	UI
	t *track
}

func (u trackedUI) Password(ctx context.Context, p PasswordPage) ([]byte, error) {
	u.t.p = nil
	return u.UI.Password(ctx, p)
}

func (u trackedUI) Choose(ctx context.Context, p ChoicePage) (int, error) {
	u.t.p = nil
	return u.UI.Choose(ctx, p)
}

func (u trackedUI) Overview(ctx context.Context, p OverviewPage) error {
	u.t.p = nil
	return u.UI.Overview(ctx, p)
}

func (u trackedUI) Form(ctx context.Context, p FormPage) (map[string]string, error) {
	u.t.p = nil
	return u.UI.Form(ctx, p)
}

// Edit may show the list itself, when Save or Check has to sign in again.
func (u trackedUI) Edit(ctx context.Context, p EditPage) error {
	u.t.p = nil
	defer func() { u.t.p = nil }()
	return u.UI.Edit(ctx, p)
}

func (u trackedUI) Result(ctx context.Context, p ResultPage) (Action, error) {
	u.t.p = nil
	if p.Kind != ResultDone && p.Kind != ResultNotes {
		u.t.Fail() // the step that was running, if any
	}
	calls := slices.Clone(u.t.calls)
	p.Track = &Track{Title: u.t.page.Title, Steps: u.t.page.Steps, Groups: u.t.page.Groups, Show: func(to Progress) { u.t.replay(calls, to) }}
	return u.UI.Result(ctx, p)
}

// beginLogin shows that the login runs: in the list of the run or, for an editor, on a page of its own.
func (e *Env) beginLogin(cfg pcapp.Config) Progress {
	var p Progress = e.track
	if e.track == nil {
		p = e.UI.Progress(ProgressPage{Title: "Signing in to the Mac", Steps: []InstallStep{{stepLogin, "Connect to " + cfg.Host}}})
	}
	p.Begin(stepLogin)
	return p
}
