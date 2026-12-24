package pcgui

import (
	"context"
	"errors"
	"time"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

// What the user does in the window, and what the Mac answers to it (§18.3).

// action is something that changes the Mac.
type action struct {
	name string // for the button that shows it
	path string
	body any
	// done gets the result; refused the refusals the page handles itself (it returns false for others).
	done    func(wire.Done)
	refused func(*pcapp.Refused) bool
	// probe finds out what became of an action without an answer: whether it was carried out, and in
	// which words. It runs in another goroutine.
	probe func(ctx context.Context) (done bool, text string, err error)
	// kept is added to the message when the action was not done: what is on this PC all the same.
	kept string
}

// run sends an action, once (§18.3.4).
func (s *session) run(a action) {
	if s.running != "" || !s.online() {
		return
	}
	s.running, s.message = a.name, nil
	s.f.render()
	go func() {
		var d wire.Done
		sh, err := s.opt.Mac.Post(s.ctx, a.path, a.body, &d)
		s.f.post(func() { s.finished(a, d, sh, err) })
	}()
}

func (s *session) finished(a action, d wire.Done, sh wire.Shell, err error) {
	if s.ctx.Err() != nil {
		return
	}
	var no *pcapp.Refused
	switch {
	case err == nil:
		s.running = ""
		s.answered(sh)
		if d.Message != "" {
			s.message = &view.Message{Text: d.Message, Tone: d.Tone}
		}
		a.done(d)
	case errors.Is(err, pcapp.ErrLost):
		s.probe(a)
	case errors.As(err, &no):
		s.answeredAnyway()
		if no.Code == wire.CodePending {
			s.probe(a)
			break
		}
		s.running = ""
		if a.refused == nil || !a.refused(no) {
			s.refusal(no, a)
		}
	default:
		s.running = ""
		s.message = &view.Message{Tone: wire.ToneWarning, Text: "Nothing was changed. The Mac could not be reached." + a.kept}
		s.connection(err)
	}
	s.f.render()
}

func (s *session) refusal(no *pcapp.Refused, a action) {
	m := &view.Message{Tone: wire.ToneWarning, Text: no.Message}
	switch no.Code {
	case wire.CodeStopped:
		m.Tone, m.Text = wire.ToneCritical, "Nothing was changed. TidySafe is stopped on the Mac."
	case wire.CodeBusy, wire.CodeUnavailable:
		m.Text = "Nothing was changed. Try again in a moment."
	case wire.CodeConflict:
		if m.Text == "" {
			m.Text = "This has changed in the meantime. Check it again."
		}
		s.reload()
	case wire.CodeNotFound:
		m.Text = "This no longer exists."
		s.reload()
	case wire.CodeFields:
	default:
		m.Tone, m.Text, m.Details = wire.ToneCritical, strange, no.Error()
	}
	m.Text += a.kept
	s.message = m
	s.opt.Log.Warn("window: refused", "action", a.name, "status", no.Status, "code", no.Code)
}

// probe looks every 5 s, for at most 2 minutes, what became of an action whose answer is missing. The
// action is never sent again by itself.
func (s *session) probe(a action) {
	s.opt.Log.Warn("window: no answer to an action", "action", a.name)
	s.message = &view.Message{Tone: wire.ToneInfo, Text: "TidySafe is still working on it."}
	s.f.render()
	go func() {
		for tries := int(probeFor / probeEvery); tries > 0; tries-- {
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(s.every):
			}
			if a.probe == nil {
				break
			}
			done, text, err := a.probe(s.ctx)
			if err != nil || !done {
				continue
			}
			s.f.post(func() {
				s.running = ""
				s.message = &view.Message{Text: text}
				a.done(wire.Done{Message: text})
				s.f.render()
			})
			return
		}
		s.f.post(func() {
			s.running = ""
			s.message = &view.Message{Tone: wire.ToneWarning, Text: "This was not done, as far as the Mac knows. Try again." + a.kept}
			s.reload()
			s.f.render()
		})
	}()
}

// act handles an action of the user.
func (s *session) act(a view.Act) {
	switch a.Name {
	case "":
	case view.ActGo:
		if a.To != nil {
			s.goTo(*a.To)
		}
	case view.ActCopy:
		s.f.copy(a.Arg)
	case view.ActReload:
		s.message = nil
		s.reload()
		s.f.render()
	case view.ActReconnect:
		s.opt.Reconnect()
	case view.ActSetup:
		s.opt.Maintain(RequestSetup)
	case view.ActMacUpdate:
		s.opt.Maintain(RequestMacUpdate)
	case view.ActEditRules:
		s.opt.Maintain(RequestEditRules)
	case view.ActEditSettings:
		s.opt.Maintain(RequestEditSettings)
	case view.ActRemove:
		s.opt.Maintain(RequestUninstall)
	case view.ActOpenFolder:
		s.openFolder(a.Root, a.Arg)
	case view.ActCloseBar:
		s.message = nil
		s.f.render()
	default:
		s.page.act(s, a)
	}
}

func (s *session) input(field, value string, done bool) { s.page.input(s, field, value, done) }
