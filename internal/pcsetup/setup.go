package pcsetup

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/version"
)

// Options of setup (§20.3).
type Options struct {
	NewToken bool // the Mac makes a new token
	NewKey   bool // generate a new key
}

// Paths on the Mac, relative to the admin user's home (GUIDE-install.md B1, §20.2).
const (
	kit      = "tidysafe-install"
	kitToken = kit + "/api-token"
)

// setupRun is one run of setup (§20.3) in the maintenance window.
type setupRun struct {
	e        *Env // tracked, a new one for each try
	o        Options
	cfg      pcapp.Config
	key      ed25519.PrivateKey
	newKey   bool // key is not stored yet
	token    string
	accepted bool // the Mac knows the key
	copied   bool // the program was copied
	changed  bool // the running app has to start again
	quit     bool // the running app was closed
	started  bool
	notes    []string
}

// Setup installs, repairs or updates the app and pairs it with the Mac (§20.3), in the maintenance
// window (C136). What is already done is skipped, and pages with nothing to ask are not shown, so a
// second run on a working PC changes nothing and shows one page.
func Setup(ctx context.Context, e *Env, o Options) error {
	if e.Sys.Elevated() {
		return ended(e.stopPage(ctx, "Start setup without administrator rights", "TidySafe was started as administrator. Its keys and settings belong to your normal Windows user, so setup has to run as that user. Close this window and start tidysafe-pc.exe with a double click."))
	}
	r := &setupRun{e: e, o: o}
	defer func() { // closed for the update, but setup did not get to the end
		if !r.quit || r.started {
			return
		}
		if exists(e.exe()) {
			e.Sys.Start(e.exe(), "run")
		}
	}()
	for {
		r.e = e.tracked("Setting up TidySafe", setupSteps())
		if err := r.once(ctx); !errors.Is(err, errAgain) {
			return ended(err)
		}
	}
}

func (r *setupRun) once(ctx context.Context) error {
	e := r.e
	r.notes = nil
	for _, step := range []func(context.Context) error{r.program, r.configure, r.loadKey} {
		if err := step(ctx); err != nil {
			return err
		}
	}
	if t, err := pcapp.LoadToken(e.Sys.Protector(), e.Files.Token()); err == nil && !r.o.NewToken {
		r.token = t
	}
	other, err := r.probe(ctx)
	if err != nil {
		return err
	}
	if !r.accepted || r.token == "" || other != "" {
		done, err := r.handOver(ctx, other)
		if done || err != nil {
			return err
		}
	}
	return r.finish(ctx, nil)
}

// probe finds out whether the Mac knows the key and the token. other is another version on the Mac,
// which this app would update.
func (r *setupRun) probe(ctx context.Context) (other string, err error) {
	e, p := r.e, r.e.track
	if !r.newKey {
		p.Begin(stepProbe)
		switch c, err := e.dialer(r.cfg, r.key).Dial(ctx); {
		case err == nil:
			c.Close()
			r.accepted = true
		case errors.Is(err, pcapp.ErrAuth):
			r.accepted = false
		case errors.Is(err, pcapp.ErrHostKey):
			return "", e.stopPage(ctx, "The Mac's identity has changed", "It changed while setup was running. Start setup again: it shows both keys and asks which one is right.")
		default:
			return "", again(e.unreachablePage(ctx, r.cfg, err), nil)
		}
	}
	if r.accepted && r.token != "" {
		_, mac, err := ConnectionTest(ctx, e.dialer(r.cfg, r.key), r.cfg, r.token)
		switch {
		case errors.Is(err, errTokenRejected):
			r.token = ""
		case err != nil:
			return "", r.failed(ctx, "The connection to TidySafe on the Mac does not work", sentence(err.Error()))
		case mac != "" && version.Compare(mac, e.Version) == version.Newer: // never a step back (C134)
			r.notes = append(r.notes, "This app is older than TidySafe on the Mac ("+e.versionText(mac)+"). Please use the newer tidysafe-pc.exe.")
		case mac != "" && mac != e.Version:
			other = mac
		}
	}
	if !r.newKey {
		p.OK("Connected")
		if !r.accepted || r.token == "" {
			p.OK("This PC needs access")
		}
		p.End()
	}
	return other, nil
}

// errAgain: the user chose Try again on a page.
var errAgain = errors.New("again")

// again is the end of a page that offers Try again: errAgain, or errStop if the user closed it.
func again(yes bool, err error) error {
	switch {
	case err != nil:
		return err
	case yes:
		return errAgain
	}
	return errStop
}

// failed is a result page with Try again.
func (r *setupRun) failed(ctx context.Context, title string, text ...string) error {
	a, err := r.e.UI.Result(ctx, ResultPage{Kind: ResultIncomplete, Title: title, Text: text, Again: "Try again"})
	return again(a == ActionAgain, err)
}

// finish is the integration and the last page. ir is the run of the installer, if there was one.
func (r *setupRun) finish(ctx context.Context, ir *installRun) error {
	e, p := r.e, r.e.track
	p.Begin(stepWindows)
	notes, notified, err := e.integrate()
	if err != nil {
		return r.failed(ctx, "Windows could not be set up", sentence(err.Error()), "The connection to the Mac works. Try again completes the setup.")
	}
	for _, n := range notes {
		p.Warn(n)
	}
	p.Done()
	r.notes = append(r.notes, notes...)
	if r.changed && e.Sys.InstanceRunning() && !r.closeApp() {
		r.notes = append(r.notes, "TidySafe still runs with the old settings. Choose Quit in its menu in the tray and start it again.")
	}
	page := ResultPage{Kind: ResultDone, Title: "TidySafe is ready"}
	if ir != nil {
		ir.warnings = append(ir.warnings, r.notes...)
		page = ir.donePage("TidySafe is ready")
	} else if len(r.notes) > 0 {
		page.Kind, page.Notes = ResultNotes, r.notes
	}
	page.Done = append(page.Done, "TidySafe runs in the tray, starts when you log on, and has a shortcut on the desktop and in the Start menu.")
	if notified { // otherwise a note says why not
		page.Done = append(page.Done, "A test notification has just been shown. If you did not see it, look in Windows under Settings, System, Notifications.")
	}
	page.Open = true
	a, err := e.UI.Result(ctx, page)
	if err != nil {
		return err
	}
	r.started = true
	switch {
	case a == ActionOpen:
		err = e.Sys.Start(e.exe(), "open")
	case !e.Sys.InstanceRunning():
		err = e.Sys.Start(e.exe(), "run")
	}
	if err != nil {
		return e.stopPage(ctx, "TidySafe could not be started", "Everything is set up. Start TidySafe from the Start menu. Windows says: "+sentence(err.Error()))
	}
	return nil
}

// --- Steps 2 and 3: configuration and the Mac's host key ---

// configure gets address, admin user and host key, asks for what is missing, and saves them.
func (r *setupRun) configure(ctx context.Context) error {
	e := r.e
	b, err := os.ReadFile(e.Files.Config())
	cfg, fresh := pcapp.DefaultConfig(), errors.Is(err, os.ErrNotExist)
	if !fresh {
		if err == nil {
			cfg, err = pcapp.ParseConfig(b)
		}
		var ce *pcapp.ConfigError
		if err != nil && !(errors.As(err, &ce) && ce.Key == "host_key") {
			return e.stopPage(ctx, "The settings of this app cannot be read", "Correct or delete this file, then start setup again: "+e.Files.Config()+". "+sentence(err.Error()))
		}
	}
	// What OpenSSH's config knows from a PC set up before C112, as the default.
	def := sshConfigHost(filepath.Join(e.Home, ".ssh", "config"), cfg.AdminHost)
	if fresh && def.port != 0 {
		cfg.SSHPort = def.port
	}
	if fresh || cfg.AdminUser == "" {
		if err := e.askMac(ctx, &cfg, def, fresh); err != nil {
			return err
		}
	}
	if err := r.pinHost(ctx, &cfg); err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return e.stopPage(ctx, "The settings of this app are not valid", "Correct this file, then start setup again: "+e.Files.Config()+". "+sentence(err.Error()))
	}
	var old pcapp.Config
	if !fresh {
		old, _ = pcapp.ParseConfig(b)
	}
	if fresh || old != cfg {
		if err := pcapp.SaveConfig(e.Files.Config(), cfg); err != nil {
			return r.failed(ctx, "The settings of this app could not be saved", sentence(err.Error()))
		}
		r.changed = true
	}
	r.cfg = cfg
	return nil
}

// pinHost finds the key of the Mac in the settings or in OpenSSH's known_hosts, and compares it with
// the one the Mac shows.
func (r *setupRun) pinHost(ctx context.Context, cfg *pcapp.Config) error {
	khPath := filepath.Join(r.e.Home, ".ssh", "known_hosts")
	kh, err := os.ReadFile(khPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return r.failed(ctx, "A file could not be read", sentence(err.Error()))
	}
	pinned, _, _, _, perr := ssh.ParseAuthorizedKey([]byte(cfg.HostKey))
	if perr != nil {
		line, err := FindHostKey(kh, cfg.Host, cfg.SSHPort)
		switch {
		case err == nil: // a PC set up with setup-ssh.ps1
			cfg.HostKey = line
			if pinned, _, _, _, err = ssh.ParseAuthorizedKey([]byte(line)); err != nil {
				return r.failed(ctx, "The key of the Mac cannot be read", sentence(err.Error()))
			}
		case !errors.Is(err, ErrNoKnownHost):
			return r.e.stopPage(ctx, "This Mac is blocked on this PC", sentence(err.Error())+" It stands in "+khPath+".")
		}
	}
	return r.hostKey(ctx, cfg, pinned, kh, khPath)
}

// wantToken asks the installer for a token for this PC (§20.3 step 7): the file has its name.
func (e *Env) wantToken(ctx context.Context, m Mac) error {
	return macWrite(ctx, m, "pc-wants-token", []byte(pcName(e.Computer)+"\n"))
}

// pcName is the name of this PC on the Mac: at most 32 letters, digits, _ and - (§6.5).
func pcName(computer string) string {
	name := []byte(computer)
	for i, c := range name {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			name[i] = '-'
		}
	}
	return cmp.Or(string(name[:min(len(name), 32)]), "PC")
}

// fetchToken fetches the token the installer has made and deletes it there; left says that this did
// not work.
func (e *Env) fetchToken(ctx context.Context, m Mac) (token, left string, err error) {
	out, err := m.Output(ctx, "/bin/cat "+kitToken, nil)
	token = strings.TrimSpace(string(out))
	clear(out)
	if err != nil || !pcapp.ValidToken(token) {
		return "", "", errors.New("the installer on the Mac created no access for this PC")
	}
	if err := pcapp.SaveToken(e.Sys.Protector(), e.Files.Token(), token); err != nil {
		return "", "", err
	}
	if _, err := m.Output(ctx, "/bin/rm -f "+kitToken, nil); err != nil {
		left = "A copy of this PC's access is left on the Mac. Delete the file api-token in the folder tidysafe-install there."
	}
	return token, left, nil
}

func (r *setupRun) fetchToken(ctx context.Context, m Mac) error {
	t, left, err := r.e.fetchToken(ctx, m)
	if err != nil {
		return err
	}
	if left != "" {
		r.notes = append(r.notes, left)
		r.e.track.Warn(left)
	}
	r.token, r.o.NewToken, r.changed = t, false, true
	return nil
}

// --- Step 8: connection test ---

// errTokenRejected: the Mac does not know this PC's token (any more).
var errTokenRejected = errors.New("token rejected: run setup")

// ConnectionTest checks tunnel, /v1/anchor and /v1/summary with the exact cause (§20.3 step 8);
// diag runs it too.
func ConnectionTest(ctx context.Context, d pcapp.Dialer, cfg pcapp.Config, token string) (int64, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, err := d.Dial(ctx)
	switch {
	case errors.Is(err, pcapp.ErrHostKey):
		return 0, "", errors.New("the Mac's identity has changed: run setup, which shows the new fingerprint")
	case errors.Is(err, pcapp.ErrAuth):
		return 0, "", errors.New("key not authorized: the installer on the Mac has not run yet; run setup again")
	case err != nil:
		return 0, "", fmt.Errorf("the Mac is not reachable: %v", err)
	}
	defer c.Close()
	api := pcapp.NewAPI(c, cfg.UIAddr(), func() string { return token })
	defer api.Close()
	tail, err := api.Anchor(ctx, 0)
	switch {
	case errors.Is(err, pcapp.ErrTokenRejected), errors.Is(err, pcapp.ErrMacOlder): // older: its tokens do not work here
		return 0, "", errTokenRejected
	case errors.Is(err, pcapp.ErrDaemonDown):
		return 0, "", fmt.Errorf("port %d on the Mac refused: TidySafe is not running on the Mac, or ui_port in config.json differs from ui.bind", cfg.UIPort)
	case err != nil:
		return 0, "", fmt.Errorf("GET /v1/anchor: %v", err)
	}
	sum, err := api.Summary(ctx, nil)
	if err != nil {
		return 0, "", fmt.Errorf("GET /v1/summary: %v", err)
	}
	return tail.Seq, sum.Version, nil
}
