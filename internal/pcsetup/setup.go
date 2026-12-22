package pcsetup

import (
	"bytes"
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
)

// Options of setup (§20.3).
type Options struct {
	NewToken bool // delete token.dpapi first; the Mac makes a new one
	NewKey   bool // generate a new key
	Plan     bool // print the steps, change nothing
}

// Paths on the Mac, relative to the admin user's home (INSTALL-MAC.md B1, §20.2).
const (
	kit          = "tidysafe-install"
	kitPub       = kit + "/pc-tunnel.pub"
	kitWants     = kit + "/pc-wants-token"
	kitToken     = kit + "/api-token"
	kitInstaller = kit + "/install.sh"
)

// ErrStopped ends setup early on purpose (the user chose to stop, or a later run continues).
var ErrStopped = errors.New("setup stopped")

// Setup installs, repairs or updates the app and pairs it with the Mac (§20.3). Each step is
// skipped when it is already done, so a second run on a working PC changes nothing.
func Setup(ctx context.Context, e *Env, o Options) error {
	if e.Sys.Elevated() {
		return errors.New("setup must run as your normal Windows user, not as administrator: DPAPI and the settings belong to that user")
	}
	// The window opens in Chrome only (D24, C85): without it setup stops before it changes anything.
	if !e.Sys.ChromeInstalled() {
		return errors.New("TidySafe needs Google Chrome: install it from google.com/chrome, then run setup again")
	}
	if o.Plan {
		e.printf("Plan only: nothing is changed.\n")
	}
	if err := e.install(o); err != nil {
		return err
	}
	cfg, err := e.configure(ctx, o)
	if err != nil {
		return err
	}
	key, err := e.key(o)
	if err != nil {
		return err
	}
	if o.Plan {
		e.planRest(cfg, key != nil)
		return nil
	}

	e.step("connection to the Mac (probe)")
	accepted, err := e.probe(ctx, cfg, key)
	if err != nil {
		return err
	}
	if accepted {
		e.done("the Mac accepts the key")
	} else {
		e.done("the key is not authorized on the Mac yet")
	}
	token, err := e.storedToken(o)
	if err != nil {
		return err
	}
	handedOver := false
	if !accepted || token == "" {
		handed, err := e.handOver(ctx, cfg, accepted, token != "")
		if err != nil {
			return err
		}
		handedOver = true
		if !accepted {
			if accepted, err = e.probe(ctx, cfg, key); err != nil {
				return err
			}
			if !accepted {
				return errors.New("the Mac still does not accept the key; check the installer's output and run setup again")
			}
		}
		if token == "" {
			token = handed
		}
	}

	e.step("connection test")
	seq, macV, err := ConnectionTest(ctx, e.dialer(cfg, key), cfg, token)
	if err != nil {
		e.done(err.Error())
		return errors.New("the connection test failed; nothing after it was changed")
	}
	e.done(fmt.Sprintf("Connection OK (seq %d)", seq))
	// The Mac runs another version: offer the update (§20.3 step 6, C111).
	if !handedOver && macV != "" && macV != e.Version {
		e.printf("\nThe Mac runs TidySafe %s, this app carries %s.\n", macV, e.Version)
		if err := e.macUpdate(ctx, cfg); err != nil && !errors.Is(err, ErrStopped) {
			return err
		}
	}

	if err := e.integrate(); err != nil {
		return err
	}
	e.step("start")
	if err := e.Sys.Start(e.exe(), "open"); err != nil {
		return fmt.Errorf("the app could not be started: %w", err)
	}
	e.done("TidySafe runs in the tray. Log in once in the window and let the browser save the password.")
	return nil
}

// --- Step 1: install or update the program ---

func (e *Env) install(o Options) error {
	e.step("program " + e.exe())
	if samePath(e.Self, e.exe()) {
		e.done("runs from the install folder")
		return nil
	}
	if o.Plan {
		e.done("would ask a running TidySafe to quit and copy " + e.Self + " here")
		return nil
	}
	if e.Sys.InstanceRunning() {
		e.done("asking the running TidySafe to quit")
		e.Sys.AskQuit()
		timeout := e.QuitTimeout
		if timeout == 0 {
			timeout = 10 * time.Second
		}
		if !e.Sys.WaitGone(timeout) {
			return errors.New("TidySafe did not quit: close TidySafe in the tray (Quit) and run setup again")
		}
	}
	if err := copyFile(e.Self, e.exe()); err != nil {
		return fmt.Errorf("the program could not be copied: %w", err)
	}
	e.done("installed version " + e.Version)
	return nil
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

func (e *Env) configure(ctx context.Context, o Options) (pcapp.Config, error) {
	e.step("configuration " + e.Files.Config())
	b, err := os.ReadFile(e.Files.Config())
	var cfg pcapp.Config
	fresh := false
	switch {
	case errors.Is(err, os.ErrNotExist):
		cfg, fresh = pcapp.DefaultConfig(), true
	case err != nil:
		return cfg, err
	default:
		cfg, err = pcapp.ParseConfig(b)
		var ce *pcapp.ConfigError
		if err != nil && !(errors.As(err, &ce) && ce.Key == "host_key") {
			return cfg, fmt.Errorf("%w (fix or delete the file)", err)
		}
	}
	// What OpenSSH's config knows from a PC set up before C112, as the default.
	def := sshConfigHost(filepath.Join(e.Home, ".ssh", "config"), cfg.AdminHost)
	if o.Plan && (fresh || cfg.AdminUser == "") {
		e.done("would ask for the Mac's address and the admin's short name")
		return cfg, nil
	}
	if fresh {
		if def.port != 0 {
			cfg.SSHPort = def.port
		}
		if cfg.Host, err = e.askValue("Address of the Mac (its IP address or name)", def.host, func(v string) bool {
			c := cfg
			c.Host = v
			var ce *pcapp.ConfigError
			return !errors.As(c.Validate(), &ce) || ce.Key != "host"
		}); err != nil {
			return cfg, err
		}
	}
	if cfg.AdminUser == "" { // new, or set up before C112
		if cfg.AdminUser, err = e.askValue("Short name of your admin user on the Mac (Terminal: whoami)", def.user, pcapp.AdminUserRe.MatchString); err != nil {
			return cfg, err
		}
	}
	if fresh {
		e.done(fmt.Sprintf("new: Mac %s, SSH port %d, admin %s, UI port %d", cfg.Host, cfg.SSHPort, cfg.AdminUser, cfg.UIPort))
	} else {
		e.done("kept")
	}

	e.step("the Mac's host key")
	khPath := filepath.Join(e.Home, ".ssh", "known_hosts")
	kh, err := os.ReadFile(khPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return cfg, err
	}
	if _, _, _, _, perr := ssh.ParseAuthorizedKey([]byte(cfg.HostKey)); cfg.HostKey == "" || perr != nil {
		line, err := FindHostKey(kh, cfg.Host, cfg.SSHPort)
		switch {
		case err == nil: // a PC set up with setup-ssh.ps1
			cfg.HostKey = line
			e.done("pinned from known_hosts")
		case !errors.Is(err, ErrNoKnownHost):
			return cfg, err
		case o.Plan:
			e.done("would show the Mac's fingerprint to compare")
			return cfg, nil
		default:
			if err := e.firstHostKey(ctx, &cfg); err != nil {
				return cfg, err
			}
		}
	} else if o.Plan {
		e.done("would compare the pinned key with the one the Mac presents")
	} else if err := e.checkHostKey(ctx, &cfg, kh, khPath); err != nil {
		return cfg, err
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	if !o.Plan {
		if err := pcapp.SaveConfig(e.Files.Config(), cfg); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

// askValue asks for a value; Enter takes the default. Three answers that are not valid end setup.
func (e *Env) askValue(q, def string, valid func(string) bool) (string, error) {
	for range 3 {
		if def != "" {
			e.printf("%s [%s]: ", q, def)
		} else {
			e.printf("%s: ", q)
		}
		l, err := e.Con.ReadLine()
		if err != nil {
			return "", err
		}
		v := strings.TrimSpace(l)
		if v == "" {
			v = def
		}
		if v != "" && valid(v) {
			return v, nil
		}
		e.printf("   That is not valid.\n")
	}
	return "", errors.New("no valid answer; run setup again")
}

// firstHostKey pins the Mac's host key the first time (§20.3 step 3, C112): the user compares
// its fingerprint with the one the Mac shows; only "yes" pins it. Never trust on first use.
func (e *Env) firstHostKey(ctx context.Context, cfg *pcapp.Config) error {
	scan := e.Scan
	if scan == nil {
		scan = ScanHostKey
	}
	k, err := scan(ctx, cfg.SSHAddr())
	if err != nil {
		return fmt.Errorf("the Mac does not answer at %s (%v): is it on, and is Remote Login on (INSTALL-MAC A2)?", cfg.SSHAddr(), err)
	}
	e.printf("\n   The Mac at %s presents this fingerprint:\n\n     %s\n\n", cfg.SSHAddr(), ssh.FingerprintSHA256(k))
	e.printf("   Compare it with the one the Mac shows (INSTALL-MAC A2). At the Mac itself, in Terminal:\n")
	e.printf("     ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub\n\n")
	if !e.ask("   Does the Mac show the same?") {
		return errors.New("the fingerprint was not confirmed; nothing is connected to this Mac")
	}
	cfg.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
	e.done("pinned")
	return nil
}

// checkHostKey compares the pinned host key with the one the Mac presents in the SSH handshake
// (§20.3 step 3, C81). A changed key is shown with both fingerprints and the command that shows
// the fingerprint at the Mac; only after "yes" is it stored in config.json and known_hosts.
func (e *Env) checkHostKey(ctx context.Context, cfg *pcapp.Config, kh []byte, khPath string) error {
	scan := e.Scan
	if scan == nil {
		scan = ScanHostKey
	}
	presented, err := scan(ctx, cfg.SSHAddr())
	if err != nil {
		e.done("pinned; the Mac did not answer (" + err.Error() + "), so it is compared at the connection")
		return nil
	}
	pinned, _, _, _, err := ssh.ParseAuthorizedKey([]byte(cfg.HostKey))
	if err != nil {
		return fmt.Errorf("host_key in config.json: %w", err)
	}
	if bytes.Equal(pinned.Marshal(), presented.Marshal()) {
		e.done("pinned, the Mac presents it")
		return nil
	}
	e.printf("\n   The Mac's identity has changed: it presents another host key than the one TidySafe\n")
	e.printf("   trusts. That is expected after the Mac was reinstalled or replaced. Otherwise it is a\n")
	e.printf("   warning sign: someone may be between this PC and the Mac.\n\n")
	e.printf("     trusted until now: %s\n", ssh.FingerprintSHA256(pinned))
	e.printf("     the Mac presents:  %s\n\n", ssh.FingerprintSHA256(presented))
	e.printf("   At the Mac itself (not over SSH), this command shows its fingerprint:\n")
	e.printf("     ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub\n\n")
	if !e.ask("   Does the Mac show the new fingerprint, and should TidySafe trust it?") {
		return errors.New("the new host key was not accepted; the connection stays blocked")
	}
	cfg.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(presented)))
	if _, err := FindHostKey(kh, cfg.Host, cfg.SSHPort); err == nil { // OpenSSH knows the Mac: keep it in step
		if err := pcapp.WriteFileAtomic(khPath, ReplaceKnownHost(kh, cfg.Host, cfg.SSHPort, presented)); err != nil {
			return fmt.Errorf("known_hosts: %w", err)
		}
	}
	e.done("the new key is trusted")
	return nil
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

func (e *Env) key(o Options) (ed25519.PrivateKey, error) {
	e.step("key " + e.Files.Key())
	p := e.Sys.Protector()
	if !o.NewKey {
		k, err := pcapp.LoadKey(p, e.Files.Key())
		switch {
		case err == nil:
			e.done("present")
			return k, nil
		case !errors.Is(err, os.ErrNotExist):
			return nil, fmt.Errorf("%w (setup --new-key makes a new one)", err)
		}
	}
	if o.Plan {
		e.done("would make a new key")
		return nil, nil
	}
	key, err := pcapp.NewKey()
	if err != nil {
		return nil, err
	}
	if err := pcapp.SaveKey(p, e.Files.Key(), key); err != nil {
		return nil, err
	}
	line, err := pcapp.PublicLine(key, "tidysafe-pc@"+e.Computer)
	if err != nil {
		return nil, err
	}
	if err := pcapp.WriteFileAtomic(e.Files.PubKey(), []byte(line+"\n")); err != nil {
		return nil, err
	}
	e.done("new key stored with DPAPI")
	return key, nil
}

// --- Step 5: probe ---

func (e *Env) probe(ctx context.Context, cfg pcapp.Config, key ed25519.PrivateKey) (bool, error) {
	c, err := e.dialer(cfg, key).Dial(ctx)
	switch {
	case err == nil:
		c.Close()
		return true, nil
	case errors.Is(err, pcapp.ErrAuth):
		return false, nil
	case errors.Is(err, pcapp.ErrHostKey):
		return false, errors.New("the Mac's identity has changed since the host key was checked: run setup again")
	}
	return false, fmt.Errorf("the Mac is not reachable (%v); is it on and on the network?", err)
}

// storedToken returns the stored token, or "" if there is none (§20.3 step 7).
func (e *Env) storedToken(o Options) (string, error) {
	p := e.Sys.Protector()
	if o.NewToken {
		os.Remove(e.Files.Token())
	}
	t, err := pcapp.LoadToken(p, e.Files.Token())
	switch {
	case err == nil:
		return t, nil
	case !errors.Is(err, os.ErrNotExist):
		e.done(err.Error() + "; a new token is fetched")
		os.Remove(e.Files.Token())
	}
	return "", nil
}

// --- Steps 6 and 7: hand-over and token (a maintenance run, §20.3.1) ---

// handOver logs in as the admin user once: it leaves the key and the token request, copies the
// kit if the Mac needs it, runs the installer on "yes" and fetches the token it made.
func (e *Env) handOver(ctx context.Context, cfg pcapp.Config, accepted, haveToken bool) (string, error) {
	e.step("hand-over to the Mac (admin login " + cfg.AdminUser + "@" + cfg.Host + ")")
	m, pw, err := e.login(ctx, cfg)
	if err != nil {
		return "", err
	}
	defer m.Close()
	defer clear(pw)
	if !accepted {
		pub, err := os.ReadFile(e.Files.PubKey())
		if err != nil {
			return "", err
		}
		if err := macWrite(ctx, m, "pc-tunnel.pub", pub); err != nil {
			return "", err
		}
		e.done("key copied to ~/" + kitPub)
	}
	if !haveToken {
		if err := macWrite(ctx, m, "pc-wants-token", []byte{}); err != nil {
			return "", err
		}
		e.done("asked the Mac for an API token")
	}
	if err := e.kitIfNeeded(ctx, m); err != nil {
		return "", err
	}
	if !e.ask("Run the installer on the Mac now?") {
		e.printf("\nRun setup again when you are ready, or choose Update the Mac… in the TidySafe tray menu.\n")
		return "", ErrStopped
	}
	if err := e.runInstaller(ctx, m, pw, "in-force"); err != nil {
		return "", err
	}
	if haveToken {
		return "", nil
	}
	return e.fetchToken(ctx, m)
}

// kitIfNeeded copies the kit when TidySafe is missing on the Mac, has another version, or the
// installer is not in ~/tidysafe-install.
func (e *Env) kitIfNeeded(ctx context.Context, m Mac) error {
	v := macVersion(ctx, m)
	_, missing := m.Output(ctx, existsCmd("install.sh"), nil)
	switch {
	case v == "":
		e.done("TidySafe is not installed on the Mac yet")
	case v != e.Version:
		e.done("the Mac has " + v + ", this app carries " + e.Version)
	case missing != nil:
		e.done("the installer is missing in ~/" + kit)
	default:
		e.done("the Mac has " + v + ", like this app")
		return nil
	}
	newPolicy, err := e.copyKit(ctx, m)
	if err != nil || !newPolicy {
		return err
	}
	return e.editNewPolicy(ctx, m)
}

func (e *Env) fetchToken(ctx context.Context, m Mac) (string, error) {
	e.step("API token")
	out, err := m.Output(ctx, "/bin/cat "+kitToken, nil)
	t := strings.TrimSpace(string(out))
	clear(out)
	if err != nil || !pcapp.ValidToken(t) {
		return "", errors.New("no API token on the Mac: is ui.api enabled in policy.yaml? Then run setup --new-token")
	}
	if err := pcapp.SaveToken(e.Sys.Protector(), e.Files.Token(), t); err != nil {
		return "", err
	}
	if _, err := m.Output(ctx, "/bin/rm -f "+kitToken, nil); err != nil {
		e.done("warning: the token could not be deleted on the Mac: rm ~/" + kitToken)
	}
	e.done("stored with DPAPI, deleted on the Mac")
	return t, nil
}

// MacUpdate is Update the Mac… (§20.3.1): the Mac's version, then on "yes" the kit and the
// installer with the settings in force. It also repairs an installation of the same version.
func MacUpdate(ctx context.Context, e *Env) error {
	cfg, err := pcapp.LoadConfig(e.Files.Config())
	if err != nil {
		return fmt.Errorf("%w; run setup", err)
	}
	return e.macUpdate(ctx, cfg)
}

func (e *Env) macUpdate(ctx context.Context, cfg pcapp.Config) error {
	e.step("update the Mac (admin login " + cfg.AdminUser + "@" + cfg.Host + ")")
	m, pw, err := e.login(ctx, cfg)
	if err != nil {
		return err
	}
	defer m.Close()
	defer clear(pw)
	switch v := macVersion(ctx, m); v {
	case "":
		e.done("TidySafe is not installed on the Mac yet; this app carries " + e.Version)
	case e.Version:
		e.done("the Mac has " + v + ", like this app; installing it again repairs it")
	default:
		e.done("the Mac has " + v + ", this app carries " + e.Version)
	}
	if !e.ask("Install TidySafe " + e.Version + " on the Mac now?") {
		return ErrStopped
	}
	newPolicy, err := e.copyKit(ctx, m)
	if err != nil {
		return err
	}
	if newPolicy {
		if err := e.editNewPolicy(ctx, m); err != nil {
			return err
		}
	}
	return e.runInstaller(ctx, m, pw, "in-force")
}

// --- Step 8: connection test ---

// ConnectionTest checks tunnel, /anchor and /api/summary with the exact cause (§20.3 step 8);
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
	api := pcapp.NewAPI(c, cfg.UIAddr(), token)
	defer api.Close()
	tail, err := api.Anchor(ctx, 0)
	switch {
	case errors.Is(err, pcapp.ErrDaemonDown):
		return 0, "", fmt.Errorf("UI port %d refused: TidySafe is not running on the Mac, or ui_port in config.json differs from ui.bind", cfg.UIPort)
	case err != nil:
		return 0, "", fmt.Errorf("GET /anchor: %v", err)
	}
	sum, err := api.Summary(ctx, nil)
	if err != nil {
		if errors.Is(err, pcapp.ErrTokenRejected) {
			return 0, "", errors.New("token rejected: run setup --new-token")
		}
		return 0, "", fmt.Errorf("GET /api/summary: %v", err)
	}
	return tail.Seq, sum.Version, nil
}

// --- Step 9: integration ---

// protocols are the links registered for the app, each with one fixed command (§20.3).
var protocols = []struct{ name, command, does string }{
	{pcapp.ProtocolOpen, "open", "opens the window"},
	{pcapp.ProtocolEditRules, "edit-rules", "the button Edit rules…"},
	{pcapp.ProtocolEditSettings, "edit-settings", "the button Edit settings…"},
}

func (e *Env) integrate() error {
	e.step("Windows integration")
	exe := e.exe()
	run := `"` + exe + `" run --logon`
	if e.Sys.RunEntry() != run {
		if err := e.Sys.SetRunEntry(run); err != nil {
			return fmt.Errorf("the Run entry: %w", err)
		}
		e.done("starts at logon")
	}
	for _, l := range protocols {
		command := `"` + exe + `" ` + l.command
		if e.Sys.ProtocolCommand(l.name) == command {
			continue
		}
		if err := e.Sys.SetProtocol(l.name, command, `"`+exe+`",0`); err != nil {
			return fmt.Errorf("protocol %s: %w", l.name, err)
		}
		e.done("protocol " + l.name + ": " + l.does)
	}
	desktop, programs, err := e.Sys.Folders()
	if err != nil {
		return err
	}
	for _, dir := range []string{desktop, programs} {
		lnk := filepath.Join(dir, pcapp.ShortcutName)
		// Written each time, so a moved or changed shortcut is repaired. The Start menu one carries
		// the app ID and the toast activator ID that toasts need (§20.7.4, C79).
		if err := e.Sys.CreateShortcut(lnk, exe, "open", "TidySafe: documents filed on the Mac", dir == programs); err != nil {
			return fmt.Errorf("shortcut %s: %w", lnk, err)
		}
	}
	e.done("shortcuts on the desktop and in the Start menu")
	switch how, err := e.Sys.TestNotify(); {
	case err != nil:
		e.done("test notification failed: " + err.Error() + " (Settings > System > Notifications)")
	case how == "toast":
		e.done("a test notification should have appeared; it stays in the notification center (else: Settings > System > Notifications)")
	default:
		e.done("a test notification should have appeared as a " + how)
	}
	return nil
}

// planRest prints steps 5 to 11 for --plan.
func (e *Env) planRest(cfg pcapp.Config, haveKey bool) {
	_, terr := os.Stat(e.Files.Token())
	e.step("steps that need the Mac")
	if !haveKey {
		e.done("would probe the tunnel with the new key, copy pc-tunnel.pub to the Mac and offer to run the installer")
	} else {
		e.done("would probe the tunnel; if the Mac does not accept the key, copy pc-tunnel.pub and offer to run the installer")
	}
	if terr != nil {
		e.done("would ask the Mac for an API token and fetch it")
	}
	e.done(fmt.Sprintf("would test the connection to %s, UI port %d", cfg.SSHAddr(), cfg.UIPort))
	e.done("would set the Run entry, the protocols tidysafe:, tidysafe-edit-rules: and tidysafe-edit-settings:, the shortcuts and show a test notification")
	e.done("would start " + e.exe())
}
