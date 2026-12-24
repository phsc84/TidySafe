package pcsetup

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// A run of install.sh for the maintenance window (§20.3.1, §20.3.2, C136).

// stopText is what the question before Stop says.
const stopText = "TidySafe on the Mac may stay stopped until you install again. Your documents are not affected."

// installRun is one run of the installer; e is tracked.
type installRun struct {
	e        *Env
	settings string // in-force or new
	// overview gets the lines of the script and returns the page.
	overview func(plan []Event) OverviewPage
	// For another script than the installer (Uninstall, §20.3.3); nil: the installer.
	copy     func(ctx context.Context, m Mac) error
	command  func(nonce string) string
	stopText string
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
	kept     []string // what stays on purpose
	todo     []string // what the user can do
	parser   *Parser
	mu       sync.Mutex // parser, which the window reads for Details

	plan      []Event // the lines for the overview
	cancelled bool    // the user said no there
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

// run copies the kit, runs the script and answers its questions. nil: everything is installed and
// the steps are still shown; ErrCancelled: the user said no in the overview; installFailed: anything else.
func (r *installRun) run(ctx context.Context, m Mac, password []byte) error {
	defer clear(password)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if r.command == nil {
		r.copy, r.stopText = r.e.copyKitQuiet, stopText
		r.command = func(nonce string) string { return installerCmd(r.settings, nonce) }
	}
	nonce := newNonce()
	r.parser = NewParser(nonce)
	stop := make(chan struct{}, 1)
	p := r.e.track
	p.page.Details, p.page.StopText = r.details, r.stopText
	p.page.Stop = func() {
		select {
		case stop <- struct{}{}:
		default:
		}
	}
	p.p = nil // the page gets Stop and Details
	if err := r.copyFiles(ctx, cancel, m, stop); err != nil {
		return err
	}

	in := make(chan string, 1)
	err := r.follow(r.start(ctx, m, r.command(nonce), password, Terminal{In: in, Interrupt: stop}), func(ev Event) {
		switch {
		case ev.Kind == EventAsk:
			in <- r.answer(ctx, ev.Fields[0])
		case ev.Kind == EventHello && ev.Fields[0] != ProtocolVersion:
			r.reason = "The script on the Mac speaks another version than this app. Use the newest tidysafe-pc.exe."
			cancel()
		default:
			r.note(ev)
		}
	})
	switch {
	case r.cancelled:
		p.page.Stop, p.page.Details, p.p = nil, nil, nil // setup may go on
		return ErrCancelled
	case r.done:
		return nil
	}
	p.Fail()
	if r.reason != "" {
		return installFailed{r}
	}
	r.began = r.stepped
	return r.fail(err)
}

// copyFiles copies what the script needs; the user can stop it.
func (r *installRun) copyFiles(ctx context.Context, cancel func(), m Mac, stop <-chan struct{}) error {
	p := r.e.track
	p.Begin(stepCopy)
	copied := make(chan error, 1)
	go func() { copied <- r.copy(ctx, m) }()
	select {
	case err := <-copied:
		if err != nil {
			p.Fail()
			return r.fail(err)
		}
		return nil
	case <-stop:
		cancel()
		<-copied
		p.Fail()
		r.reason = "You stopped it before it began."
		return installFailed{r}
	}
}

// scriptRun is the script while it runs: what it says, and how it ended.
type scriptRun struct {
	events chan Event
	ended  chan error
}

// start runs the script on the Mac; t.Out is set here.
func (r *installRun) start(ctx context.Context, m Mac, command string, password []byte, t Terminal) scriptRun {
	s := scriptRun{events: make(chan Event, 256), ended: make(chan error, 1)}
	send := func(evs []Event) error {
		for _, ev := range evs {
			select {
			case s.events <- ev:
			case <-ctx.Done(): // nobody reads any more
				return ctx.Err()
			}
		}
		return nil
	}
	t.Out = writerFunc(func(b []byte) (int, error) {
		r.mu.Lock()
		evs := r.parser.Write(b)
		r.mu.Unlock()
		if err := send(evs); err != nil {
			return 0, err
		}
		return len(b), nil
	})
	go func() {
		err := m.Run(ctx, command, password, t)
		r.mu.Lock()
		evs := r.parser.Close()
		r.mu.Unlock()
		send(evs)
		s.ended <- err
	}()
	return s
}

// follow hands every event to handle until the script has ended, and returns how it ended.
func (r *installRun) follow(s scriptRun, handle func(Event)) (err error) {
	for running := true; running; {
		select {
		case ev := <-s.events:
			handle(ev)
		case err = <-s.ended:
			running = false
		}
	}
	for len(s.events) > 0 { // what the script wrote last
		handle(<-s.events)
	}
	return err
}

// answer asks the user what the script asks.
func (r *installRun) answer(ctx context.Context, question string) string {
	answer := "stop"
	switch question {
	case "confirm":
		err := r.e.UI.Overview(ctx, r.overview(r.plan))
		if r.cancelled = err != nil; !r.cancelled {
			answer = "yes"
		}
		r.e.track.open()
	case "disk-access":
		if r.askDisk(ctx) {
			answer = "yes"
		}
		r.e.track.open()
	}
	return answer
}

// note shows and keeps what the script says.
func (r *installRun) note(ev Event) {
	p := r.e.track
	switch ev.Kind {
	case EventPlan:
		r.plan = append(r.plan, ev)
	case EventStep:
		r.stepped = true
		p.Begin(ev.Fields[0])
	case EventOK:
		p.OK(ev.Fields[0])
	case EventWarn:
		r.warnings = append(r.warnings, ev.Fields[0])
		p.Warn(ev.Fields[0])
	case EventKept:
		r.kept = append(r.kept, ev.Fields[0])
	case EventTodo:
		r.todo = append(r.todo, ev.Fields[0])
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

// fail puts an error of the connection or the kit into words.
func (r *installRun) fail(err error) error {
	var ee *ssh.ExitError
	switch {
	case errors.As(err, &ee):
		r.reason = "The script on the Mac ended without saying why; the details show its last lines."
	case err == nil:
		r.reason = "The script on the Mac ended too early; the details show its last lines."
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
func (e *Env) copyKitQuiet(ctx context.Context, m Mac) error { return e.copyFiles(ctx, m, kitFiles) }

func (e *Env) copyFiles(ctx context.Context, m Mac, files []kitFile) error {
	k := e.Kit
	if k == nil {
		k = EmbeddedKit
	}
	for _, f := range files {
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
		p := e.beginLogin(cfg)
		m, err := login(ctx, cfg, pw)
		if err == nil {
			p.End()
			return m, pw, nil
		}
		p.Fail()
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

// --- Update the Mac… ---

// MacUpdate is Update the Mac… (§20.3.1, C136): sign in, overview, installer, result. It also repairs
// an installation of the same version.
func MacUpdate(ctx context.Context, e *Env) error {
	cfg, err := pcapp.LoadConfig(e.Files.Config())
	if err != nil {
		return ended(e.stopPage(ctx, "Setup is not finished", "This PC is not connected to a Mac yet. Run setup first."))
	}
	for {
		again, err := e.tracked("Installing TidySafe on the Mac", macSteps()).macUpdateOnce(ctx, cfg)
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
	e.track.Begin(stepCopy)
	mac := macVersion(ctx, m)
	r := &installRun{e: e, settings: "in-force",
		overview: func(plan []Event) OverviewPage { return e.versionPage(mac, plan) }}
	if err := r.askAccess(ctx, m, cfg); err != nil {
		clear(pw)
		return true, e.stopPage(ctx, "The Mac could not be prepared", sentence(err.Error()))
	}
	err = r.run(ctx, m, pw)
	if errors.Is(err, ErrCancelled) {
		return false, err
	}
	if err != nil {
		return e.failedPage(ctx, m, r)
	}
	r.noteConnection(ctx, m, cfg)
	e.track.Done()
	_, err = e.UI.Result(ctx, r.donePage("TidySafe is up to date"))
	return false, err
}

// askAccess reads what this PC signs in with. If the Mac does not accept it now, the installer makes a
// new token.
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
func (r *installRun) noteConnection(ctx context.Context, m Mac, cfg pcapp.Config) {
	p := r.e.track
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
