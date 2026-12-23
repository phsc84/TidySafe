package pcsetup

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/wire"
)

// --- fakes ---

type fakeDPAPI struct{}

func (fakeDPAPI) Protect(p []byte) ([]byte, error) { return append([]byte("DPAPI:"), p...), nil }
func (fakeDPAPI) Unprotect(b []byte) ([]byte, error) {
	if !bytes.HasPrefix(b, []byte("DPAPI:")) {
		return nil, errors.New("invalid")
	}
	return bytes.Clone(b[6:]), nil
}

type fakeSys struct {
	notifyErr error
	elevated  bool
	running   bool
	quitAsked bool
	run       string
	protocols map[string]string
	shortcuts []string
	toastLnk  []string // shortcuts written with the app ID
	balloons  int
	cleared   int
	stays     bool // does not quit
	noAdmin   bool // the user says No when Windows asks
	asked     int  // how often Windows asked
	self, dir string
	started   []string
	desktop   string
	programs  string
}

func (s *fakeSys) Elevated() bool              { return s.elevated }
func (s *fakeSys) Protector() pcapp.Protector  { return fakeDPAPI{} }
func (s *fakeSys) InstanceRunning() bool       { return s.running }
func (s *fakeSys) AskQuit() bool               { s.quitAsked = true; s.running = s.running && s.stays; return true }
func (s *fakeSys) WaitGone(time.Duration) bool { return !s.running }
func (s *fakeSys) SetRunEntry(c string) error  { s.run = c; return nil }
func (s *fakeSys) RunEntry() string            { return s.run }
func (s *fakeSys) DeleteRunEntry() error       { s.run = ""; return nil }
func (s *fakeSys) SetProtocol(n, c, _ string) error {
	if s.protocols == nil {
		s.protocols = map[string]string{}
	}
	s.protocols[n] = c
	return nil
}
func (s *fakeSys) ProtocolCommand(n string) string { return s.protocols[n] }
func (s *fakeSys) DeleteProtocol(n string) error   { delete(s.protocols, n); return nil }
func (s *fakeSys) InstallProgram() error {
	if s.asked++; s.noAdmin {
		return ErrNoAdmin
	}
	return CopyProgram(s.self, s.dir)
}
func (s *fakeSys) RemoveProgram() error {
	if s.asked++; s.noAdmin {
		return ErrNoAdmin
	}
	_, err := DeleteProgram(s.dir, filepath.Dir(s.dir))
	return err
}
func (s *fakeSys) TestNotify() (string, error) { s.balloons++; return "toast", s.notifyErr }
func (s *fakeSys) ClearNotifications() error   { s.cleared++; return nil }
func (s *fakeSys) Start(exe string, a ...string) error {
	s.started = append(s.started, exe+" "+strings.Join(a, " "))
	return nil
}
func (s *fakeSys) Folders() (string, string, error) {
	return s.desktop, s.programs, nil
}
func (s *fakeSys) CreateShortcut(lnk, target, args, _ string, toast bool) error {
	s.shortcuts = append(s.shortcuts, lnk)
	if toast {
		s.toastLnk = append(s.toastLnk, lnk)
	}
	return os.WriteFile(lnk, []byte(target+" "+args), 0o644)
}

// fakeMac is the admin login of maintenance runs, answering the fixed commands like the Mac.
type fakeMac struct {
	mu        sync.Mutex
	calls     []string
	files     map[string][]byte // ~/tidysafe-install
	version   string            // installed TidySafe, "" if none
	token     string            // left by the installer in ~/tidysafe-install/api-token
	asked     []byte            // the last pc-wants-token the installer saw
	noToken   bool              // the installer leaves none
	authorize func()            // the installer adds the key
	password  string
	logins    int
	inForce   string                               // /usr/local/etc/tidysafe/policy.yaml, "" if not installed
	rules     string                               // rules.yaml in force
	putErr    error                                // of rules put and policy put
	stopped   bool                                 // the daemon: settings are saved but not applied
	drop      int                                  // so many commands more, then the connection is lost
	script    func(t Terminal, nonce string) error // install.sh --app
	running   bool                                 // tidysafe status
}

func (m *fakeMac) login(_ context.Context, cfg pcapp.Config, pw []byte) (Mac, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logins++
	if string(pw) != m.password || cfg.AdminUser != "admin" {
		return nil, ErrWrongPassword
	}
	return m, nil
}

func (m *fakeMac) Close() error { return nil }

func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:4]) }

// checkPolicy stands for `policy check`: a misspelt mode is a problem, dry_run and the model need the installer.
func (m *fakeMac) checkPolicy(text string) macAnswer {
	value := func(s, key string) string {
		_, v, _ := strings.Cut(s, key+": ")
		v, _, _ = strings.Cut(v, "\n")
		return v
	}
	a := macAnswer{Mode: value(text, "mode")}
	if modeText[a.Mode] == "" {
		return macAnswer{Problems: []Problem{{3, "runtime.mode: " + a.Mode + " is not a mode"}}}
	}
	if m.inForce == "" {
		return a
	}
	if old := value(m.inForce, "mode"); old != a.Mode {
		a.Changed = append(a.Changed, "runtime.mode")
		if old == "dry_run" || a.Mode == "dry_run" {
			a.NeedsInstaller = append(a.NeedsInstaller, "runtime.mode")
		}
	}
	return a
}

func (m *fakeMac) Output(_ context.Context, cmd string, stdin []byte) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.drop > 0 {
		if m.drop--; m.drop == 0 {
			return nil, errors.New("connection lost")
		}
	}
	say := func(call string) { m.calls = append(m.calls, call) }
	no := func(status int, msg string) ([]byte, error) { return nil, &CommandError{Status: status, Message: msg} }
	var in macText
	switch cmd {
	case macPolicyCheckCmd, kitPolicyCheckCmd, macPolicyPutCmd, macRulesCheckCmd, macRulesPutCmd:
		if err := json.Unmarshal(stdin, &in); err != nil {
			return nil, err
		}
	}
	switch {
	case cmd == macStatusCmd:
		say("status")
		if !m.running {
			return no(3, "")
		}
		return nil, nil
	case cmd == macVersionCmd:
		say("version")
		if m.version == "" {
			return no(127, "")
		}
		return []byte("tidysafe " + m.version + " (commit abc, go1.27)\n"), nil
	case strings.HasPrefix(cmd, "/bin/test -e "+kit+"/"):
		name := strings.TrimPrefix(cmd, "/bin/test -e "+kit+"/")
		say("test " + name)
		if _, ok := m.files[name]; !ok {
			return no(1, "")
		}
		return nil, nil
	case strings.HasPrefix(cmd, "umask 077 && "):
		f := strings.Fields(cmd)
		name := strings.TrimPrefix(f[len(f)-1], kit+"/")
		if want, _ := writeCmd(name); want != cmd {
			return nil, fmt.Errorf("unexpected write: %s", cmd)
		}
		say("write " + name)
		m.files[name] = slices.Clone(stdin)
		return nil, nil
	case cmd == macPolicyHereCmd:
		say("cat policy.yaml")
		return slices.Clone(m.files["policy.yaml"]), nil
	case cmd == macPolicyCmd:
		say("cat policy in force")
		if m.inForce == "" {
			return no(1, "")
		}
		return []byte(m.inForce), nil
	case cmd == macPolicyGetCmd:
		say("policy get")
		if m.inForce == "" {
			return no(127, "")
		}
		return json.Marshal(macText{Text: m.inForce, Version: hash(m.inForce)})
	case cmd == macPolicyCheckCmd:
		say("policy check")
		return json.Marshal(m.checkPolicy(in.Text))
	case cmd == kitPolicyCheckCmd:
		say("kit policy check")
		return json.Marshal(m.checkPolicy(in.Text))
	case cmd == macPolicyPutCmd:
		say("policy put")
		if in.Version != hash(m.inForce) {
			return no(6, "tidysafe policy put: conflict: the settings were changed")
		}
		if m.putErr != nil {
			return nil, m.putErr
		}
		a := m.checkPolicy(in.Text)
		if len(a.Problems)+len(a.NeedsInstaller) == 0 {
			m.inForce, a.Applied = in.Text, !m.stopped
		}
		return json.Marshal(a)
	case cmd == macRulesGetCmd:
		say("rules get")
		if m.rules == "" {
			return no(2, "usage: tidysafe rules check [--policy PATH] [FILE]")
		}
		return json.Marshal(macText{Text: m.rules, Version: hash(m.rules), NextID: "r-0008"})
	case cmd == macRulesCheckCmd, cmd == macRulesPutCmd:
		if strings.Contains(in.Text, "ruls") {
			say("rules problem")
			return json.Marshal(macAnswer{Problems: []Problem{{2, "field ruls not found"}, {0, "no rules"}}})
		}
		if cmd == macRulesCheckCmd {
			say("rules check")
			return json.Marshal(macAnswer{Rules: 1})
		}
		say("rules put")
		if in.Version != hash(m.rules) {
			return no(6, "tidysafe rules_save: conflict: rules.yaml changed")
		}
		if m.putErr != nil {
			return nil, m.putErr
		}
		m.rules = in.Text
		return json.Marshal(macAnswer{Rules: 1})
	case cmd == "/bin/cat "+kitToken:
		say("cat token")
		return []byte(m.token + "\n"), nil
	case cmd == "/bin/rm -f "+kitToken:
		say("rm token")
		m.token = ""
		return nil, nil
	}
	return nil, fmt.Errorf("unexpected: %s", cmd)
}

// installed is what the Mac has after the installer has run to its end.
func (m *fakeMac) installed(cmd string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.files["pc-tunnel.pub"]; ok && m.authorize != nil {
		m.authorize()
	}
	if b, ok := m.files["pc-wants-token"]; ok && !m.noToken {
		m.asked = b
		m.token = "ts_" + strings.Repeat("Q", 30)
		delete(m.files, "pc-wants-token")
	}
	m.version = "v-test"
	if strings.Contains(cmd, "--settings new") || m.inForce == "" {
		m.inForce = string(m.files["policy.yaml"])
	}
}

func (m *fakeMac) log() []string { m.mu.Lock(); defer m.mu.Unlock(); return slices.Clone(m.calls) }

// fakeKit is the Mac kit of a build.
type fakeKit struct{}

const examplePolicy = "version: 3\nruntime:\n  mode: dry_run\n"

func (fakeKit) Read(src string) ([]byte, error) {
	if src == "policy.example.yaml" {
		return []byte(examplePolicy), nil
	}
	return []byte("kit:" + src), nil
}

// fakeTunnel stands for the Mac's sshd: it accepts the keys in authorized and forwards to the UI.
type fakeTunnel struct {
	mu         sync.Mutex
	authorized map[string]bool
	hostKey    string
	ui         string
	scanErr    error
}

type tunnelConn struct{ ui string }

func (t tunnelConn) DialUI(ctx context.Context) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "tcp", t.ui)
}
func (tunnelConn) Keepalive(context.Context) error { return nil }
func (tunnelConn) Close() error                    { return nil }
func (tunnelConn) Done() <-chan struct{}           { return nil }

type dialFunc func(ctx context.Context) (pcapp.Conn, error)

func (f dialFunc) Dial(ctx context.Context) (pcapp.Conn, error) { return f(ctx) }

func (t *fakeTunnel) dial(c pcapp.Config, key ed25519.PrivateKey) pcapp.Dialer {
	return dialFunc(func(context.Context) (pcapp.Conn, error) {
		t.mu.Lock()
		defer t.mu.Unlock()
		if !sameKey(c.HostKey, t.hostKey) {
			return nil, pcapp.ErrHostKey
		}
		if !t.authorized[string(key.Public().(ed25519.PublicKey))] {
			return nil, pcapp.ErrAuth
		}
		return tunnelConn{ui: t.ui}, nil
	})
}

// scan is the handshake: the Mac presents its current host key.
func (t *fakeTunnel) scan(context.Context, string) (ssh.PublicKey, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.scanErr != nil {
		return nil, t.scanErr
	}
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(t.hostKey))
	return k, err
}

func (t *fakeTunnel) authorize(pubLine string) {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pubLine))
	if err != nil {
		panic(err)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.authorized[string(k.(ssh.CryptoPublicKey).CryptoPublicKey().(ed25519.PublicKey))] = true
}

// --- the PC ---

type pc struct {
	t          *testing.T
	env        *Env
	ui         *scriptUI
	sys        *fakeSys
	mac        *fakeMac
	out        bytes.Buffer
	tunnel     *fakeTunnel
	home       string
	dist       string
	token      string // the token the fake daemon accepts
	macVersion string // the version the fake daemon reports
	older      bool   // the Mac has a TidySafe from before C137
}

func hostKeyLine(t *testing.T) string {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	k, _ := ssh.NewPublicKey(pub)
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

func newPC(t *testing.T) *pc {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "Users", "me")
	local := filepath.Join(home, "AppData", "Local")
	dist := filepath.Join(root, "dev", "dist")
	for _, d := range []string{filepath.Join(home, ".ssh"), dist, filepath.Join(home, "Desktop"), filepath.Join(home, "Programs")} {
		os.MkdirAll(d, 0o755)
	}
	self := filepath.Join(dist, pcapp.ExeName)
	os.WriteFile(self, []byte("new exe"), 0o755)
	hk := hostKeyLine(t)
	// known_hosts as setup-ssh.ps1 leaves it: a hashed entry for the Mac, another host in clear.
	salt := []byte("0123456789abcdefghij")
	m := hmac.New(sha1.New, salt)
	m.Write([]byte("10.10.10.10"))
	hashed := "|1|" + base64.StdEncoding.EncodeToString(salt) + "|" + base64.StdEncoding.EncodeToString(m.Sum(nil))
	os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte("other.example.org "+hostKeyLine(t)+"\n"+hashed+" "+hk+"\n"), 0o644)

	// ~/.ssh/config as setup-ssh.ps1 leaves it: the defaults for address and admin name.
	os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte("Host other\n  HostName 10.0.0.1\n\nHost tidysafe-admin\n  HostName 10.10.10.10\n  User admin\n"), 0o644)

	p := &pc{t: t, home: home, dist: dist, token: "ts_" + strings.Repeat("Q", 30), macVersion: "v-test"}
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.older { // from before C137: asks for the password of its web pages
			w.Header().Set("WWW-Authenticate", "Basic")
			w.WriteHeader(401)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+p.token {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/v1/anchor":
			json.NewEncoder(w).Encode(wire.Anchor{Seq: 1046, Hash: strings.Repeat("a", 64)})
		case "/v1/summary":
			json.NewEncoder(w).Encode(wire.Summary{API: wire.API, Tail: 1046, Version: p.macVersion})
		}
	}))
	t.Cleanup(daemon.Close)
	p.tunnel = &fakeTunnel{authorized: map[string]bool{}, hostKey: hk, ui: daemon.Listener.Addr().String()}
	programDir := filepath.Join(root, "Program Files", "TidySafe")
	p.sys = &fakeSys{self: self, dir: programDir, desktop: filepath.Join(home, "Desktop"), programs: filepath.Join(home, "Programs")}
	p.mac = &fakeMac{password: "pw", files: map[string][]byte{}, script: play(whole...)}
	files := pcapp.Files{Dir: filepath.Join(local, "TidySafe")}
	p.mac.authorize = func() {
		b, _ := os.ReadFile(files.PubKey())
		p.tunnel.authorize(strings.TrimSpace(string(b)))
	}
	p.env = &Env{Files: files, ProgramDir: programDir, OldProgramDir: filepath.Join(local, "Programs", "TidySafe"), Self: self, Home: home, Computer: "PC1", Version: "v-test",
		Sys: p.sys, Out: &p.out, Login: p.mac.login, Kit: fakeKit{}, Dial: p.tunnel.dial, Scan: p.tunnel.scan, QuitTimeout: time.Millisecond, TestTimeout: 20 * time.Millisecond}
	p.script(scriptUI{})
	return p
}

// script sets the answers for the next runs and forgets what was shown before.
func (p *pc) script(u scriptUI) *scriptUI {
	u.t, u.mu = p.t, new(sync.Mutex)
	p.ui = &u
	p.env.UI = p.ui
	p.mac.mu.Lock()
	p.mac.calls, p.mac.logins = nil, 0
	p.mac.mu.Unlock()
	return p.ui
}

// setup runs setup with the answers of u and returns its last page.
func (p *pc) setup(o Options, u scriptUI) ResultPage {
	p.t.Helper()
	ui := p.script(u)
	if err := Setup(context.Background(), p.env, o); err != nil {
		p.t.Fatalf("setup: %v; log %q", err, ui.log)
	}
	ui.cleared()
	if p.out.Len() != 0 {
		p.t.Errorf("console output: %s", p.out.String())
	}
	if len(ui.results) == 0 {
		return ResultPage{}
	}
	return ui.results[len(ui.results)-1]
}

// fresh are the answers of a first setup on a PC set up with setup-ssh.ps1: Install, address and user
// from ~/.ssh/config, the Mac password, Next for the settings, Install, Open TidySafe.
func fresh() scriptUI {
	return scriptUI{choices: []int{1}, forms: []map[string]string{{}}, passwords: []string{"pw"}, edits: []func(EditPage) error{next}, overviews: []error{nil}, actions: []Action{ActionOpen}}
}

// next presses Next without a change.
func next(p EditPage) error {
	if a := p.Save(context.Background(), p.Content); !a.Done {
		return fmt.Errorf("not saved: %+v", a)
	}
	return nil
}

// ready is a PC that is set up; the program runs.
func ready(t *testing.T) *pc {
	t.Helper()
	p := newPC(t)
	if r := p.setup(Options{}, fresh()); r.Kind != ResultDone {
		t.Fatalf("%+v", r)
	}
	p.sys.running, p.sys.started, p.sys.quitAsked = true, nil, false
	p.script(scriptUI{})
	return p
}

func TestSetupFreshPC(t *testing.T) {
	p := newPC(t)
	p.sys.protocols = map[string]string{"tidysafe-edit-rules": "old", "tidysafe-edit-settings": "old"} // from before C137
	r := p.setup(Options{}, fresh())
	if r.Kind != ResultDone || r.Title != "TidySafe is ready" || !r.Open || !strings.Contains(r.all(), "nothing is filed without your approval") {
		t.Errorf("result %+v", r)
	}
	if b, _ := os.ReadFile(p.env.exe()); string(b) != "new exe" {
		t.Error("program not installed")
	}
	cfg, err := pcapp.LoadConfig(p.env.Files.Config())
	if err != nil || cfg.Host != "10.10.10.10" || cfg.SSHPort != 22 || cfg.UIPort != 8484 || cfg.AdminUser != "admin" || !sameKey(cfg.HostKey, p.tunnel.hostKey) {
		t.Fatalf("config %+v %v", cfg, err)
	}
	pub, _ := os.ReadFile(p.env.Files.PubKey())
	if !strings.HasPrefix(string(pub), "ssh-ed25519 ") || !strings.HasSuffix(string(pub), " tidysafe-pc@PC1\n") {
		t.Errorf("pc-tunnel.pub %q", pub)
	}
	kitCopy := []string{"write bin/tidysafe", "write install.sh", "write uninstall.sh", "write golive-check.sh", "write tidysafe.plist", "write tidysafe-ingest.plist",
		"write tidysafe-pf.plist", "write tidysafe-llm.plist", "write tidysafe.anchor", "write tidysafe-sshd.conf"}
	want := slices.Concat([]string{"write pc-tunnel.pub", "write pc-wants-token", "cat policy in force"}, kitCopy,
		[]string{"test policy.yaml", "write policy.yaml", "test rules.yaml", "write rules.yaml", "cat policy.yaml", "kit policy check", "write policy.yaml", "version"}, kitCopy,
		[]string{"test policy.yaml", "test rules.yaml", "[app] " + installerCmd("in-force", "") + " --app", "cat token", "rm token"})
	if got := p.mac.log(); !slices.Equal(got, want) {
		t.Errorf("commands\n got %q\nwant %q", got, want)
	}
	if string(p.mac.files["pc-tunnel.pub"]) != string(pub) || p.mac.inForce != examplePolicy || string(p.mac.files["bin/tidysafe"]) != "kit:bin/tidysafe" {
		t.Errorf("files on the Mac %v", p.mac.files)
	}
	if got := string(p.mac.asked); got != "PC1\n" {
		t.Errorf("name of this PC %q", got)
	}
	if p.mac.logins != 1 {
		t.Errorf("logins %d", p.mac.logins)
	}
	if tok, err := pcapp.LoadToken(fakeDPAPI{}, p.env.Files.Token()); err != nil || tok != p.token {
		t.Errorf("token %q %v", tok, err)
	}
	exe := p.env.exe()
	if p.sys.run != `"`+exe+`" run --logon` || !maps.Equal(p.sys.protocols, map[string]string{"tidysafe": `"` + exe + `" open --note`}) || len(p.sys.shortcuts) != 2 || p.sys.balloons != 1 {
		t.Errorf("integration: run %q protocols %q shortcuts %v balloons %d", p.sys.run, p.sys.protocols, p.sys.shortcuts, p.sys.balloons)
	}
	// Only the Start menu shortcut carries the app ID and the toast activator ID (C79).
	if want := []string{filepath.Join(p.sys.programs, pcapp.ShortcutName)}; !slices.Equal(p.sys.toastLnk, want) {
		t.Errorf("toast shortcuts %v, want %v", p.sys.toastLnk, want)
	}
	if !slices.Equal(p.sys.started, []string{exe + " open"}) {
		t.Errorf("started %v", p.sys.started)
	}
	if o := p.ui.overview[0]; o.Title != "Install TidySafe on the Mac" {
		t.Errorf("overview %+v", o)
	}
	if n := len(p.ui.log); p.ui.log[n-2] != "> windows" || p.ui.log[n-1] != "all done" {
		t.Errorf("steps %q", p.ui.log)
	}

	// A second run on a working PC, also from the folder it came from: one page, nothing changes.
	for _, self := range []string{exe, p.env.Self} {
		before, _ := os.ReadFile(p.env.Files.Config())
		p.env.Self, p.sys.running, p.sys.started, p.sys.quitAsked = self, true, nil, false
		r := p.setup(Options{}, scriptUI{})
		after, _ := os.ReadFile(p.env.Files.Config())
		if r.Title != "TidySafe is ready" || len(p.ui.results) != 1 || len(p.mac.log()) != 0 || !bytes.Equal(before, after) || p.sys.quitAsked || len(p.sys.started) != 0 {
			t.Errorf("second run: %+v, commands %v, quit %v, started %v", p.ui.results, p.mac.log(), p.sys.quitAsked, p.sys.started)
		}
	}
}

// The program is another one: Update closes the running app, replaces it and starts it again.
func TestSetupUpdatesProgram(t *testing.T) {
	p := ready(t)
	os.WriteFile(p.env.Self, []byte("newer exe"), 0o755)
	if p.setup(Options{}, scriptUI{choices: []int{-1}}); len(p.ui.results) != 0 || p.sys.quitAsked {
		t.Errorf("cancelled: %+v", p.ui.results)
	}
	r := p.setup(Options{}, scriptUI{choices: []int{1}})
	if b, _ := os.ReadFile(p.env.exe()); r.Kind != ResultDone || string(b) != "newer exe" || !p.sys.quitAsked || p.ui.choice[0].Title != "Update TidySafe on this PC" {
		t.Errorf("%+v, quit %v", r, p.sys.quitAsked)
	}
	if !slices.Equal(p.sys.started, []string{p.env.exe() + " run"}) { // Close, not Open
		t.Errorf("started %v", p.sys.started)
	}
	// It cannot be closed: nothing is replaced.
	os.WriteFile(p.env.Self, []byte("newest exe"), 0o755)
	p.sys.running, p.sys.stays = true, true
	r = p.setup(Options{}, scriptUI{choices: []int{1}})
	if b, _ := os.ReadFile(p.env.exe()); r.Title != "TidySafe is still open" || string(b) != "newer exe" {
		t.Errorf("%+v", r)
	}
	// Setup ends early after closing the app: the app starts again.
	p.sys.stays, p.sys.started = false, nil
	p.tunnel.ui = "127.0.0.1:1"
	r = p.setup(Options{}, scriptUI{choices: []int{1}})
	if r.Kind != ResultIncomplete || r.Again == "" || !slices.Equal(p.sys.started, []string{p.env.exe() + " run"}) {
		t.Errorf("%+v, started %v", r, p.sys.started)
	}
}

// installedOld is a PC with the program in the folder from before C138, running.
func installedOld(t *testing.T) (p *pc, old string) {
	t.Helper()
	p = ready(t)
	old = filepath.Join(p.env.OldProgramDir, pcapp.ExeName)
	os.MkdirAll(p.env.OldProgramDir, 0o755)
	if err := os.Rename(p.env.exe(), old); err != nil {
		t.Fatal(err)
	}
	os.Remove(p.env.ProgramDir)
	p.sys.run, p.sys.asked = `"`+old+`" run --logon`, 0
	return p, old
}

// The program moves to C:\Program Files\TidySafe (C138): Windows points to the new one, the old one goes.
func TestSetupMovesProgram(t *testing.T) {
	p, old := installedOld(t)
	// No to the question of Windows: nothing changed, and the old program runs again.
	p.sys.noAdmin = true
	r := p.setup(Options{}, scriptUI{choices: []int{1}})
	if r.Kind != ResultUnchanged || r.Again == "" || !exists(old) || exists(p.env.exe()) || !strings.Contains(p.sys.run, old) || !slices.Equal(p.sys.started, []string{old + " run"}) {
		t.Errorf("no permission: %+v, started %v, run %s", r, p.sys.started, p.sys.run)
	}
	// Stopped after the copy: the old program stays, because Windows still points to it.
	p.sys.noAdmin, p.sys.started = false, nil
	ui := p.tunnel.ui
	p.tunnel.ui = "127.0.0.1:1"
	if p.setup(Options{}, scriptUI{choices: []int{1}}); !exists(old) || !exists(p.env.exe()) {
		t.Error("setup did not end: the old program is gone or the new one is missing")
	}
	p.tunnel.ui = ui
	r = p.setup(Options{}, scriptUI{})
	if r.Kind != ResultDone || exists(p.env.OldProgramDir) || !exists(p.env.exe()) || p.sys.run != `"`+p.env.exe()+`" run --logon` || !strings.Contains(p.sys.protocols[pcapp.ProtocolOpen], p.env.exe()) {
		t.Errorf("%+v, run %s", r, p.sys.run)
	}
	// Nothing to replace: Windows does not ask.
	p.sys.asked = 0
	if p.setup(Options{}, scriptUI{}); p.sys.asked != 0 {
		t.Error("asked for the permission without need")
	}
}

// DeleteProgram moves a program that cannot be deleted, and leaves a folder that holds something else.
func TestDeleteProgram(t *testing.T) {
	dir, parking := filepath.Join(t.TempDir(), "TidySafe"), t.TempDir()
	exe := filepath.Join(dir, pcapp.ExeName)
	if _, err := DeleteProgram(dir, parking); err != nil {
		t.Errorf("nothing there: %v", err)
	}
	os.MkdirAll(filepath.Join(exe, "in use"), 0o755) // os.Remove fails, os.Rename works
	parked, err := DeleteProgram(dir, parking)
	if err != nil || filepath.Dir(parked) != parking || !exists(parked) || exists(dir) {
		t.Errorf("in use: %q %v", parked, err)
	}
	os.MkdirAll(dir, 0o755)
	os.WriteFile(exe, nil, 0o755)
	os.WriteFile(filepath.Join(dir, "other"), nil, 0o644)
	if parked, err := DeleteProgram(dir, parking); err != nil || parked != "" || exists(exe) || !exists(dir) {
		t.Errorf("%q %v", parked, err)
	}
}

// Without OpenSSH's files (C112): the pages Your Mac and Is this your Mac?
func TestSetupWithoutOpenSSH(t *testing.T) {
	p := newPC(t)
	os.RemoveAll(filepath.Join(p.home, ".ssh"))
	k, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(p.tunnel.hostKey))
	mine := map[string]string{"host": "10.10.10.10", "user": "admin"}

	for _, answer := range []int{0, -1} { // They differ, close button
		r := p.setup(Options{}, scriptUI{choices: []int{1, answer}, forms: []map[string]string{mine}})
		if answer == 0 && r.Title != "This PC does not connect to this Mac" || answer < 0 && len(p.ui.results) != 0 {
			t.Errorf("answer %d: %+v", answer, p.ui.results)
		}
		if exists(p.env.Files.Config()) || p.mac.logins != 0 || exists(p.env.Files.Key()) {
			t.Error("an unconfirmed host key was stored or used")
		}
	}
	c := p.ui.choice[len(p.ui.choice)-1]
	text := ""
	for _, b := range c.Blocks {
		text += b.Text + "\n"
	}
	if c.Title != "Is this your Mac?" || c.Primary != -1 || !strings.Contains(strings.ReplaceAll(text, " ", ""), ssh.FingerprintSHA256(k)) || !strings.Contains(text, fingerprintCmd) {
		t.Errorf("page %+v", c)
	}
	for _, f := range p.ui.form[0].Fields {
		for v, ok := range map[string]bool{"admin": true, "": false, "a b": false} {
			if got := f.Check(v) == ""; got != ok {
				t.Errorf("%s %q: %v", f.ID, v, got)
			}
		}
	}

	u := fresh()
	u.choices, u.forms = []int{1, 1}, []map[string]string{mine}
	if r := p.setup(Options{}, u); r.Kind != ResultDone {
		t.Fatalf("%+v", r)
	}
	if cfg, _ := pcapp.LoadConfig(p.env.Files.Config()); !sameKey(cfg.HostKey, p.tunnel.hostKey) || cfg.AdminUser != "admin" {
		t.Errorf("config %+v", cfg)
	}
	if exists(filepath.Join(p.home, ".ssh")) {
		t.Error("setup wrote OpenSSH's files")
	}
}

func TestSetupRefusalsAndStops(t *testing.T) {
	p := newPC(t)
	p.sys.elevated = true
	if r := p.setup(Options{}, scriptUI{}); !strings.Contains(r.Title, "administrator") {
		t.Errorf("elevated: %+v", r)
	}

	// Cancel on every page: nothing is integrated, and a key is stored only when the Mac gets it.
	for n, u := range []scriptUI{{}, {choices: []int{1}}, {choices: []int{1}, forms: []map[string]string{{}}}, {choices: []int{1}, forms: []map[string]string{{}}, passwords: []string{"pw"}},
		{choices: []int{1}, forms: []map[string]string{{}}, passwords: []string{"pw"}, edits: []func(EditPage) error{next}}} {
		p := newPC(t)
		p.setup(Options{}, u)
		if len(p.ui.results) != 0 || p.sys.run != "" || len(p.sys.started) != 0 || exists(p.env.Files.Token()) || exists(p.env.Files.Key()) != (n > 2) || exists(p.env.exe()) != (n > 0) {
			t.Errorf("cancelled on page %d: %+v", n, p.ui.results)
		}
	}

	// The installer refuses, then Try again completes it; the welcome page does not come back.
	p = newPC(t)
	good := p.mac.script
	n := 0
	p.mac.script = func(tm Terminal, nonce string) error {
		if n++; n == 1 {
			return play("hello\t1", "stop\tno\tHomebrew is missing on the Mac.")(tm, nonce)
		}
		return good(tm, nonce)
	}
	u := fresh()
	u.passwords, u.actions, u.edits = []string{"pw", "pw"}, []Action{ActionAgain, ActionOpen}, append(u.edits, next)
	if r := p.setup(Options{}, u); r.Kind != ResultDone || p.ui.results[0].Kind != ResultUnchanged || len(p.ui.choice) != 1 {
		t.Errorf("%+v", p.ui.results)
	}

	// No connection after the installation: the cause, and nothing after it runs.
	p = newPC(t)
	p.tunnel.ui = "127.0.0.1:1"
	if r := p.setup(Options{}, fresh()); r.Kind != ResultIncomplete || !strings.Contains(r.all(), "this PC cannot connect") || p.sys.run != "" {
		t.Errorf("connection test: %+v", r)
	}
	// No token on the Mac.
	p = newPC(t)
	p.mac.noToken = true
	if r := p.setup(Options{}, fresh()); r.Kind != ResultIncomplete || !strings.Contains(r.all(), "created no access") {
		t.Errorf("no token: %+v", r)
	}
	// The Mac does not answer the handshake of a new PC.
	p = newPC(t)
	os.RemoveAll(filepath.Join(p.home, ".ssh"))
	p.tunnel.scanErr = errors.New("i/o timeout")
	if r := p.setup(Options{}, scriptUI{choices: []int{1}, forms: []map[string]string{{"host": "10.10.10.10", "user": "admin"}}}); r.Title != "The Mac is not reachable" {
		t.Errorf("no answer: %+v", r)
	}
	// A damaged config.json is named.
	p = ready(t)
	os.WriteFile(p.env.Files.Config(), []byte("{"), 0o600)
	if r := p.setup(Options{}, scriptUI{}); !strings.Contains(r.all(), p.env.Files.Config()) {
		t.Errorf("config.json: %+v", r)
	}
}

func TestPlanChangesNothing(t *testing.T) {
	p := newPC(t)
	if err := Plan(p.env, Options{}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{p.env.exe(), p.env.Files.Config(), p.env.Files.Key()} {
		if exists(f) {
			t.Errorf("--plan created %s", f)
		}
	}
	if p.mac.logins != 0 || len(p.mac.log()) != 0 {
		t.Errorf("--plan logged in: %v", p.mac.log())
	}
	if out := p.out.String(); !strings.Contains(out, "would ask for its address") || !strings.Contains(out, "would make a new one") {
		t.Errorf("plan:\n%s", out)
	}
	p = ready(t)
	if err := Plan(p.env, Options{}); err != nil || !strings.Contains(p.out.String(), "is up to date") || !strings.Contains(p.out.String(), "would test the connection") {
		t.Errorf("plan of a working PC: %v\n%s", err, p.out.String())
	}
}

// Setup offers the update when the Mac runs another version (§20.3 step 6, C111, C134).
func TestSetupOffersUpdate(t *testing.T) {
	p := ready(t)
	p.macVersion, p.mac.version = "v-old", "v-old"
	r := p.setup(Options{}, scriptUI{passwords: []string{"pw"}, overviews: []error{nil}})
	if log := strings.Join(p.mac.log(), "\n"); r.Kind != ResultDone || !strings.Contains(log, "write bin/tidysafe") || !strings.Contains(log, "--settings in-force") || strings.Contains(log, "pc-wants-token") || strings.Contains(log, "pc-tunnel.pub") {
		t.Errorf("%+v\n%s", r, log)
	}
	// Cancelled at the password or in the overview: setup goes on and says so.
	for _, u := range []scriptUI{{}, {passwords: []string{"pw"}}} {
		p.mac.version = "v-old"
		if r := p.setup(Options{}, u); r.Kind != ResultNotes || !strings.Contains(r.all(), "Update the Mac…") || strings.Contains(strings.Join(p.mac.log(), "\n"), "--settings") != (len(u.passwords) > 0) {
			t.Errorf("declined: %+v %v", r, p.mac.log())
		}
	}
	// An app older than the Mac: nothing is offered, nothing is copied.
	const older, newer = "20261222T2023Z.d3f2b90", "v1.0.0+20261222T2101Z.fe5b3a4"
	p.env.Zone = time.FixedZone("CET", 3600)
	p.env.Version, p.macVersion, p.mac.version = older, newer, newer
	if r := p.setup(Options{}, scriptUI{}); !strings.Contains(r.all(), "This app is older than TidySafe on the Mac (1.0.0, 22 December 2026, 22:01)") || len(p.mac.log()) != 0 {
		t.Errorf("%+v %v", r, p.mac.log())
	}
}

// Only the files of the kit can be written, and only below ~/tidysafe-install (§20.3.1).
func TestWriteCmd(t *testing.T) {
	for _, bad := range []string{"../x.sh", "a b.yaml", "x.sh; rm -rf ~", "bin/other", "/etc/x.conf", "policy.yaml.tmp", ""} {
		if _, err := writeCmd(bad); err == nil {
			t.Errorf("%q allowed", bad)
		}
	}
	c, err := writeCmd("install.sh")
	if err != nil || c != "umask 077 && /bin/mkdir -p tidysafe-install/bin && /bin/chmod 700 tidysafe-install && /bin/cat > tidysafe-install/install.sh.tmp && /bin/chmod 700 tidysafe-install/install.sh.tmp && /bin/mv -f tidysafe-install/install.sh.tmp tidysafe-install/install.sh" {
		t.Errorf("%s %v", c, err)
	}
	if v := parseVersion("tidysafe v1.2.3 (commit abc, go1.27)\n"); v != "v1.2.3" {
		t.Error(v)
	}
	if got := installerCmd("", ""); got != "/usr/bin/sudo -k -S -p '[tidysafe-sudo]' /bin/bash tidysafe-install/install.sh" {
		t.Error(got)
	}
	d := sshConfigHost(filepath.Join(t.TempDir(), "none"), "tidysafe-admin")
	if d != (sshDefaults{}) {
		t.Error("a missing file has defaults")
	}
}

func TestUninstall(t *testing.T) {
	yes, no := map[string]string{"data": "yes"}, map[string]string{"data": ""}
	uninstall := func(p *pc, remove bool, u scriptUI) ResultPage {
		t.Helper()
		p.script(u)
		if err := Uninstall(context.Background(), p.env, remove); err != nil {
			t.Fatal(err)
		}
		if len(p.ui.results) == 0 {
			return ResultPage{}
		}
		return p.ui.results[len(p.ui.results)-1]
	}
	p := ready(t)
	pcapp.AppendAnchor(p.env.Files.Anchors(), time.Now(), wire.Anchor{Seq: 9, Hash: strings.Repeat("c", 64)})
	os.MkdirAll(filepath.Join(p.env.Files.Dir, "Chrome", "Default"), 0o755)
	os.MkdirAll(filepath.Join(p.env.Files.Dir, "Edge", "Default"), 0o755)

	if uninstall(p, false, scriptUI{}); !exists(p.env.exe()) || p.sys.quitAsked {
		t.Error("Cancel removed something")
	}
	if f := p.ui.form[0]; f.Fields[0].Value != "" || !f.Careful {
		t.Errorf("page %+v", f)
	}
	p.sys.stays = true
	if r := uninstall(p, false, scriptUI{forms: []map[string]string{no}}); r.Kind != ResultIncomplete || !exists(p.env.exe()) {
		t.Errorf("the app stays open: %+v", r)
	}
	p.sys.stays, p.sys.noAdmin = false, true
	if r := uninstall(p, false, scriptUI{forms: []map[string]string{no}}); r.Kind != ResultIncomplete || !exists(p.env.exe()) || p.sys.run == "" {
		t.Errorf("no permission: %+v", r)
	}
	p.sys.noAdmin = false
	os.MkdirAll(p.env.OldProgramDir, 0o755)
	os.WriteFile(filepath.Join(p.env.OldProgramDir, pcapp.ExeName), nil, 0o755)
	r := uninstall(p, false, scriptUI{forms: []map[string]string{no}})
	if r.Kind != ResultDone || !strings.Contains(r.all(), "Part E") {
		t.Errorf("%+v", r)
	}
	if exists(p.env.exe()) || exists(p.env.ProgramDir) || exists(p.env.OldProgramDir) || p.sys.run != "" || len(p.sys.protocols) != 0 || exists(filepath.Join(p.sys.desktop, "TidySafe.lnk")) {
		t.Error("uninstall left program, folder, Run entry, protocol or shortcut")
	}
	if p.sys.cleared != 1 {
		t.Errorf("notifications cleared %d times", p.sys.cleared)
	}
	if !exists(p.env.Files.Key()) {
		t.Error("data removed without the check mark")
	}
	if r := uninstall(p, true, scriptUI{forms: []map[string]string{yes}}); r.Kind != ResultDone || p.ui.form[0].Fields[0].Value != "yes" {
		t.Errorf("%+v", r)
	}
	entries, _ := os.ReadDir(p.env.Files.Dir)
	if len(entries) != 1 || entries[0].Name() != "anchors.log" {
		t.Errorf("left %v, want only anchors.log", entries)
	}
}

func TestFindHostKey(t *testing.T) {
	ed := hostKeyLine(t)
	rsa := "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQC4"
	cases := []struct {
		kh, host string
		port     int
		want     string
	}{
		{"10.10.10.10 " + ed, "10.10.10.10", 22, ed},
		{"[10.10.10.10]:2222 " + ed + "\n10.10.10.10 " + hostKeyLine(t), "10.10.10.10", 2222, ed},
		{"# comment\n\nmac,10.10.10.10 " + ed + " root@mac", "10.10.10.10", 22, ed},
		{"10.10.10.10 " + rsa, "10.10.10.10", 22, ""},
		{"@revoked 10.10.10.10 " + ed, "10.10.10.10", 22, ""},
		{"10.10.10.1 " + ed, "10.10.10.10", 22, ""},
	}
	for i, c := range cases {
		got, err := FindHostKey([]byte(c.kh), c.host, c.port)
		if (c.want == "" && err == nil) || (c.want != "" && (err != nil || !sameKey(got, c.want))) {
			t.Errorf("case %d: %q %v", i, got, err)
		}
	}
}

// --new-key and --new-token: handed over again; the other one stays. Cancel leaves the old ones.
func TestSetupNewKeyAndToken(t *testing.T) {
	p := ready(t)
	first, _ := pcapp.LoadKey(fakeDPAPI{}, p.env.Files.Key())
	p.setup(Options{NewKey: true, NewToken: true}, scriptUI{})
	if k, _ := pcapp.LoadKey(fakeDPAPI{}, p.env.Files.Key()); !k.Equal(first) || !exists(p.env.Files.Token()) {
		t.Error("cancelled: key or token are gone")
	}
	r := p.setup(Options{NewKey: true}, scriptUI{passwords: []string{"pw"}, overviews: []error{nil}})
	second, _ := pcapp.LoadKey(fakeDPAPI{}, p.env.Files.Key())
	log := strings.Join(p.mac.log(), "\n")
	if r.Kind != ResultDone || second.Equal(first) || !strings.Contains(log, "write pc-tunnel.pub") || strings.Contains(log, "pc-wants-token") || !p.sys.quitAsked {
		t.Errorf("--new-key: %+v, same key %v, commands:\n%s", r, second.Equal(first), log)
	}
	r = p.setup(Options{NewToken: true}, scriptUI{passwords: []string{"pw"}, overviews: []error{nil}})
	if log := strings.Join(p.mac.log(), "\n"); r.Kind != ResultDone || strings.Contains(log, "pc-tunnel.pub") || !strings.Contains(log, "write pc-wants-token") {
		t.Errorf("--new-token: %+v\n%s", r, log)
	}
	// The Mac does not know the token any more: a new one is fetched without an option.
	pcapp.SaveToken(fakeDPAPI{}, p.env.Files.Token(), "ts_"+strings.Repeat("Z", 30))
	r = p.setup(Options{}, scriptUI{passwords: []string{"pw"}, overviews: []error{nil}})
	if tok, _ := pcapp.LoadToken(fakeDPAPI{}, p.env.Files.Token()); r.Kind != ResultDone || tok != p.token {
		t.Errorf("rejected token: %+v", r)
	}
	// A key Windows cannot decrypt any more: a new one after a question.
	os.WriteFile(p.env.Files.Key(), []byte("damaged"), 0o600)
	r = p.setup(Options{}, scriptUI{choices: []int{1}, passwords: []string{"pw"}, overviews: []error{nil}})
	if _, err := pcapp.LoadKey(fakeDPAPI{}, p.env.Files.Key()); err != nil || r.Kind != ResultDone || p.ui.choice[0].Title != "The key of this PC cannot be read" {
		t.Errorf("damaged key: %+v %v", r, err)
	}
}

// The Mac was reinstalled: setup shows both fingerprints and trusts the new key in config.json and
// known_hosts only after the user said that both are the same (§20.3 step 3, C81).
func TestSetupChangedHostKey(t *testing.T) {
	p := ready(t)
	old := p.tunnel.hostKey
	p.tunnel.mu.Lock()
	p.tunnel.hostKey = hostKeyLine(t) // the reinstalled Mac
	p.tunnel.mu.Unlock()
	khPath := filepath.Join(p.home, ".ssh", "known_hosts")
	before, _ := os.ReadFile(khPath)

	for _, answer := range []int{0, -1} {
		r := p.setup(Options{}, scriptUI{choices: []int{answer}})
		if answer == 0 && !strings.Contains(r.all(), "stays blocked") {
			t.Errorf("answer %d: %+v", answer, r)
		}
		c, text := p.ui.choice[0], ""
		for _, b := range c.Blocks {
			text += b.Text + "\n"
		}
		oldKey, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(old))
		newKey, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(p.tunnel.hostKey))
		if !strings.Contains(c.Title, "identity has changed") || c.Blocks[0].Kind != BlockWarning || !strings.Contains(text, groups(oldKey)) || !strings.Contains(text, groups(newKey)) || !strings.Contains(text, fingerprintCmd) {
			t.Errorf("page %+v", c)
		}
		if cfg, _ := pcapp.LoadConfig(p.env.Files.Config()); !sameKey(cfg.HostKey, old) {
			t.Errorf("answer %d: config.json changed", answer)
		}
		if b, _ := os.ReadFile(khPath); string(b) != string(before) {
			t.Errorf("answer %d: known_hosts changed", answer)
		}
	}
	if r := p.setup(Options{}, scriptUI{choices: []int{1}}); r.Kind != ResultDone || !p.sys.quitAsked {
		t.Fatalf("yes: %+v, the running app still has the old key: %v", r, !p.sys.quitAsked)
	}
	if cfg, _ := pcapp.LoadConfig(p.env.Files.Config()); !sameKey(cfg.HostKey, p.tunnel.hostKey) {
		t.Error("config.json does not hold the new key")
	}
	b, _ := os.ReadFile(khPath)
	if got, err := FindHostKey(b, "10.10.10.10", 22); err != nil || !sameKey(got, p.tunnel.hostKey) {
		t.Errorf("known_hosts: %v", err)
	}
	if !strings.Contains(string(b), "other.example.org ") || strings.Count(string(b), "\n") != 2 {
		t.Errorf("known_hosts must keep the other host and hold one line for the Mac:\n%s", b)
	}
	// The next run asks nothing; also when the Mac does not answer the handshake.
	p.setup(Options{}, scriptUI{})
	p.tunnel.mu.Lock()
	p.tunnel.scanErr = errors.New("i/o timeout")
	p.tunnel.mu.Unlock()
	if p.setup(Options{}, scriptUI{}); len(p.ui.choice) != 0 {
		t.Errorf("asked %+v", p.ui.choice)
	}
}

// The settings of a first installation: checked before the installer, and what was typed is installed.
func TestSetupFirstSettings(t *testing.T) {
	p := newPC(t)
	u := fresh()
	u.edits = []func(EditPage) error{func(e EditPage) error {
		ctx := context.Background()
		if e.Content != examplePolicy || e.Button != "Next" || e.Load != nil {
			t.Errorf("page %+v", e)
		}
		if a := e.Save(ctx, strings.Replace(e.Content, "dry_run", "dryrun", 1)); a.Done || len(a.Problems) != 1 {
			t.Errorf("typing error: %+v", a)
		}
		p.mac.mu.Lock()
		p.mac.drop = 1 // the connection is lost meanwhile: sign in again
		p.mac.mu.Unlock()
		if a := e.Check(ctx, e.Content); !a.Good {
			t.Errorf("check: %+v", a)
		}
		if a := e.Save(ctx, e.Content+"# mine\n"); !a.Done {
			t.Errorf("save: %+v", a)
		}
		return nil
	}}
	u.passwords = []string{"pw", "pw"}
	if r := p.setup(Options{}, u); r.Kind != ResultDone || p.mac.inForce != examplePolicy+"# mine\n" || p.mac.logins != 2 {
		t.Errorf("%+v, in force %q, %d logins", r, p.mac.inForce, p.mac.logins)
	}
}
