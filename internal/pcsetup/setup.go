package pcsetup

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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

// Paths on the Mac, relative to the admin user's home (INSTALL-MAC.md B1, §20.2).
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
		} else if old := e.oldExe(); old != "" { // the move to the new folder did not happen (C138)
			e.Sys.Start(old, "run")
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
	if err := r.program(ctx); err != nil {
		return err
	}
	if err := r.configure(ctx); err != nil {
		return err
	}
	if err := r.loadKey(ctx); err != nil {
		return err
	}
	if t, err := pcapp.LoadToken(e.Sys.Protector(), e.Files.Token()); err == nil && !r.o.NewToken {
		r.token = t
	}

	p := e.track
	if !r.newKey {
		p.Begin(stepProbe)
		switch c, err := e.dialer(r.cfg, r.key).Dial(ctx); {
		case err == nil:
			c.Close()
			r.accepted = true
		case errors.Is(err, pcapp.ErrAuth):
			r.accepted = false
		case errors.Is(err, pcapp.ErrHostKey):
			return e.stopPage(ctx, "The Mac's identity has changed", "It changed while setup was running. Start setup again: it shows both keys and asks which one is right.")
		default:
			return again(e.unreachablePage(ctx, r.cfg, err), nil)
		}
	}
	other := "" // another version on the Mac, which this app would update
	if r.accepted && r.token != "" {
		_, mac, err := ConnectionTest(ctx, e.dialer(r.cfg, r.key), r.cfg, r.token)
		switch {
		case errors.Is(err, errTokenRejected):
			r.token = ""
		case err != nil:
			return r.failed(ctx, "The connection to TidySafe on the Mac does not work", sentence(err.Error()))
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
	if !r.accepted || r.token == "" || other != "" {
		done, err := r.handOver(ctx, other)
		if done || err != nil {
			return err
		}
	}
	return r.finish(ctx, nil)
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
	// Nothing in Windows points to the old folder any more (C138).
	if err := e.deleteOld(); err != nil {
		notes = append(notes, "The earlier copy of the program is not needed any more but could not be deleted. You can delete this folder: "+e.OldProgramDir+". Windows says: "+sentence(err.Error()))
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

// --- Step 1: install or update the program ---

// program shows the first page and copies this program, unless it is the installed one.
func (r *setupRun) program(ctx context.Context) error {
	e := r.e
	same := samePath(e.Self, e.exe()) || sameFile(e.Self, e.exe())
	_, cerr := os.Stat(e.Files.Config())
	fresh := errors.Is(cerr, os.ErrNotExist)
	if same && !fresh || r.changed { // changed: a second try
		if r.copied {
			e.track.did(stepProgram)
		}
		return nil
	}
	page := ChoicePage{Title: "Install TidySafe on this PC", Primary: 1, Cancel: -1, Buttons: []string{"Cancel", "Install"}, Blocks: []Block{
		{Text: "TidySafe files your documents on the Mac. This app shows you what it does and asks when a document is not clear."},
		{Kind: BlockFact, Name: "Program", Text: e.ProgramDir},
		{Kind: BlockFact, Name: "Settings", Text: e.Files.Dir},
		{Kind: BlockFact, Name: "Version", Text: e.versionText(e.Version)},
		{Text: "Install copies the program there; Windows asks for the permission of an administrator for that. Then setup connects this PC with your Mac and installs TidySafe on the Mac."}}}
	if !fresh {
		page.Title, page.Buttons[1] = "Update TidySafe on this PC", "Update"
		page.Blocks = append(page.Blocks[1:4:4], Block{Text: "Update replaces the program; Windows asks for the permission of an administrator for that. TidySafe is closed meanwhile and starts again afterwards. Your settings stay as they are."})
	}
	if i, err := e.UI.Choose(ctx, page); err != nil || i != 1 {
		return errors.Join(ErrCancelled, err)
	}
	r.changed = true
	if same {
		return nil
	}
	e.track.Begin(stepProgram)
	if e.Sys.InstanceRunning() && !r.closeApp() {
		r.changed = false
		a, err := e.UI.Result(ctx, ResultPage{Kind: ResultUnchanged, Title: "TidySafe is still open", Again: "Try again",
			Text: []string{"The program can only be replaced when TidySafe is closed. Choose Quit in its menu in the tray, then try again."}})
		return again(a == ActionAgain, err)
	}
	if err := e.Sys.InstallProgram(); err != nil {
		r.changed = false
		if errors.Is(err, ErrNoAdmin) {
			a, err := e.UI.Result(ctx, ResultPage{Kind: ResultUnchanged, Title: "Windows did not get your permission", Again: "Try again",
				Text: []string{"The program folder can only be changed with the permission of an administrator. Nothing was changed. Try again and choose Yes when Windows asks."}})
			return again(a == ActionAgain, err)
		}
		return r.failed(ctx, "The program could not be copied", sentence(err.Error()))
	}
	r.copied = true
	e.track.End()
	return nil
}

// closeApp asks the running app to quit and waits for it.
func (r *setupRun) closeApp() bool {
	r.quit = r.e.quitApp()
	return r.quit
}

func (e *Env) quitApp() bool {
	e.Sys.AskQuit()
	timeout := e.QuitTimeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	return e.Sys.WaitGone(timeout)
}

func sameFile(a, b string) bool {
	x, err1 := os.ReadFile(a)
	y, err2 := os.ReadFile(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

func samePath(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return strings.EqualFold(a, b)
	}
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}

// copyFile copies through a temp file and a rename; the rename is retried for a few seconds,
// because a program that has just quit may still hold its file.
func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".new"
	if err := os.WriteFile(tmp, b, 0o755); err != nil {
		return err
	}
	for i := 0; ; i++ {
		err = os.Rename(tmp, dst)
		if err == nil || i >= 25 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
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

	khPath := filepath.Join(e.Home, ".ssh", "known_hosts")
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
			return e.stopPage(ctx, "This Mac is blocked on this PC", sentence(err.Error())+" It stands in "+khPath+".")
		}
	}
	if err := r.hostKey(ctx, &cfg, pinned, kh, khPath); err != nil {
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

// askMac is the page Your Mac.
func (e *Env) askMac(ctx context.Context, cfg *pcapp.Config, def sshDefaults, fresh bool) error {
	p := FormPage{Title: "Your Mac", Text: "TidySafe connects to the Mac on which your documents are filed.", Button: "Next",
		Note: "The address and the key of the Mac are saved on this PC once you have confirmed that it is your Mac."}
	if fresh {
		p.Fields = append(p.Fields, FormField{ID: "host", Label: "Address", Value: def.host, Hint: "The IP address or the name of the Mac, e.g. 192.168.1.20",
			Check: func(v string) string {
				c := *cfg
				c.Host = v
				var ce *pcapp.ConfigError
				if errors.As(c.Validate(), &ce) && ce.Key == "host" {
					return "This is not an address. Enter an IP address or a name without spaces."
				}
				return ""
			}})
	}
	p.Fields = append(p.Fields, FormField{ID: "user", Label: "User", Value: def.user, Hint: "The short name of your administrator on the Mac. Terminal on the Mac shows it with: whoami",
		Check: func(v string) string {
			if !pcapp.AdminUserRe.MatchString(v) {
				return "This is not a short name. It has small letters and digits, no spaces."
			}
			return ""
		}})
	v, err := e.UI.Form(ctx, p)
	if err != nil {
		return err
	}
	if fresh {
		cfg.Host = v["host"]
	}
	cfg.AdminUser = v["user"]
	return nil
}

const fingerprintCmd = "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub"

// hostKey compares the key the Mac presents with the pinned one (§20.3 step 3, C81, C112). A key is
// trusted only after the user has compared its fingerprint at the Mac; never on first use.
func (r *setupRun) hostKey(ctx context.Context, cfg *pcapp.Config, pinned ssh.PublicKey, kh []byte, khPath string) error {
	e := r.e
	scan := e.Scan
	if scan == nil {
		scan = ScanHostKey
	}
	e.track.Begin(stepScan)
	k, err := scan(ctx, cfg.SSHAddr())
	switch {
	case err != nil && pinned == nil:
		return again(e.unreachablePage(ctx, *cfg, err), nil)
	case err != nil: // the connection test says what is wrong
		e.track.Warn("No answer")
		return nil
	case pinned != nil && bytes.Equal(pinned.Marshal(), k.Marshal()):
		e.track.End()
		return nil
	}
	p := ChoicePage{Title: "Is this your Mac?", Primary: -1, Cancel: -1, Buttons: []string{"They differ", "Both are the same"}}
	if pinned == nil {
		p.Blocks = []Block{{Text: "The Mac at " + cfg.Host + " shows this fingerprint:"}, {Kind: BlockMono, Text: groups(k)}}
	} else {
		p.Title = "The Mac's identity has changed"
		p.Blocks = []Block{
			{Kind: BlockWarning, Text: "The Mac at " + cfg.Host + " shows another key than the one this PC knows. That is expected after the Mac was reinstalled or replaced. Otherwise somebody may be between this PC and the Mac."},
			{Text: "Known until now:"}, {Kind: BlockMono, Text: groups(pinned)},
			{Text: "Shown by the Mac now:"}, {Kind: BlockMono, Text: groups(k)}}
	}
	p.Blocks = append(p.Blocks, Block{Text: "Compare it with the fingerprint at the Mac itself, not over the network. Open Terminal there and enter:"},
		Block{Kind: BlockCode, Text: fingerprintCmd}, Block{Text: "Are both the same? The spaces are only there to make reading easier."})
	i, err := e.UI.Choose(ctx, p)
	if err != nil {
		return err
	}
	if i != 1 {
		text := "This may not be your Mac. Check the address, then start setup again. Nothing was sent to it."
		if pinned != nil {
			text = "The new key was not accepted, so the connection stays blocked. If the Mac was not reinstalled or replaced, find out what is between this PC and the Mac."
		}
		return e.stopPage(ctx, "This PC does not connect to this Mac", text)
	}
	e.track.End()
	cfg.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
	if _, err := FindHostKey(kh, cfg.Host, cfg.SSHPort); err == nil { // OpenSSH knows the Mac: keep it in step
		if err := pcapp.WriteFileAtomic(khPath, ReplaceKnownHost(kh, cfg.Host, cfg.SSHPort, k)); err != nil {
			return r.failed(ctx, "The new key could not be saved", sentence(err.Error()))
		}
	}
	return nil
}

// groups is a fingerprint in groups of four, so that it can be compared by eye.
func groups(k ssh.PublicKey) string {
	name, sum, _ := strings.Cut(ssh.FingerprintSHA256(k), ":")
	out := []string{name + ":"}
	for g := range slices.Chunk([]byte(sum), 4) {
		out = append(out, string(g))
	}
	return strings.Join(out, " ")
}

// sshDefaults is what ~/.ssh/config says about the admin host (a PC set up before C112).
type sshDefaults struct {
	host, user string
	port       int
}

// sshConfigHost reads HostName, User and Port of a Host block of an OpenSSH config file. It runs
// no program (§5.1); what it cannot read is left empty.
func sshConfigHost(path, alias string) sshDefaults {
	var d sshDefaults
	b, err := os.ReadFile(path)
	if err != nil {
		return d
	}
	in := false
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(strings.ReplaceAll(l, "=", " "))
		if len(f) < 2 || strings.HasPrefix(f[0], "#") {
			continue
		}
		switch strings.ToLower(f[0]) {
		case "host", "match":
			in = strings.EqualFold(f[0], "host") && slices.Contains(f[1:], alias)
		case "hostname":
			if in && d.host == "" {
				d.host = f[1]
			}
		case "user":
			if in && d.user == "" {
				d.user = f[1]
			}
		case "port":
			if in && d.port == 0 {
				d.port, _ = strconv.Atoi(f[1])
			}
		}
	}
	return d
}

// --- Step 4: the key ---

// loadKey loads the key of this PC or makes a new one, which is stored only when the Mac gets it: a
// setup that is cancelled leaves the old one.
func (r *setupRun) loadKey(ctx context.Context) error {
	if r.newKey {
		return nil // a second try
	}
	if !r.o.NewKey {
		k, err := pcapp.LoadKey(r.e.Sys.Protector(), r.e.Files.Key())
		if err == nil {
			r.key = k
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			i, cerr := r.e.UI.Choose(ctx, ChoicePage{Title: "The key of this PC cannot be read", Primary: 1, Cancel: -1, Buttons: []string{"Cancel", "Make a new key"},
				Blocks: []Block{{Text: "Windows protects the key for your user. It cannot be read after the user's profile was restored or its password was reset. A new key replaces it here and on the Mac."}}})
			if cerr != nil || i != 1 {
				return errors.Join(ErrCancelled, cerr)
			}
		}
	}
	k, err := pcapp.NewKey()
	r.key, r.newKey = k, true
	return err
}

func (r *setupRun) storeKey() ([]byte, error) {
	e := r.e
	line, err := pcapp.PublicLine(r.key, "tidysafe-pc@"+pcName(e.Computer))
	if err != nil {
		return nil, err
	}
	if r.newKey {
		if err := pcapp.SaveKey(e.Sys.Protector(), e.Files.Key(), r.key); err != nil {
			return nil, err
		}
		r.newKey, r.o.NewKey, r.changed = false, false, true
	}
	pub := []byte(line + "\n")
	return pub, pcapp.WriteFileAtomic(e.Files.PubKey(), pub)
}

// --- Steps 6 and 7: hand-over and token (a maintenance run, §20.3.1) ---

// handOver signs in to the Mac, leaves the key and the wish for a token there, runs the installer and
// fetches the token. other is the version on the Mac if there is nothing to do but update it: then
// Cancel leaves the Mac as it is and setup goes on. done: the last page was shown.
func (r *setupRun) handOver(ctx context.Context, other string) (done bool, err error) {
	e := r.e
	skip := func() (bool, error) {
		if other == "" {
			return false, ErrCancelled
		}
		r.notes = append(r.notes, "TidySafe on the Mac has another version ("+e.versionText(other)+"). Update the Mac… in the TidySafe menu of the tray updates it.")
		return false, nil
	}
	why := "Setup connects this PC with TidySafe on the Mac, and installs TidySafe there. For that it needs your Mac password."
	if other != "" {
		why = "TidySafe on the Mac has another version than this app. To update it, setup needs your Mac password. Cancel leaves the Mac as it is."
	}
	m, pw, err := e.signIn(ctx, r.cfg, why)
	if errors.Is(err, ErrCancelled) {
		return skip()
	} else if err != nil {
		return false, err
	}
	s := &macSession{e: e, cfg: r.cfg, m: m} // the first settings may take a while
	defer s.close()
	defer clear(pw)
	e.track.Begin(stepCopy)
	fail := func(title string, err error) (bool, error) {
		return true, r.failed(ctx, title, sentence(err.Error()))
	}
	const notPrepared = "The Mac could not be prepared"
	if !r.accepted {
		pub, err := r.storeKey()
		if err != nil {
			return fail("The key of this PC could not be saved", err)
		}
		if err := macWrite(ctx, m, "pc-tunnel.pub", pub); err != nil {
			return fail(notPrepared, err)
		}
	}
	if r.token == "" {
		if err := e.wantToken(ctx, m); err != nil {
			return fail(notPrepared, err)
		}
	}
	if _, err := m.Output(ctx, macPolicyCmd, nil); err != nil { // nothing in force: the first installation
		var ce *CommandError
		if !errors.As(err, &ce) {
			return fail(notPrepared, err)
		}
		if err := s.firstSettings(ctx); errors.Is(err, ErrCancelled) || errors.Is(err, errStop) {
			return false, err
		} else if err != nil {
			return fail(notPrepared, err)
		}
	}
	m = s.m
	mac := macVersion(ctx, m)
	ir := &installRun{e: e, settings: "in-force",
		overview: func(plan []Event) OverviewPage { return e.versionPage(mac, plan) }}
	err = ir.run(ctx, m, pw)
	if errors.Is(err, ErrCancelled) {
		return skip()
	}
	if err != nil {
		a, err := e.failedPage(ctx, m, ir)
		return true, again(a, err)
	}
	p := e.track
	p.Begin(stepTest)
	if r.token == "" {
		if err := r.fetchToken(ctx, m); err != nil {
			return fail("This PC is not connected yet", err)
		}
	}
	if _, err := e.waitConnection(ctx, r.cfg, r.key, r.token); err != nil {
		return fail("TidySafe is installed on the Mac, but this PC cannot connect", err)
	}
	p.OK("Connected")
	r.accepted = true
	return true, r.finish(ctx, ir)
}

// firstSettings copies TidySafe to the Mac and lets the user fill in the settings of the example, before
// the installer runs (§20.3 step 6, INSTALL-MAC A8).
func (s *macSession) firstSettings(ctx context.Context) error {
	e := s.e
	if err := e.copyKitQuiet(ctx, s.m); err != nil {
		return err
	}
	cur, err := s.m.Output(ctx, macPolicyHereCmd, nil)
	if err != nil {
		return err
	}
	e.track.End()
	ed := &editor{s: s, check: kitPolicyCheckCmd}
	check := func(ctx context.Context, text string) EditAnswer {
		a := ed.checkText(ctx, text)
		if a.Good {
			a.Text = "No problems found."
		}
		return a
	}
	return e.UI.Edit(ctx, EditPage{Title: "Settings for TidySafe", Button: "Next", Content: string(cur), Check: check,
		Text:  "This is the example. Enter your folders under paths, your accounts, payment methods and client numbers, and where each category is filed. Leave the mode at dry_run: TidySafe then only shows what it would do. The installer fills in what the Mac knows.",
		Above: "You can change all of this later with Edit settings…",
		Save: func(ctx context.Context, text string) EditAnswer {
			if a := check(ctx, text); !a.Good {
				return a
			}
			if err := s.do(ctx, func(m Mac) error { return macWrite(ctx, m, "policy.yaml", []byte(text)) }); err != nil {
				return ed.failed(err)
			}
			return EditAnswer{Done: true}
		}})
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

// --- Step 9: integration ---

// notified: Windows took the test notification.
func (e *Env) integrate() (notes []string, notified bool, err error) {
	exe := e.exe()
	run := `"` + exe + `" run --logon`
	if e.Sys.RunEntry() != run {
		if err := e.Sys.SetRunEntry(run); err != nil {
			return nil, false, fmt.Errorf("the start at logon: %w", err)
		}
	}
	if command := `"` + exe + `" open --note`; e.Sys.ProtocolCommand(pcapp.ProtocolOpen) != command {
		if err := e.Sys.SetProtocol(pcapp.ProtocolOpen, command, `"`+exe+`",0`); err != nil {
			return nil, false, fmt.Errorf("the link %s: %w", pcapp.ProtocolOpen, err)
		}
	}
	for _, name := range pcapp.OldProtocols {
		if err := e.Sys.DeleteProtocol(name); err != nil {
			return nil, false, fmt.Errorf("the link %s: %w", name, err)
		}
	}
	var size uint32
	if fi, err := os.Stat(exe); err == nil {
		size = uint32(fi.Size() / 1024)
	}
	if err := e.Sys.SetAppEntry(AppEntry{Version: e.versionText(e.Version), Icon: exe, Folder: e.ProgramDir, Uninstall: `"` + exe + `" uninstall`, SizeKB: size}); err != nil {
		return nil, false, fmt.Errorf("the entry in the list of installed apps: %w", err)
	}
	desktop, programs, err := e.Sys.Folders()
	if err != nil {
		return nil, false, err
	}
	for _, dir := range []string{desktop, programs} {
		lnk := filepath.Join(dir, pcapp.ShortcutName)
		// Written each time, so a moved or changed shortcut is repaired. The Start menu one carries
		// the app ID and the toast activator ID that toasts need (§20.7.4, C79).
		if err := e.Sys.CreateShortcut(lnk, exe, "open", "TidySafe: documents filed on the Mac", dir == programs); err != nil {
			return nil, false, fmt.Errorf("the shortcut %s: %w", lnk, err)
		}
	}
	_, nerr := e.Sys.TestNotify()
	if nerr != nil {
		notes = append(notes, "Windows shows no notifications of TidySafe. Switch them on under Settings, System, Notifications. Windows says: "+sentence(nerr.Error()))
	}
	return notes, nerr == nil, nil
}
