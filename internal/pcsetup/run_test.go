package pcsetup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Runs in the maintenance window with a scripted UI and a fake Mac (§20.3.1, C136).

// scriptUI answers the pages in their order and writes down what they showed.
type scriptUI struct {
	t         *testing.T
	passwords []string
	overviews []error
	choices   []int
	actions   []Action
	forms     []map[string]string // {} takes what the fields hold
	edits     []func(EditPage) error
	onStep    func(id string, p ProgressPage)

	mu       *sync.Mutex
	log      []string
	pages    []PasswordPage
	given    [][]byte
	overview []OverviewPage
	results  []ResultPage
	choice   []ChoicePage
	form     []FormPage
}

func (u *scriptUI) Form(_ context.Context, p FormPage) (map[string]string, error) {
	u.form = append(u.form, p)
	v, ok := take(&u.forms)
	if !ok {
		return nil, ErrCancelled
	}
	if len(v) == 0 {
		v = map[string]string{}
		for _, f := range p.Fields {
			v[f.ID] = f.Value
		}
	}
	for _, f := range p.Fields {
		if f.Check != nil && f.Check(v[f.ID]) != "" {
			u.t.Errorf("%s: %q is not valid", f.ID, v[f.ID])
		}
	}
	return v, nil
}

func (u *scriptUI) Edit(_ context.Context, p EditPage) error {
	f, ok := take(&u.edits)
	if !ok {
		return ErrCancelled
	}
	return f(p)
}

// cleared checks that every password was overwritten and is on no page.
func (u *scriptUI) cleared() {
	u.t.Helper()
	for i, b := range u.given {
		if strings.Trim(string(b), "\x00") != "" {
			u.t.Errorf("password %d was not cleared", i)
		}
	}
	for _, r := range u.results {
		if strings.Contains(r.Details+r.all(), "pw") {
			u.t.Errorf("a password in the result: %+v", r)
		}
	}
}

func (u *scriptUI) add(format string, a ...any) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.log = append(u.log, fmt.Sprintf(format, a...))
}

func take[T any](q *[]T) (v T, ok bool) {
	if len(*q) == 0 {
		return v, false
	}
	v = (*q)[0]
	*q = (*q)[1:]
	return v, true
}

func (u *scriptUI) Password(_ context.Context, p PasswordPage) ([]byte, error) {
	u.pages = append(u.pages, p)
	pw, ok := take(&u.passwords)
	if !ok {
		return nil, ErrCancelled
	}
	b := []byte(pw)
	u.given = append(u.given, b)
	return b, nil
}

func (u *scriptUI) Choose(_ context.Context, p ChoicePage) (int, error) {
	u.choice = append(u.choice, p)
	i, ok := take(&u.choices)
	if !ok || i < 0 {
		return p.Cancel, ErrCancelled
	}
	return i, nil
}

func (u *scriptUI) Overview(_ context.Context, p OverviewPage) error {
	u.overview = append(u.overview, p)
	err, ok := take(&u.overviews)
	if !ok {
		return ErrCancelled
	}
	return err
}

func (u *scriptUI) Result(_ context.Context, p ResultPage) (Action, error) {
	u.results = append(u.results, p)
	a, _ := take(&u.actions)
	return a, nil
}

func (u *scriptUI) Progress(p ProgressPage) Progress { return &scriptProgress{u, p} }

type scriptProgress struct {
	u *scriptUI
	p ProgressPage
}

func (s *scriptProgress) Begin(id string) {
	s.u.add("> %s", id)
	if s.u.onStep != nil {
		s.u.onStep(id, s.p)
	}
}
func (s *scriptProgress) OK(t string)   { s.u.add("ok %s", t) }
func (s *scriptProgress) Warn(t string) { s.u.add("warn %s", t) }
func (s *scriptProgress) Info(t string) { s.u.add("info %s", t) }
func (s *scriptProgress) End()          { s.u.add("end") }
func (s *scriptProgress) Fail()         { s.u.add("failed") }
func (s *scriptProgress) Done()         { s.u.add("all done") }

func (u *scriptUI) result(i int) ResultPage {
	u.t.Helper()
	if i >= len(u.results) {
		u.t.Fatalf("no result page %d; log %q", i, u.log)
	}
	return u.results[i]
}

func (p ResultPage) all() string {
	return p.Title + "\n" + strings.Join(slices.Concat(p.Done, p.Text, p.Notes, p.Kept, p.Todo), "\n")
}

// Run is install.sh --app.
func (m *fakeMac) Run(ctx context.Context, cmd string, pw []byte, t Terminal) error {
	m.mu.Lock()
	m.calls = append(m.calls, "[app] "+cmd[:strings.Index(cmd, "--app")+5])
	script, good := m.script, string(pw) == m.password
	m.mu.Unlock()
	clear(pw)
	if !good {
		return errSudo
	}
	nonce := cmd[strings.LastIndex(cmd, " ")+1:]
	done := make(chan error, 1)
	go func() { done <- script(t, nonce) }()
	select {
	case err := <-done:
		if err == nil && !strings.Contains(cmd, "/uninstall.sh ") {
			m.installed(cmd)
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// play writes lines of the protocol; "?x" asks x and expects yes, "!text" is raw output.
func play(lines ...string) func(Terminal, string) error {
	return func(t Terminal, nonce string) error {
		for _, l := range lines {
			switch {
			case strings.HasPrefix(l, "!"):
				io.WriteString(t.Out, l[1:]+"\r\n")
			case strings.HasPrefix(l, "?"):
				io.WriteString(t.Out, "\r\n@"+nonce+"\task\t"+l[1:]+"\r\n")
				if a := <-t.In; a != "yes" {
					began := "no"
					if l != "?confirm" {
						began = "yes"
					}
					io.WriteString(t.Out, "\r\n@"+nonce+"\tstop\t"+began+"\tYou said "+a+".\r\n")
					return &ssh.ExitError{}
				}
			case l == "interrupt":
				<-t.Interrupt
			case l == "lost":
				return io.EOF
			case l == "exit 1":
				return &ssh.ExitError{}
			default:
				io.WriteString(t.Out, "\r\n@"+nonce+"\t"+l+"\r\n")
			}
		}
		return nil
	}
}

var start = []string{"hello\t1", "plan\tnew\tMode: dry run → supervised", "plan\tsame\tThe firewall rules are there", "plan\tname\tAccount: Muster", "?confirm", "step\tprepare"}

var whole = append(append([]string{}, start...), "!Warning: noise", "ok\tReading tools", "step\tprogram", "step\tmodel", "info\t3.1 GB downloaded", "step\tstart", "step\tpc", "done\tsupervised\tyes")

// paired is a PC that is set up, with the window's UI.
func paired(t *testing.T) (*pc, *scriptUI) {
	t.Helper()
	p := ready(t)
	return p, p.ui
}

func update(t *testing.T, p *pc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := MacUpdate(ctx, p.env); err != nil {
		t.Fatal(err)
	}
	p.ui.cleared()
}

func TestMacUpdate(t *testing.T) {
	p, u := paired(t)
	p.mac.files["policy.yaml"] = []byte("mine")
	u.passwords, u.overviews = []string{"pw"}, []error{nil}
	update(t, p)
	o := u.overview[0]
	if o.Button != "Install" || o.Careful || len(o.New) != 1 || len(o.Same) != 1 || len(o.Names) != 1 || o.Title != "TidySafe on the Mac is up to date" {
		t.Errorf("overview %+v", o)
	}
	r := u.result(0)
	if r.Kind != ResultDone || r.Title != "TidySafe is up to date" || !strings.Contains(r.all(), "nothing is filed without your approval") || !strings.Contains(r.Details, "Warning: noise") {
		t.Errorf("result %+v", r)
	}
	// The list is shown when the login begins, with Stop when the installer does, and after the overview.
	want := "> login|end|> copy|> login|end|> copy|> copy|> login|end|> copy|> copy|> prepare|ok Reading tools|> program|> model|info 3.1 GB downloaded|> start|> pc|> test|ok Connected|all done"
	if got := r.track(t); got != wholeTrack {
		t.Errorf("steps on the result page: %s", got)
	}
	if got := strings.Join(u.log, "|"); got != want {
		t.Errorf("progress\n got %s\nwant %s", got, want)
	}
	if string(p.mac.files["policy.yaml"]) != "mine" || string(p.mac.files["install.sh"]) != "kit:install.sh" {
		t.Errorf("files %q", p.mac.files)
	}
	if c := p.mac.log(); c[len(c)-1] != "[app] "+installerCmd("in-force", "")+" --app" {
		t.Errorf("commands %q", c)
	}
}

// Versions are shown as dates, and an app older than the Mac says so (§20.3.1, C134).
func TestOverviewVersions(t *testing.T) {
	const older, newer = "20261222T2023Z.d3f2b90", "v1.0.0+20261222T2101Z.fe5b3a4"
	same := Event{EventPlan, []string{"same", "x"}}
	diff := Event{EventPlan, []string{"new", "y"}}
	e := &Env{Zone: time.FixedZone("CET", 3600)}
	for _, c := range []struct {
		app, mac string
		plan     Event
		want     string
		careful  bool
	}{
		{newer, older, diff, "Update TidySafe on the Mac|On the Mac: 22 December 2026, 21:23|This app: 1.0.0, 22 December 2026, 22:01||Install", false},
		{newer, "d3f2b90", diff, "Update TidySafe on the Mac|On the Mac: an earlier version|This app: 1.0.0, 22 December 2026, 22:01||Install", false},
		{older, older, same, "TidySafe on the Mac is up to date|On the Mac: 22 December 2026, 21:23|This app: 22 December 2026, 21:23||Repair", false},
		{older, newer, diff, "This app is older than TidySafe on the Mac|On the Mac: 1.0.0, 22 December 2026, 22:01|This app: 22 December 2026, 21:23|Installing would be a step back. Better use the newer tidysafe-pc.exe.|Install older version", true},
		{older, "", diff, "Install TidySafe on the Mac|This app: 22 December 2026, 21:23||Install", false},
	} {
		e.Version = c.app
		p := e.versionPage(c.mac, []Event{c.plan})
		s := []string{p.Title}
		for _, f := range p.Facts {
			s = append(s, f.Name+": "+f.Value)
		}
		if got := strings.Join(append(s, p.Warning, p.Button), "|"); got != c.want || p.Careful != c.careful {
			t.Errorf("app %s, Mac %q:\n got %s\nwant %s", c.app, c.mac, got, c.want)
		}
	}
}

// How a run can end: which page is shown, and what it says about the Mac (§20.3.1).
func TestRunEnds(t *testing.T) {
	at := func(n int, more ...string) []string { return append(append([]string{}, whole[:n]...), more...) }
	for _, c := range []struct {
		name    string
		script  []string
		running bool
		kind    ResultKind
		want    []string
		not     string
	}{
		{"refused before anything changed", []string{"hello\t1", "stop\tno\tHomebrew is missing on the Mac."}, true, ResultUnchanged, []string{"Nothing was changed", "Homebrew is missing"}, "TidySafe runs"},
		{"on the way, stopped", at(9, "stop\tyes\tThe disk is full."), false, ResultIncomplete, []string{"not complete", "The disk is full.", "does not run on the Mac at the moment", "Installing again continues"}, ""},
		{"on the way, runs", at(9, "stop\tyes\tA check failed.", "stop\tno\tsecond"), true, ResultIncomplete, []string{"A check failed.", "TidySafe runs on the Mac."}, "second"},
		{"no reason", at(8, "exit 1"), false, ResultIncomplete, []string{"without saying why"}, ""},
		{"exit 0 without done", at(8), false, ResultIncomplete, []string{"ended too early"}, "up to date"},
		{"lost before the begin", []string{"hello\t1", "lost"}, true, ResultLost, []string{"The connection to the Mac was lost", "Nothing was changed"}, ""},
		{"lost on the way", at(8, "lost"), true, ResultLost, []string{"not known whether TidySafe runs", "No document was changed"}, "TidySafe runs on the Mac."},
		{"with a warning", at(13, "warn\tOnce, at the Mac: Keep Downloaded.", "done\tdry_run\tyes"), true, ResultNotes, []string{"with 1 note", "Keep Downloaded", "dry run"}, ""},
		{"other protocol", []string{"hello\t2", "interrupt"}, true, ResultUnchanged, []string{"newest tidysafe-pc.exe"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, u := paired(t)
			p.mac.script, p.mac.running = play(c.script...), c.running
			u.passwords, u.overviews = []string{"pw"}, []error{nil}
			update(t, p)
			r := u.result(0)
			if r.Kind != c.kind {
				t.Errorf("kind %d, want %d: %+v", r.Kind, c.kind, r)
			}
			for _, w := range c.want {
				if !strings.Contains(r.all(), w) {
					t.Errorf("%q is missing in\n%s", w, r.all())
				}
			}
			if c.not != "" && strings.Contains(r.all(), c.not) {
				t.Errorf("%q in\n%s", c.not, r.all())
			}
		})
	}
}

// The connection can break in every step; the run ends each time and Try again completes it.
func TestLostInEveryStep(t *testing.T) {
	for n := range whole {
		p, u := paired(t)
		first := true
		lost, good := play(append(append([]string{}, whole[:n]...), "lost")...), play(whole...)
		p.mac.script = func(tm Terminal, nonce string) error {
			if first {
				first = false
				return lost(tm, nonce)
			}
			return good(tm, nonce)
		}
		u.passwords, u.overviews, u.actions = []string{"pw", "pw"}, []error{nil, nil}, []Action{ActionAgain}
		update(t, p)
		if r := u.result(0); r.Kind != ResultLost || r.Again == "" {
			t.Errorf("line %d: %+v", n, r)
		}
		if r := u.result(1); r.Kind != ResultDone {
			t.Errorf("line %d, again: %+v", n, r)
		}
	}
}

func TestStopAndQuestions(t *testing.T) {
	// No in the overview: nothing more is shown, and the script gets "stop".
	p, u := paired(t)
	u.passwords, u.overviews = []string{"pw"}, []error{ErrCancelled}
	update(t, p)
	if len(u.results) != 0 {
		t.Errorf("results %+v", u.results)
	}
	// Stop on the way.
	p, u = paired(t)
	p.mac.script = play(append(append([]string{}, start...), "interrupt", "stop\tyes\tYou stopped the installation.")...)
	u.passwords, u.overviews = []string{"pw"}, []error{nil}
	u.onStep = func(id string, pg ProgressPage) {
		if id == "prepare" {
			pg.Stop()
		}
	}
	update(t, p)
	if r := u.result(0); r.Kind != ResultIncomplete || !strings.Contains(r.all(), "You stopped the installation.") {
		t.Errorf("%+v", r)
	}
	// The disk, twice; the steps are still there afterwards.
	p, u = paired(t)
	p.mac.script = play(append(append([]string{}, start...), "step\tstart", "?disk-access", "?disk-access", "done\tlive\tno")...)
	u.passwords, u.overviews, u.choices = []string{"pw"}, []error{nil}, []int{1, 1}
	update(t, p)
	if r := u.result(0); r.Kind != ResultDone || len(u.choice) != 2 || u.log[len(u.log)-4] != "> start" {
		t.Errorf("%+v %q", r, u.log)
	}
	// An unknown question is answered with stop.
	p, u = paired(t)
	p.mac.script = play(append(append([]string{}, start...), "?color")...)
	u.passwords, u.overviews = []string{"pw"}, []error{nil}
	update(t, p)
	if r := u.result(0); r.Kind != ResultIncomplete || !strings.Contains(r.all(), "You said stop.") {
		t.Errorf("%+v", r)
	}
}

func TestSignIn(t *testing.T) {
	// Three wrong passwords, each cleared.
	p, u := paired(t)
	u.passwords = []string{"a", "b", "c", "pw"}
	update(t, p)
	if len(u.pages) != 3 || u.pages[0].Problem != "" || u.pages[1].Problem == "" || u.result(0).Title != "The Mac did not accept the password" {
		t.Errorf("%+v %+v", u.pages, u.results)
	}
	// Not an administrator: sudo refuses.
	p, u = paired(t)
	p.mac.script = func(Terminal, string) error { return fmt.Errorf("%w: sudo refused", errSudo) }
	u.passwords = []string{"pw"}
	update(t, p)
	if r := u.result(0); r.Kind != ResultUnchanged || !strings.Contains(r.all(), "administrator") {
		t.Errorf("%+v", r)
	}
	// Not reachable, then again.
	p, u = paired(t)
	n, login := 0, p.env.Login
	p.env.Login = func(ctx context.Context, c pcapp.Config, pw []byte) (Mac, error) {
		if n++; n == 1 {
			return nil, errors.New("dial tcp: timeout")
		}
		return login(ctx, c, pw)
	}
	u.passwords, u.overviews, u.actions = []string{"pw", "pw"}, []error{nil}, []Action{ActionAgain}
	update(t, p)
	if u.result(0).Title != "The Mac is not reachable" || u.result(1).Kind != ResultDone {
		t.Errorf("%+v", u.results)
	}
	// Another host key.
	p, u = paired(t)
	p.env.Login = func(context.Context, pcapp.Config, []byte) (Mac, error) { return nil, pcapp.ErrHostKey }
	u.passwords = []string{"pw"}
	update(t, p)
	if u.result(0).Title != "The Mac's identity has changed" {
		t.Errorf("%+v", u.results)
	}
	// A build without a kit says so before it writes anything.
	p, u = paired(t)
	p.env.Kit = embeddedKit{}
	u.passwords = []string{"pw"}
	update(t, p)
	if r := u.result(0); !strings.Contains(r.all(), "carries no Mac program") || strings.Contains(strings.Join(p.mac.log(), "\n"), "write") {
		t.Errorf("%+v %q", r, p.mac.log())
	}
	// Setup is not finished.
	p, u = paired(t)
	cfg, _ := pcapp.LoadConfig(p.env.Files.Config())
	cfg.AdminUser = ""
	pcapp.SaveConfig(p.env.Files.Config(), cfg)
	update(t, p)
	if u.result(0).Title != "Setup is not finished" {
		t.Errorf("%+v", u.results)
	}
}

// An update from before C137, or of a Mac that does not know this PC's token: the installer makes a new
// token, the app gets it. A token that works stays (§20.3.1).
func TestMacUpdateToken(t *testing.T) {
	for _, c := range []struct {
		name  string
		older bool
		token string // on the PC, "" = the Mac's
	}{{name: "works"}, {name: "older Mac", older: true}, {name: "refused", token: "ts_" + strings.Repeat("Z", 30)}} {
		p, u := paired(t)
		if c.token != "" {
			pcapp.SaveToken(fakeDPAPI{}, p.env.Files.Token(), c.token)
		}
		p.older, p.mac.asked = c.older, nil
		p.mac.script = func(tm Terminal, nonce string) error {
			p.older = false
			return play(whole...)(tm, nonce)
		}
		u.passwords, u.overviews = []string{"pw"}, []error{nil}
		update(t, p)
		if r := u.result(0); r.Kind != ResultDone {
			t.Errorf("%s: %+v", c.name, r)
		}
		if asked := string(p.mac.asked) == "PC1\n"; asked != (c.name != "works") {
			t.Errorf("%s: asked for a token: %v", c.name, asked)
		}
		if tok, err := pcapp.LoadToken(fakeDPAPI{}, p.env.Files.Token()); err != nil || tok != p.token || p.mac.token != "" {
			t.Errorf("%s: token %q %v", c.name, tok, err)
		}
	}
}

// The new program is started on a PC of an earlier version, with a Mac from before C137: one password and
// one overview, then both have the new version and this PC a token of its own.
func TestSetupFromBeforeTokens(t *testing.T) {
	p := ready(t)
	os.WriteFile(p.env.Self, []byte("newer exe"), 0o755)
	pcapp.SaveToken(fakeDPAPI{}, p.env.Files.Token(), "ts_"+strings.Repeat("Z", 30))
	p.sys.protocols = map[string]string{"tidysafe": "old", "tidysafe-edit-rules": "old", "tidysafe-edit-settings": "old"}
	p.older, p.mac.version, p.mac.asked = true, "v-old", nil
	p.mac.script = func(tm Terminal, nonce string) error {
		p.older = false
		return play(whole...)(tm, nonce)
	}
	r := p.setup(Options{}, scriptUI{choices: []int{1}, passwords: []string{"pw"}, overviews: []error{nil}, actions: []Action{ActionOpen}})
	tok, _ := pcapp.LoadToken(fakeDPAPI{}, p.env.Files.Token())
	if r.Kind != ResultDone || tok != p.token || string(p.mac.asked) != "PC1\n" || p.mac.logins != 1 || len(p.sys.protocols) != 1 {
		t.Errorf("%+v, token %q, asked %q, %d logins, links %v", r, tok, p.mac.asked, p.mac.logins, p.sys.protocols)
	}
}
