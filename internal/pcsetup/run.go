package pcsetup

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/version"
)

// A run of install.sh for the maintenance window (§20.3.1, §20.3.2, C136).

// The steps the app does itself, before and after those of the script.
const (
	stepCopy = "copy"
	stepTest = "test"
)

// installSteps are all steps of an installation in the window.
func installSteps() []InstallStep {
	s := []InstallStep{{stepCopy, "Copy TidySafe to the Mac"}}
	s = append(s, InstallSteps...)
	return append(s, InstallStep{stepTest, "Test the connection"})
}

// installRun is one run of the installer.
type installRun struct {
	e        *Env
	settings string // in-force or new
	title    string // of the progress page
	// overview gets the lines of the script and returns the page.
	overview func(plan []Event) OverviewPage
	more     []InstallStep      // after the connection test
	back     string             // the button that leaves a failed run; "" = Close
	key      ed25519.PrivateKey // of this PC, nil if there is none
	token    string             // of this PC, "" if the installer makes a new one

	began    bool // the script had begun to change something
	stepped  bool // a step was seen
	done     bool
	mode     string
	signed   bool
	reason   string
	lost     bool
	warnings []string
	parser   *Parser
	mu       sync.Mutex // parser, which the window reads for Details
}

// installFailed is a run that did not end with "done".
type installFailed struct{ r *installRun }

func (f installFailed) Error() string { return f.r.reason }

func newNonce() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (r *installRun) details() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.parser.Details()
}

// run copies the kit, runs the script and answers its questions. nil: everything is installed and p
// still shows the progress; ErrCancelled: the user said no in the overview; installFailed: anything else.
func (r *installRun) run(ctx context.Context, m Mac, password []byte) (Progress, error) {
	defer clear(password)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	nonce := newNonce()
	r.parser = NewParser(nonce)
	stop := make(chan struct{}, 1)
	page := ProgressPage{Title: r.title, Steps: append(installSteps(), r.more...), Details: r.details,
		StopText: "TidySafe on the Mac may stay stopped until you install again. Your documents are not affected.",
		Stop: func() {
			select {
			case stop <- struct{}{}:
			default:
			}
		}}
	p := &shownProgress{ui: r.e.UI, page: page}
	p.open()
	p.Begin(stepCopy)
	copied := make(chan error, 1)
	go func() { copied <- r.e.copyKitQuiet(ctx, m) }()
	select {
	case err := <-copied:
		if err != nil {
			p.Fail()
			return p, r.fail(err)
		}
	case <-stop:
		cancel()
		<-copied
		p.Fail()
		r.reason = "You stopped the installation."
		return p, installFailed{r}
	}

	events := make(chan Event, 256)
	in := make(chan string, 1)
	ended := make(chan error, 1)
	go func() {
		out := writerFunc(func(b []byte) (int, error) {
			r.mu.Lock()
			evs := r.parser.Write(b)
			r.mu.Unlock()
			for _, ev := range evs {
				select {
				case events <- ev:
				case <-ctx.Done(): // nobody reads any more
					return 0, ctx.Err()
				}
			}
			return len(b), nil
		})
		err := m.Run(ctx, installerCmd(r.settings, nonce), password, Terminal{Out: out, In: in, Interrupt: stop})
		r.mu.Lock()
		evs := r.parser.Close()
		r.mu.Unlock()
		for _, ev := range evs {
			select {
			case events <- ev:
			case <-ctx.Done():
			}
		}
		ended <- err
	}()

	var plan []Event
	var cancelled bool
	handle := func(ev Event) {
		switch ev.Kind {
		case EventHello:
			if ev.Fields[0] != ProtocolVersion {
				r.reason = "The installer on the Mac speaks another version than this app. Use the newest tidysafe-pc.exe."
				cancel()
			}
		case EventPlan:
			plan = append(plan, ev)
		case EventAsk:
			answer := "stop"
			switch ev.Fields[0] {
			case "confirm":
				err := r.e.UI.Overview(ctx, r.overview(plan))
				if cancelled = err != nil; !cancelled {
					answer = "yes"
				}
				p.open()
			case "disk-access":
				if r.askDisk(ctx) {
					answer = "yes"
				}
				p.open()
			}
			in <- answer
		case EventStep:
			r.stepped = true
			p.Begin(ev.Fields[0])
		case EventOK:
			p.OK(ev.Fields[0])
		case EventWarn:
			r.warnings = append(r.warnings, ev.Fields[0])
			p.Warn(ev.Fields[0])
		case EventInfo:
			p.Info(ev.Fields[0])
		case EventStop:
			if r.reason == "" { // the first one counts
				r.reason, r.began = ev.Fields[1], ev.Fields[0] == "yes"
			}
		case EventDone:
			r.done, r.mode, r.signed = true, ev.Fields[0], ev.Fields[1] == "yes"
		}
	}
	var err error
	for running := true; running; {
		select {
		case ev := <-events:
			handle(ev)
		case err = <-ended:
			running = false
		}
	}
	for len(events) > 0 { // what the script wrote last
		handle(<-events)
	}
	switch {
	case cancelled:
		return p, ErrCancelled
	case r.done:
		return p, nil
	}
	p.Fail()
	if r.reason != "" {
		return p, installFailed{r}
	}
	r.began = r.stepped
	return p, r.fail(err)
}

// shownProgress is the progress page of a run. A question replaces the page; open shows it again
// with everything that happened before.
type shownProgress struct {
	ui    UI
	page  ProgressPage
	calls []func(Progress)
	p     Progress
}

func (s *shownProgress) open() {
	s.p = s.ui.Progress(s.page)
	for _, c := range s.calls {
		c(s.p)
	}
}

func (s *shownProgress) do(c func(Progress)) {
	s.calls = append(s.calls, c)
	c(s.p)
}

func (s *shownProgress) Begin(id string)  { s.do(func(p Progress) { p.Begin(id) }) }
func (s *shownProgress) OK(text string)   { s.do(func(p Progress) { p.OK(text) }) }
func (s *shownProgress) Warn(text string) { s.do(func(p Progress) { p.Warn(text) }) }
func (s *shownProgress) Info(text string) { s.p.Info(text) }
func (s *shownProgress) Fail()            { s.p.Fail() }
func (s *shownProgress) Done()            { s.p.Done() }

// fail puts an error of the connection or the kit into words.
func (r *installRun) fail(err error) error {
	var ee *ssh.ExitError
	switch {
	case errors.As(err, &ee):
		r.reason = "The installer on the Mac ended without saying why; the details show its last lines."
	case err == nil:
		r.reason = "The installer on the Mac ended too early; the details show its last lines."
	case errors.Is(err, ErrNoKit), errors.Is(err, errSudo), errors.Is(err, errKitWrite):
		r.reason = sentence(err.Error())
	default:
		r.reason, r.lost = "The connection to the Mac was lost.", true
	}
	return installFailed{r}
}

// askDisk is the question in between (B3): macOS blocks the external disk.
func (r *installRun) askDisk(ctx context.Context) bool {
	i, err := r.e.UI.Choose(ctx, ChoicePage{Title: "The Mac has to allow access to the disk", Primary: 1, Cancel: 0,
		Buttons: []string{"Stop", "Check again"},
		Blocks: []Block{
			{Kind: BlockText, Text: "Please do this at the Mac's screen. The right page of System Settings is open there if you are logged in: Privacy & Security, Full Disk Access."},
			{Kind: BlockStep, Text: "Find tidysafe in the list and switch it on. Already on? Switch it off and on again."},
			{Kind: BlockStep, Text: "Not in the list? Press +, then Cmd+Shift+G, enter this path and choose Open:"},
			{Kind: BlockCode, Text: "/usr/local/bin/tidysafe"},
			{Kind: BlockStep, Text: "Still not working? Remove tidysafe from the list with −, then do step 2."},
		}})
	return err == nil && i == 1
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

var _ io.Writer = writerFunc(nil)

var errKitWrite = errors.New("the installer could not be copied to the Mac")

// copyKitQuiet writes the kit without policy.yaml and rules.yaml: a fresh installer for every run
// (C136). Those two are written only if the Mac has none.
func (e *Env) copyKitQuiet(ctx context.Context, m Mac) error {
	k := e.Kit
	if k == nil {
		k = EmbeddedKit
	}
	for _, f := range kitFiles {
		if f.missing {
			if _, err := m.Output(ctx, existsCmd(f.name), nil); err == nil {
				continue // the user's own file
			}
		}
		b, err := k.Read(f.src)
		if err != nil {
			return err
		}
		if err := macWrite(ctx, m, f.name, b); err != nil {
			var ce *CommandError
			if errors.As(err, &ce) {
				return fmt.Errorf("%w: %v", errKitWrite, err)
			}
			return err
		}
	}
	return nil
}

// sentence makes a finished sentence of an error text.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.ContainsAny(s[len(s)-1:], ".!?") {
		s += "."
	}
	return s
}

// --- Login ---

// errStop: a page said why the run ends; the user closed it.
var errStop = errors.New("the run has ended")

// signIn asks for the Mac password and logs in. After three wrong ones, or without a Mac, it shows a
// page of its own and returns errStop or errAgain.
func (e *Env) signIn(ctx context.Context, cfg pcapp.Config, why string) (Mac, []byte, error) {
	if cfg.AdminUser == "" {
		return nil, nil, e.stopPage(ctx, "Setup is not finished", "This PC does not know your admin user on the Mac yet. Run setup again.")
	}
	login := e.Login
	if login == nil {
		login = SSHLogin
	}
	page := PasswordPage{Title: "Sign in to the Mac", Text: why, Label: "Password", Button: "Sign in",
		Facts: []Fact{{"Mac", cfg.Host}, {"User", cfg.AdminUser}}, Note: "It is used for this run only and never saved."}
	for try := 1; ; try++ {
		pw, err := e.UI.Password(ctx, page)
		if err != nil {
			return nil, nil, err
		}
		e.UI.Progress(ProgressPage{Title: "Signing in to the Mac", Steps: []InstallStep{{"login", "Connect to " + cfg.Host}}}).Begin("login")
		m, err := login(ctx, cfg, pw)
		if err == nil {
			return m, pw, nil
		}
		clear(pw)
		switch {
		case errors.Is(err, ErrWrongPassword) && try < 3:
			page.Problem = "The Mac did not accept this password. Try again."
		case errors.Is(err, ErrWrongPassword):
			return nil, nil, e.stopPage(ctx, "The Mac did not accept the password", "Three passwords were wrong. It is the password with which "+cfg.AdminUser+" logs in at the Mac's screen.")
		case errors.Is(err, pcapp.ErrHostKey):
			return nil, nil, e.stopPage(ctx, "The Mac's identity has changed", "The Mac at "+cfg.Host+" shows another key than the one this PC knows. That is expected after the Mac was reinstalled or replaced. Run setup: it shows both keys and asks which one is right. No password was sent.")
		default:
			if e.unreachablePage(ctx, cfg, err) {
				try--
				page.Problem = ""
				continue
			}
			return nil, nil, errStop
		}
	}
}

// unreachablePage says that the Mac does not answer; again: the user wants to try again.
func (e *Env) unreachablePage(ctx context.Context, cfg pcapp.Config, cause error) (again bool) {
	a, err := e.UI.Result(ctx, ResultPage{Kind: ResultUnchanged, Title: "The Mac is not reachable", Again: "Try again",
		Text: []string{"No connection to " + cfg.SSHAddr() + ". Is the Mac on, and are both on the same network? On the Mac, Remote Login has to be on (System Settings, General, Sharing)."}, Details: cause.Error()})
	return err == nil && a == ActionAgain
}

func (e *Env) stopPage(ctx context.Context, title, text string) error {
	e.UI.Result(ctx, ResultPage{Kind: ResultUnchanged, Title: title, Text: []string{text}})
	return errStop
}

// --- Overview ---

// planPage makes the overview from the lines of the script.
func planPage(title string, facts []Fact, plan []Event) OverviewPage {
	p := OverviewPage{Title: title, Facts: facts, Button: "Install",
		Text: "TidySafe is stopped for a few minutes meanwhile. Your documents are not changed."}
	for _, ev := range plan {
		text := ev.Fields[1]
		switch ev.Fields[0] {
		case "new":
			p.New = append(p.New, text)
		case "same":
			p.Same = append(p.Same, text)
		case "warn":
			p.Notes = append(p.Notes, text)
		case "name":
			p.Names = append(p.Names, text)
		}
	}
	if len(p.New) == 0 {
		p.Text = "Everything is set up. Installing again repairs it. TidySafe is stopped for a few minutes meanwhile. Your documents are not changed."
		p.Button = "Repair"
	}
	return p
}

// versionPage adds the versions of the Mac ("" = none) and of this app to the overview.
func (e *Env) versionPage(mac string, plan []Event) OverviewPage {
	title := "Update TidySafe on the Mac"
	cmp := version.Compare(mac, e.Version)
	switch {
	case mac == "":
		title = "Install TidySafe on the Mac"
	case cmp == version.Same:
		title = "TidySafe on the Mac is up to date"
	}
	var facts []Fact
	if mac != "" {
		onMac := e.versionText(mac)
		if !version.Parse(mac).OK && version.Parse(e.Version).OK {
			onMac = "an earlier version"
		}
		facts = append(facts, Fact{"On the Mac", onMac})
	}
	p := planPage(title, append(facts, Fact{"This app", e.versionText(e.Version)}), plan)
	if mac != "" && cmp == version.Newer {
		p.Title = "This app is older than TidySafe on the Mac"
		p.Warning = "Installing would be a step back. Better use the newer tidysafe-pc.exe."
		p.Button, p.Careful = "Install older version", true
	}
	return p
}

// --- Update the Mac… ---

// MacUpdate is Update the Mac… (§20.3.1, C136): sign in, overview, installer, result. It also repairs
// an installation of the same version.
func MacUpdate(ctx context.Context, e *Env) error {
	cfg, err := pcapp.LoadConfig(e.Files.Config())
	if err != nil {
		return ended(e.stopPage(ctx, "Setup is not finished", "This PC is not connected to a Mac yet. Run setup first."))
	}
	for {
		again, err := e.macUpdateOnce(ctx, cfg)
		if !again || err != nil {
			return ended(err)
		}
	}
}

// ended turns the ends the user has already seen into nil.
func ended(err error) error {
	if errors.Is(err, errStop) || errors.Is(err, ErrCancelled) || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func (e *Env) macUpdateOnce(ctx context.Context, cfg pcapp.Config) (again bool, err error) {
	m, pw, err := e.signIn(ctx, cfg, "To install the update, TidySafe needs your Mac password.")
	if err != nil {
		return false, err
	}
	defer m.Close()
	mac := macVersion(ctx, m)
	r := &installRun{e: e, settings: "in-force", title: "Installing on the Mac",
		overview: func(plan []Event) OverviewPage { return e.versionPage(mac, plan) }}
	if err := r.askAccess(ctx, m, cfg); err != nil {
		clear(pw)
		return true, e.stopPage(ctx, "The Mac could not be prepared", sentence(err.Error()))
	}
	p, err := r.run(ctx, m, pw)
	if errors.Is(err, ErrCancelled) {
		return false, err
	}
	if err != nil {
		return e.failedPage(ctx, m, r)
	}
	r.noteConnection(ctx, m, p, cfg)
	p.Done()
	_, err = e.UI.Result(ctx, r.donePage("TidySafe is up to date"))
	return false, err
}

// askAccess reads what this PC signs in with. If the Mac does not accept it now, the installer makes a
// new token: before C137 all PCs had one together, which opens nothing any more.
func (r *installRun) askAccess(ctx context.Context, m Mac, cfg pcapp.Config) error {
	e := r.e
	key, err := pcapp.LoadKey(e.Sys.Protector(), e.Files.Key())
	if err != nil {
		return nil // setup is not finished; the last step says so
	}
	r.key = key
	if t, err := pcapp.LoadToken(e.Sys.Protector(), e.Files.Token()); err == nil {
		if _, _, err = ConnectionTest(ctx, e.dialer(cfg, key), cfg, t); err == nil {
			r.token = t
			return nil
		}
	}
	return e.wantToken(ctx, m)
}

// noteConnection is the last step of an update: it fetches the new token if there is one (the running app
// takes it over by itself) and tests the connection. One that does not work is a note.
func (r *installRun) noteConnection(ctx context.Context, m Mac, p Progress, cfg pcapp.Config) {
	p.Begin(stepTest)
	note := func(w string) {
		r.warnings = append(r.warnings, w)
		p.Warn(w)
	}
	if r.key == nil {
		note("This PC is not connected yet: run setup.")
		return
	}
	if r.token == "" {
		t, left, err := r.e.fetchToken(ctx, m)
		if err != nil {
			note("This PC is not connected yet: " + sentence(err.Error()))
			return
		}
		if r.token = t; left != "" {
			note(left)
		}
	}
	if _, err := r.e.waitConnection(ctx, cfg, r.key, r.token); err != nil {
		note("The connection from this PC does not work yet: " + sentence(err.Error()))
		return
	}
	p.OK("Connected")
}

// waitConnection tests the app's own way to the Mac and returns the Mac's version. The daemon has just
// started, so it gets half a minute.
func (e *Env) waitConnection(ctx context.Context, cfg pcapp.Config, key ed25519.PrivateKey, token string) (string, error) {
	wait := e.TestTimeout
	if wait == 0 {
		wait = 30 * time.Second
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(min(2*time.Second, wait/10)) {
		_, v, err := ConnectionTest(ctx, e.dialer(cfg, key), cfg, token)
		if err == nil || time.Now().After(deadline) || ctx.Err() != nil {
			return v, err
		}
	}
}

var modeText = map[string]string{
	"dry_run":    "TidySafe runs in dry run: it only shows what it would do. Nothing is filed.",
	"supervised": "TidySafe runs supervised: nothing is filed without your approval.",
	"live":       "TidySafe runs live: clear documents are filed without asking, the others wait for you.",
}

func (r *installRun) donePage(title string) ResultPage {
	p := ResultPage{Kind: ResultDone, Title: title, Details: r.details()}
	if t := modeText[r.mode]; t != "" {
		p.Text = append(p.Text, t)
	}
	r.warnings = slices.Compact(r.warnings)
	if n := len(r.warnings); n > 0 {
		p.Kind, p.Notes = ResultNotes, r.warnings
		p.Title = "TidySafe runs, with 1 note"
		if n > 1 {
			p.Title = "TidySafe runs, with " + strconv.Itoa(n) + " notes"
		}
	}
	return p
}

const macStatusCmd = "/usr/local/bin/tidysafe status"

// failedPage says what is known about the Mac now; it does not guess.
func (e *Env) failedPage(ctx context.Context, m Mac, r *installRun) (again bool, err error) {
	p := ResultPage{Text: []string{r.reason}, Details: r.details(), Again: "Try again", Close: r.back}
	switch {
	case r.lost:
		p.Kind, p.Title = ResultLost, "The connection to the Mac was lost"
		p.Text = []string{"It is not known whether TidySafe runs on the Mac now."}
		if r.began {
			p.Text = append(p.Text, "No document was changed. Installing again continues.")
		} else {
			p.Text = []string{"Nothing was changed on the Mac."}
		}
	case !r.began:
		p.Kind, p.Title = ResultUnchanged, "Nothing was changed"
	default:
		p.Kind, p.Title = ResultIncomplete, "The installation is not complete"
		sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, serr := m.Output(sctx, macStatusCmd, nil)
		cancel()
		var ce *CommandError
		switch {
		case serr == nil:
			p.Text = append(p.Text, "TidySafe runs on the Mac.")
		case errors.As(serr, &ce):
			p.Text = append(p.Text, "TidySafe does not run on the Mac at the moment.")
		default:
			p.Text = append(p.Text, "It is not known whether TidySafe runs on the Mac now.")
		}
		p.Text = append(p.Text, "No document was changed. Installing again continues.")
	}
	a, err := e.UI.Result(ctx, p)
	return a == ActionAgain, err
}
