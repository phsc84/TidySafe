package pcsetup

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	if !accepted || token == "" {
		if err := e.handOver(ctx, accepted, token != ""); err != nil {
			return err
		}
		if !accepted {
			if accepted, err = e.probe(ctx, cfg, key); err != nil {
				return err
			}
			if !accepted {
				return errors.New("the Mac still does not accept the key; check the installer's output and run setup again")
			}
		}
		if token == "" {
			if token, err = e.fetchToken(ctx); err != nil {
				return err
			}
		}
	}

	e.step("connection test")
	if seq, err := ConnectionTest(ctx, e.dialer(cfg, key), cfg, token); err != nil {
		e.done(err.Error())
		return errors.New("the connection test failed; nothing after it was changed")
	} else {
		e.done(fmt.Sprintf("Connection OK (seq %d)", seq))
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
	switch {
	case errors.Is(err, os.ErrNotExist):
		cfg = pcapp.DefaultConfig()
		if cfg.Host, cfg.SSHPort, err = e.adminAddress(ctx, cfg.AdminHost); err != nil {
			return cfg, err
		}
		e.done(fmt.Sprintf("new: Mac %s, SSH port %d, UI port %d", cfg.Host, cfg.SSHPort, cfg.UIPort))
	case err != nil:
		return cfg, err
	default:
		cfg, err = pcapp.ParseConfig(b)
		var ce *pcapp.ConfigError
		if err != nil && !(errors.As(err, &ce) && ce.Key == "host_key") {
			return cfg, fmt.Errorf("%w (fix or delete the file)", err)
		}
		e.done("kept")
	}

	e.step("the Mac's host key")
	khPath := filepath.Join(e.Home, ".ssh", "known_hosts")
	kh, err := os.ReadFile(khPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return cfg, err
	}
	line, err := FindHostKey(kh, cfg.Host, cfg.SSHPort)
	if err != nil {
		return cfg, fmt.Errorf("%w: run scripts\\setup-ssh.ps1 first", err)
	}
	if _, _, _, _, perr := ssh.ParseAuthorizedKey([]byte(cfg.HostKey)); cfg.HostKey == "" || perr != nil {
		cfg.HostKey = line // new, or unreadable in config.json
		e.done("pinned from known_hosts")
	}
	if o.Plan {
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
	if err := pcapp.WriteFileAtomic(khPath, ReplaceKnownHost(kh, cfg.Host, cfg.SSHPort, presented)); err != nil {
		return fmt.Errorf("known_hosts: %w", err)
	}
	e.done("the new key is trusted (config.json and known_hosts)")
	return nil
}

// adminAddress asks ssh.exe -G for the admin host's address and port (§20.3 step 2).
func (e *Env) adminAddress(ctx context.Context, admin string) (string, int, error) {
	out, err := e.Run.Run(ctx, "ssh", []string{"-G", admin}, false)
	if err != nil {
		return "", 0, fmt.Errorf("ssh -G %s: %w (run scripts\\setup-ssh.ps1 first)", admin, err)
	}
	host, port := "", 22
	for _, l := range strings.Split(string(out), "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), " ")
		switch k {
		case "hostname":
			host = v
		case "port":
			if n, err := strconv.Atoi(v); err == nil {
				port = n
			}
		}
	}
	if host == "" || host == admin {
		return "", 0, fmt.Errorf("no address for %s in ~/.ssh/config: run scripts\\setup-ssh.ps1 first", admin)
	}
	return host, port, nil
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

// --- Steps 6 and 7: hand-over and token ---

func (e *Env) admin(ctx context.Context, command string) ([]byte, error) {
	return e.Run.Run(ctx, "ssh", []string{"-o", "BatchMode=yes", e.adminHost(), command}, false)
}

func (e *Env) adminHost() string {
	c, err := os.ReadFile(e.Files.Config())
	if err == nil {
		var cfg struct {
			AdminHost string `json:"admin_host"`
		}
		if json.Unmarshal(c, &cfg) == nil && cfg.AdminHost != "" {
			return cfg.AdminHost
		}
	}
	return pcapp.DefaultAdminHost
}

func (e *Env) handOver(ctx context.Context, accepted, haveToken bool) error {
	e.step("hand-over to the Mac (admin login " + e.adminHost() + ")")
	if _, err := e.admin(ctx, "test -f "+kitInstaller); err != nil {
		return fmt.Errorf("~/%s/install.sh is missing on the Mac (or the admin login failed): run scripts\\mac-kit.ps1 first: %w", kit, err)
	}
	if !accepted {
		if _, err := e.Run.Run(ctx, "scp", []string{"-q", "-o", "BatchMode=yes", e.Files.PubKey(), e.adminHost() + ":" + kitPub}, false); err != nil {
			return fmt.Errorf("the key could not be copied to the Mac: %w", err)
		}
		e.done("key copied to ~/" + kitPub)
	}
	if !haveToken {
		if _, err := e.admin(ctx, "touch "+kitWants); err != nil {
			return fmt.Errorf("could not ask the Mac for a token: %w", err)
		}
		e.done("asked the Mac for an API token")
	}
	installer := "sudo bash ~/" + kitInstaller
	if !e.ask("Run the installer on the Mac now? It asks for the Mac password.") {
		e.printf("\nRun it yourself, then this setup again:\n  ssh -t %s \"%s\"\n", e.adminHost(), installer)
		return ErrStopped
	}
	if _, err := e.Run.Run(ctx, "ssh", []string{"-t", e.adminHost(), installer}, true); err != nil {
		return fmt.Errorf("the installer on the Mac failed: %w", err)
	}
	return nil
}

func (e *Env) fetchToken(ctx context.Context) (string, error) {
	e.step("API token")
	out, err := e.admin(ctx, "cat "+kitToken+" 2>/dev/null")
	t := strings.TrimSpace(string(out))
	clear(out)
	if err != nil || !pcapp.ValidToken(t) {
		return "", errors.New("no API token on the Mac: is ui.api enabled in policy.yaml? Then run setup --new-token")
	}
	if err := pcapp.SaveToken(e.Sys.Protector(), e.Files.Token(), t); err != nil {
		return "", err
	}
	if _, err := e.admin(ctx, "rm -f "+kitToken); err != nil {
		e.done("warning: the token could not be deleted on the Mac: rm ~/" + kitToken)
	}
	e.done("stored with DPAPI, deleted on the Mac")
	return t, nil
}

// --- Step 8: connection test ---

// ConnectionTest checks tunnel, /anchor and /api/summary with the exact cause (§20.3 step 8);
// diag runs it too.
func ConnectionTest(ctx context.Context, d pcapp.Dialer, cfg pcapp.Config, token string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, err := d.Dial(ctx)
	switch {
	case errors.Is(err, pcapp.ErrHostKey):
		return 0, errors.New("the Mac's identity has changed: run setup, which shows the new fingerprint")
	case errors.Is(err, pcapp.ErrAuth):
		return 0, errors.New("key not authorized: the installer on the Mac has not run yet; run setup again")
	case err != nil:
		return 0, fmt.Errorf("the Mac is not reachable: %v", err)
	}
	defer c.Close()
	api := pcapp.NewAPI(c, cfg.UIAddr(), token)
	defer api.Close()
	tail, err := api.Anchor(ctx, 0)
	switch {
	case errors.Is(err, pcapp.ErrDaemonDown):
		return 0, fmt.Errorf("UI port %d refused: TidySafe is not running on the Mac, or ui_port in config.json differs from ui.bind", cfg.UIPort)
	case err != nil:
		return 0, fmt.Errorf("GET /anchor: %v", err)
	}
	if _, err := api.Summary(ctx, nil); err != nil {
		if errors.Is(err, pcapp.ErrTokenRejected) {
			return 0, errors.New("token rejected: run setup --new-token")
		}
		return 0, fmt.Errorf("GET /api/summary: %v", err)
	}
	return tail.Seq, nil
}

// --- Step 9: integration ---

func (e *Env) integrate() error {
	e.step("Windows integration")
	exe := e.exe()
	run := `"` + exe + `" run --logon`
	if e.Sys.RunEntry() != run {
		if err := e.Sys.SetRunEntry(run); err != nil {
			return fmt.Errorf("Run entry: %w", err)
		}
		e.done("starts at logon")
	}
	open := `"` + exe + `" open`
	if e.Sys.ProtocolCommand() != open {
		if err := e.Sys.SetProtocol(open, `"`+exe+`",0`); err != nil {
			return fmt.Errorf("protocol tidysafe: %w", err)
		}
		e.done("protocol tidysafe: opens the window")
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
	e.done("would set the Run entry, the protocol tidysafe:, the shortcuts and show a test notification")
	e.done("would start " + e.exe())
}
