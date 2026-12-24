package pcgui

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/pcgui/widget"
	"github.com/phsc84/tidysafe/internal/pcgui/win32"
	"github.com/phsc84/tidysafe/internal/pcsetup"
)

// The page that shows the steps of a run while it goes on (§20.3.1).

// --- progress ---

type stepState int

const (
	stepOpen stepState = iota
	stepRunning
	stepDone
	stepWarned
	stepFailed
	stepSkipped
)

var (
	glyphRunning = widget.Glyph{Code: 0xE91F, Fallback: "●"}
	glyphOpen    = widget.Glyph{Code: 0xEA3A, Fallback: "○"}
	glyphSkipped = widget.Glyph{Code: 0xE738, Fallback: "–"}
)

// stepList is a list of steps, on a progress page (C136) or a result page (C140). It implements
// pcsetup.Progress on the window's thread.
type stepList struct {
	m      *maintenance
	steps  []*progressStep
	groups map[string]string
	now    func() time.Time
}

func newStepList(m *maintenance, steps []pcsetup.InstallStep, groups map[string]string) *stepList {
	l := &stepList{m: m, groups: groups, now: time.Now}
	for _, s := range steps {
		l.steps = append(l.steps, &progressStep{def: s})
	}
	return l
}

// progress is a progress page; its fields belong to the window's thread, its methods do not.
type progress struct {
	*stepList
	page  *page
	def   pcsetup.ProgressPage
	field win32.HWND // the details, when open
	shown int        // length of the details shown
}

type progressStep struct {
	def      pcsetup.InstallStep
	state    stepState
	text     string // the last "ok" or "info"
	warnings []string
	begun    time.Time

	icon *widget.Icon
	note win32.HWND
}

// Progress implements pcsetup.UI.
func (u pageUI) Progress(def pcsetup.ProgressPage) pcsetup.Progress {
	pr := &progress{stepList: newStepList(u.m, def.Steps, def.Groups), def: def}
	u.m.w.post(func() {
		pr.page = &page{title: def.Title, primary: -1, guarded: true, busy: def.Stop != nil, tick: pr.tick, build: pr.build, cancel: pr.stop}
		if def.Stop == nil {
			pr.page.cancel = nil // closing the window ends the run
		} else {
			pr.page.buttons = []pageButton{{text: "Stop…", do: pr.stop}}
		}
		u.m.show(pr.page)
	})
	return pr
}

// build adds the rows of the steps.
func (l *stepList) build(s *stack) {
	for i, st := range l.steps {
		gap := int32(8)
		if i == 0 {
			gap = 0
		}
		if g := l.groups[st.def.ID]; g != "" {
			s.para(2*gap, g, widget.TextStrong, s.t.Palette.Text)
			gap = 6
		}
		var ic cell
		ic, st.icon = s.icon(glyphOpen, s.t.Palette.TextSecondary, "Open")
		title := s.text(st.def.Title, widget.TextBody, s.t.Palette.Text)
		title.weight = 1
		note := s.text("", widget.TextBody, s.t.Palette.TextSecondary)
		note.weight = 1
		st.note = note.hwnd
		s.add(gap, lineHeight, ic, title, note)
		l.draw(st)
	}
}

func (p *progress) build(s *stack) {
	p.stepList.build(s)
	p.field, p.shown = 0, 0
	if p.def.Details == nil {
		return
	}
	var field win32.HWND
	p.m.expander(s, "Details", func() []*row {
		c := p.m.outputField(s)
		field = c.hwnd
		return []*row{s.add(6, 0, c), s.add(8, widget.ButtonHeight, cell{fill: true}, p.m.copyButton(s, "Copy", p.def.Details))}
	}, func(open bool) {
		p.field, p.shown = 0, 0
		if open {
			p.field = field
			p.refresh()
		}
	})
}

// refresh shows the newest output, unless the user is reading in the field.
func (p *progress) refresh() {
	if p.field == 0 || (p.shown > 0 && win32.Focus() == p.field) {
		return
	}
	t := p.def.Details()
	if len(t) == p.shown {
		return
	}
	p.shown = len(t)
	win32.SetText(p.field, strings.ReplaceAll(t, "\n", "\r\n"))
	end := uintptr(len(t) * 2)
	win32.SendMessage(p.field, win32.EM_SETSEL, end, end)
	win32.SendMessage(p.field, win32.EM_SCROLLCARET, 0, 0)
}

func (s *progressStep) look(pal widget.Palette) (g widget.Glyph, c widget.Color, word string) {
	switch s.state {
	case stepRunning:
		return glyphRunning, pal.AccentText, "Running"
	case stepDone:
		return widget.GlyphCheck, pal.Success, "Done"
	case stepWarned:
		return widget.GlyphWarning, pal.Warning, "Warning"
	case stepFailed:
		return widget.GlyphError, pal.Error, "Failed"
	case stepSkipped:
		return glyphSkipped, pal.TextSecondary, "Not needed"
	}
	return glyphOpen, pal.TextSecondary, "Open"
}

// line is the text beside a step.
func (s *progressStep) line(now time.Time) string {
	switch s.state {
	case stepSkipped:
		return "not needed"
	case stepFailed:
		return "failed"
	case stepOpen:
		return ""
	}
	if len(s.warnings) > 0 {
		return strings.Join(s.warnings, "\n")
	}
	if d := now.Sub(s.begun); s.state == stepRunning && d >= 10*time.Second {
		t := fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
		if s.text != "" {
			t = s.text + ", " + t
		}
		return t
	}
	return s.text
}

func (l *stepList) draw(s *progressStep) {
	if s.icon != nil {
		g, c, word := s.look(l.m.w.theme.Palette)
		s.icon.Set(g, c, widget.NoCircle, word)
	}
	if t := s.line(l.now()); s.note != 0 && win32.Text(s.note) != t {
		win32.SetText(s.note, t)
	}
}

func (p *progress) tick() {
	for _, s := range p.steps {
		if s.state == stepRunning {
			p.draw(s)
		}
	}
	p.refresh()
	p.m.placeBody()
}

// do changes the page on the window's thread, if it is still shown.
func (p *progress) do(f func()) {
	p.m.w.post(func() {
		if p.m.page != p.page {
			return
		}
		f()
		p.refresh()
		p.m.placeBody()
	})
}

func (l *stepList) running() *progressStep {
	for _, s := range l.steps {
		if s.state == stepRunning {
			return s
		}
	}
	return nil
}

// finish ends the running step.
func (l *stepList) finish(state stepState) {
	s := l.running()
	if s == nil {
		return
	}
	if state == stepDone && len(s.warnings) > 0 {
		state = stepWarned
	}
	s.state = state
	l.draw(s)
}

// skipUntil marks open steps before the step with id as not needed; "" means all.
func (l *stepList) skipUntil(id string) {
	for _, s := range l.steps {
		if s.def.ID == id {
			return
		}
		if s.state == stepOpen {
			s.state = stepSkipped
			l.draw(s)
		}
	}
}

func (l *stepList) text(f func(s *progressStep)) {
	if s := l.running(); s != nil {
		f(s)
		l.draw(s)
	}
}

func (l *stepList) Begin(id string) {
	l.finish(stepDone)
	l.skipUntil(id)
	for _, s := range l.steps {
		if s.def.ID == id {
			s.state, s.begun, s.text, s.warnings = stepRunning, l.now(), "", nil
			l.draw(s)
		}
	}
}

func (l *stepList) OK(t string)   { l.text(func(s *progressStep) { s.text = t }) }
func (l *stepList) Info(t string) { l.text(func(s *progressStep) { s.text = t }) }
func (l *stepList) Warn(t string) {
	l.text(func(s *progressStep) { s.warnings = append(s.warnings, t) })
}
func (l *stepList) End()  { l.finish(stepDone) }
func (l *stepList) Fail() { l.finish(stepFailed) }
func (l *stepList) Done() { l.finish(stepDone); l.skipUntil("") }

// Begin implements pcsetup.Progress. The step comes into view, unless the user reads the details.
func (p *progress) Begin(id string) {
	p.do(func() { p.stepList.Begin(id) })
	p.do(func() { // after the rows got their places
		if s := p.running(); s != nil && s.note != 0 && p.field == 0 {
			p.m.reveal(s.note)
		}
	})
}

// The other methods of pcsetup.Progress.
func (p *progress) OK(t string)   { p.do(func() { p.stepList.OK(t) }) }
func (p *progress) Info(t string) { p.do(func() { p.stepList.Info(t) }) }
func (p *progress) Warn(t string) { p.do(func() { p.stepList.Warn(t) }) }
func (p *progress) End()          { p.do(p.stepList.End) }
func (p *progress) Fail()         { p.do(p.stepList.Fail) }
func (p *progress) Done()         { p.do(p.stepList.Done) }

func (p *progress) stop() {
	if !p.m.confirm(question{cmp.Or(p.def.StopTitle, "Stop the installation?"), p.def.StopText, "Stop", "Continue"}) || p.m.page != p.page {
		return
	}
	p.m.freeze()
	p.def.Stop()
}
