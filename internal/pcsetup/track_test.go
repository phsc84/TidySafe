package pcsetup

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// One list of steps for a whole run (§20.3.1, C140).

// stepStates is what a list shows after a run: "id:done", "id:failed" or "id:running" for each step that
// has begun.
type stepStates struct {
	ids   []string
	state map[string]string
}

func (s *stepStates) end(state string) {
	for id, v := range s.state {
		if v == "running" {
			s.state[id] = state
		}
	}
}

func (s *stepStates) Begin(id string) {
	s.end("done")
	if !slices.Contains(s.ids, id) {
		s.ids = append(s.ids, id)
	}
	s.state[id] = "running"
}
func (s *stepStates) OK(string)   {}
func (s *stepStates) Warn(string) {}
func (s *stepStates) Info(string) {}
func (s *stepStates) End()        { s.end("done") }
func (s *stepStates) Fail()       { s.end("failed") }
func (s *stepStates) Done()       { s.end("done") }

// track is the list on a result page.
func (p ResultPage) track(t *testing.T) string {
	t.Helper()
	if p.Track == nil {
		t.Fatalf("%q has no steps", p.Title)
	}
	s := &stepStates{state: map[string]string{}}
	p.Track.Show(s)
	var out []string
	known := 0
	for _, st := range p.Track.Steps { // begun in the order of the list
		if known < len(s.ids) && s.ids[known] == st.ID {
			known++
			out = append(out, st.ID+":"+s.state[st.ID])
		}
	}
	if known != len(s.ids) {
		t.Errorf("steps %v are not in the order of the list", s.ids)
	}
	return strings.Join(out, " ")
}

const wholeTrack = "login:done copy:done prepare:done program:done model:done start:done pc:done test:done"

func TestSetupIsOneList(t *testing.T) {
	p := newPC(t)
	u := fresh()
	var titles []string
	u.onStep = func(_ string, pg ProgressPage) {
		if !slices.Contains(titles, pg.Title) {
			titles = append(titles, pg.Title)
		}
		if len(pg.Steps) != len(setupSteps()) {
			t.Errorf("a list with %d steps", len(pg.Steps))
		}
	}
	r := p.setup(Options{}, u)
	if got, want := r.track(t), "app:done scan:done "+wholeTrack+" windows:done"; got != want {
		t.Errorf("first setup\n got %s\nwant %s", got, want)
	}
	if !slices.Equal(titles, []string{"Setting up TidySafe"}) {
		t.Errorf("lists %q", titles)
	}
	for id := range r.Track.Groups {
		if !slices.ContainsFunc(r.Track.Steps, func(s InstallStep) bool { return s.ID == id }) {
			t.Errorf("a heading above the unknown step %s", id)
		}
	}

	// Nothing to do: the short way.
	p = ready(t)
	if got := p.setup(Options{}, scriptUI{}).track(t); got != "scan:done probe:done windows:done" {
		t.Errorf("second run: %s", got)
	}
	// An update that is declined at the password or in the overview: setup goes on in the same list, without Stop.
	p.macVersion, p.mac.version = "v-old", "v-old"
	for want, u := range map[string]scriptUI{
		"scan:done probe:done windows:done":                      {},
		"scan:done probe:done login:done copy:done windows:done": {passwords: []string{"pw"}},
	} {
		u.onStep = func(id string, pg ProgressPage) {
			if id == stepWindows && (pg.Stop != nil || pg.Details != nil) {
				t.Error("Stop or Details without an installer")
			}
		}
		if got := p.setup(Options{}, u).track(t); got != want {
			t.Errorf("declined\n got %s\nwant %s", got, want)
		}
	}
}

// The result names the run, and speaks of the test notification only if Windows took it (C142).
func TestResultAfterSteps(t *testing.T) {
	for _, refused := range []error{nil, errors.New("switched off")} {
		p := ready(t)
		p.sys.notifyErr = refused
		r := p.setup(Options{}, scriptUI{})
		if r.Track.Title != "Setting up TidySafe" {
			t.Errorf("the run is called %q", r.Track.Title)
		}
		want, kind := 2, ResultDone
		if refused != nil {
			want, kind = 1, ResultNotes
		}
		if len(r.Done) != want || r.Kind != kind || strings.Contains(r.all(), "has just been shown") != (refused == nil) {
			t.Errorf("refused %v: kind %v, %q, notes %q", refused, r.Kind, r.Done, r.Notes)
		}
	}
}

// The step that failed is marked on the result page; Try again starts a new list, which knows what is done.
func TestTrackOfFailures(t *testing.T) {
	p := newPC(t)
	good, n := p.mac.script, 0
	p.mac.script = func(tm Terminal, nonce string) error {
		if n++; n == 1 {
			return play(append(slices.Clone(start), "step\tprogram", "stop\tyes\tThe disk is full.")...)(tm, nonce)
		}
		return good(tm, nonce)
	}
	u := fresh()
	u.passwords, u.actions, u.edits, u.overviews = []string{"pw", "pw"}, []Action{ActionAgain, ActionOpen}, append(u.edits, next), []error{nil, nil}
	p.setup(Options{}, u)
	if got := p.ui.result(0).track(t); got != "app:done scan:done login:done copy:done prepare:done program:failed" {
		t.Errorf("failed: %s", got)
	}
	if got := p.ui.result(1).track(t); !strings.HasPrefix(got, "app:done scan:done") || !strings.HasSuffix(got, "test:done windows:done") || strings.Contains(got, "failed") {
		t.Errorf("again: %s", got)
	}

	// Wrong passwords, and a Mac that does not answer.
	p, us := paired(t)
	us.passwords = []string{"a", "b", "c"}
	update(t, p)
	if got := us.result(0).track(t); got != "login:failed" {
		t.Errorf("wrong passwords: %s", got)
	}
	p = newPC(t)
	p.tunnel.scanErr = errors.New("i/o timeout")
	p.env.Home = t.TempDir() // nothing known about the Mac
	r := p.setup(Options{}, scriptUI{choices: []int{1}, forms: []map[string]string{{"host": "10.10.10.10", "user": "admin"}}})
	if got := r.track(t); got != "app:done scan:failed" {
		t.Errorf("no answer: %s", got)
	}
}

// The newest Info counts; what came before stays when the list is shown again.
func TestTrackReplay(t *testing.T) {
	p, u := paired(t)
	e := p.env.tracked("T", macSteps())
	k := e.track
	k.Begin(stepLogin)
	k.Info("1 GB")
	k.Info("2 GB")
	e.UI.Choose(t.Context(), ChoicePage{})
	k.End() // not on the screen: only written down
	u.log = nil
	k.open()
	if got := strings.Join(u.log, "|"); got != "> login|info 2 GB|end" {
		t.Errorf("shown again: %s", got)
	}
}
