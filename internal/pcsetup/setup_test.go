package pcsetup

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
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
	elevated  bool
	running   bool
	quitAsked bool
	run       string
	protocols map[string]string
	shortcuts []string
	toastLnk  []string // shortcuts written with the app ID
	balloons  int
	cleared   int
	noChrome  bool
	started   []string
	desktop   string
	programs  string
}

func (s *fakeSys) Elevated() bool              { return s.elevated }
func (s *fakeSys) Protector() pcapp.Protector  { return fakeDPAPI{} }
func (s *fakeSys) InstanceRunning() bool       { return s.running }
func (s *fakeSys) AskQuit() bool               { s.quitAsked = true; s.running = false; return true }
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
func (s *fakeSys) TestNotify() (string, error)     { s.balloons++; return "toast", nil }
func (s *fakeSys) ClearNotifications() error       { s.cleared++; return nil }
func (s *fakeSys) ChromeInstalled() bool           { return !s.noChrome }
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
	mu          sync.Mutex
	calls       []string
	files       map[string][]byte // ~/tidysafe-install
	version     string            // installed TidySafe, "" if none
	token       string            // left by the installer in ~/tidysafe-install/api-token
	authorize   func()            // the installer adds the key
	installerOK bool
	password    string
	logins      int
	inForce     []byte // /usr/local/etc/tidysafe/policy.yaml, nil if not installed
	rules       string // rules.yaml in force; put answers rulesPut
	rulesPut    func(in rulesFile) (string, error)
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

func (m *fakeMac) Output(_ context.Context, cmd string, stdin []byte) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case cmd == macVersionCmd:
		m.calls = append(m.calls, "version")
		if m.version == "" {
			return nil, errors.New("exit status 127")
		}
		return []byte("tidysafe " + m.version + " (commit abc, go1.27)\n"), nil
	case strings.HasPrefix(cmd, "/bin/test -e "+kit+"/"):
		name := strings.TrimPrefix(cmd, "/bin/test -e "+kit+"/")
		m.calls = append(m.calls, "test "+name)
		if _, ok := m.files[name]; !ok {
			return nil, errors.New("exit status 1")
		}
		return nil, nil
	case strings.HasPrefix(cmd, "umask 077 && "):
		f := strings.Fields(cmd)
		name := strings.TrimPrefix(f[len(f)-1], kit+"/")
		if want, _ := writeCmd(name); want != cmd {
			return nil, fmt.Errorf("unexpected write: %s", cmd)
		}
		m.calls = append(m.calls, "write "+name)
		m.files[name] = slices.Clone(stdin)
		return nil, nil
	case cmd == macPolicyHereCmd:
		m.calls = append(m.calls, "cat policy.yaml")
		return slices.Clone(m.files["policy.yaml"]), nil
	case cmd == macPolicyCmd:
		m.calls = append(m.calls, "cat policy in force")
		if m.inForce == nil {
			return nil, errors.New("exit status 1")
		}
		return slices.Clone(m.inForce), nil
	case cmd == macRulesGetCmd:
		m.calls = append(m.calls, "rules get")
		if m.rules == "" {
			return nil, errors.New("Process exited with status 2: usage: tidysafe rules check [--policy PATH] [FILE]")
		}
		return json.Marshal(rulesFile{Text: m.rules, Version: "v1", NextID: "r-0008"})
	case cmd == macRulesPutCmd:
		m.calls = append(m.calls, "rules put")
		var in rulesFile
		if err := json.Unmarshal(stdin, &in); err != nil {
			return nil, err
		}
		s, err := m.rulesPut(in)
		return []byte(s), err
	case cmd == "/bin/cat "+kitToken:
		m.calls = append(m.calls, "cat token")
		return []byte(m.token + "\n"), nil
	case cmd == "/bin/rm -f "+kitToken:
		m.calls = append(m.calls, "rm token")
		m.token = ""
		return nil, nil
	}
	return nil, fmt.Errorf("unexpected: %s", cmd)
}

func (m *fakeMac) Interactive(_ context.Context, cmd string, pw []byte, con Console) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, "[tty] "+cmd)
	if string(pw) != m.password || !m.installerOK {
		return errors.New("exit status 1")
	}
	if _, ok := m.files["pc-tunnel.pub"]; ok && m.authorize != nil {
		m.authorize()
	}
	if _, ok := m.files["pc-wants-token"]; ok {
		m.token = "ts_" + strings.Repeat("Q", 30)
		delete(m.files, "pc-wants-token")
	}
	m.version = "v-test"
	if b, ok := m.files["policy.yaml"]; ok && strings.Contains(cmd, "--settings new") || m.inForce == nil {
		m.inForce = slices.Clone(b)
	}
	return nil
}

func (m *fakeMac) log() []string { m.mu.Lock(); defer m.mu.Unlock(); return slices.Clone(m.calls) }

// fakeEditor stands for Notepad: edit changes the file as the user would.
type fakeEditor struct {
	opened []string
	edit   func(path string)
}

func (f *fakeEditor) Open(path string) error {
	f.opened = append(f.opened, path)
	if f.edit != nil {
		f.edit(path)
	}
	return nil
}

// fakeKit is the Mac kit of a build.
type fakeKit struct{}

func (fakeKit) Read(src string) ([]byte, error) { return []byte("kit:" + src), nil }

type fakeConsole struct {
	bytes.Buffer
	answers []string
}

func (c *fakeConsole) next() (string, error) {
	if len(c.answers) == 0 {
		return "", errors.New("no more input")
	}
	a := c.answers[0]
	c.answers = c.answers[1:]
	return a, nil
}
func (c *fakeConsole) ReadLine() (string, error)     { return c.next() }
func (c *fakeConsole) ReadPassword() (string, error) { return c.next() }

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
	sys        *fakeSys
	mac        *fakeMac
	editor     *fakeEditor
	con        *fakeConsole
	tunnel     *fakeTunnel
	home       string
	dist       string
	token      string // the token the fake daemon accepts
	macVersion string // the version the fake daemon reports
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
		switch r.URL.Path {
		case "/anchor":
			json.NewEncoder(w).Encode(pcapp.Anchor{Seq: 1046, Hash: strings.Repeat("a", 64)})
		case "/api/summary":
			if r.Header.Get("Authorization") != "Bearer "+p.token {
				w.WriteHeader(401)
				return
			}
			json.NewEncoder(w).Encode(pcapp.Summary{V: 1, Tail: 1046, Version: p.macVersion})
		}
	}))
	t.Cleanup(daemon.Close)
	p.tunnel = &fakeTunnel{authorized: map[string]bool{}, hostKey: hk, ui: daemon.Listener.Addr().String()}
	p.sys = &fakeSys{desktop: filepath.Join(home, "Desktop"), programs: filepath.Join(home, "Programs")}
	p.mac = &fakeMac{installerOK: true, password: "pw", files: map[string][]byte{}}
	p.con = &fakeConsole{}
	p.editor = &fakeEditor{}
	files := pcapp.Files{Dir: filepath.Join(local, "TidySafe")}
	p.mac.authorize = func() {
		b, _ := os.ReadFile(files.PubKey())
		p.tunnel.authorize(strings.TrimSpace(string(b)))
	}
	p.env = &Env{Files: files, ProgramDir: filepath.Join(local, "Programs", "TidySafe"), Self: self, Home: home,
		Computer: "PC1", Version: "v-test", Sys: p.sys, Con: p.con, Login: p.mac.login, Kit: fakeKit{}, Editor: p.editor, Dial: p.tunnel.dial, Scan: p.tunnel.scan, QuitTimeout: time.Millisecond}
	return p
}

func (p *pc) setup(o Options, answers ...string) error {
	p.con.answers = answers
	return Setup(context.Background(), p.env, o)
}

// fresh are the answers of a first setup on a PC set up with setup-ssh.ps1: address and admin name
// from ~/.ssh/config (Enter), the Mac password, Enter after Notepad showed the new policy.yaml, then
// the installer question.
func fresh(installer string) []string { return []string{"", "", "pw", "", installer} }

func TestSetupFreshPC(t *testing.T) {
	p := newPC(t)
	p.sys.running = true // an older version runs and is asked to quit
	if err := p.setup(Options{}, fresh("yes")...); err != nil {
		t.Fatalf("%v\n%s", err, p.con.String())
	}
	if !p.sys.quitAsked {
		t.Error("the running instance was not asked to quit")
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
	want := []string{"write pc-tunnel.pub", "write pc-wants-token", "version", "test install.sh",
		"write bin/tidysafe", "write install.sh", "write uninstall.sh", "write golive-check.sh", "write tidysafe.plist", "write tidysafe-ingest.plist",
		"write tidysafe-pf.plist", "write tidysafe-llm.plist", "write tidysafe.anchor", "write tidysafe-sshd.conf", "test policy.yaml", "write policy.yaml", "test rules.yaml", "write rules.yaml", "cat policy.yaml",
		"[tty] /usr/bin/sudo -k -S -p '[tidysafe-sudo]' /bin/bash tidysafe-install/install.sh --settings in-force", "cat token", "rm token"}
	if got := p.mac.log(); !slices.Equal(got, want) {
		t.Errorf("commands\n got %q\nwant %q", got, want)
	}
	if string(p.mac.files["pc-tunnel.pub"]) != string(pub) || string(p.mac.files["policy.yaml"]) != "kit:policy.example.yaml" || string(p.mac.files["bin/tidysafe"]) != "kit:bin/tidysafe" {
		t.Errorf("files on the Mac %v", p.mac.files)
	}
	if p.mac.logins != 1 || !strings.Contains(p.con.String(), "Mac password for admin: ") {
		t.Errorf("logins %d", p.mac.logins)
	}
	if tok, err := pcapp.LoadToken(fakeDPAPI{}, p.env.Files.Token()); err != nil || tok != p.token {
		t.Errorf("token %q %v", tok, err)
	}
	exe := p.env.exe()
	if p.sys.run != `"`+exe+`" run --logon` || !maps.Equal(p.sys.protocols, map[string]string{"tidysafe": `"` + exe + `" open`, "tidysafe-edit-rules": `"` + exe + `" edit-rules`, "tidysafe-edit-settings": `"` + exe + `" edit-settings`}) || len(p.sys.shortcuts) != 2 || p.sys.balloons != 1 {
		t.Errorf("integration: run %q protocols %q shortcuts %v balloons %d", p.sys.run, p.sys.protocols, p.sys.shortcuts, p.sys.balloons)
	}
	// Only the Start menu shortcut carries the app ID and the toast activator ID (C79).
	if want := []string{filepath.Join(p.sys.programs, pcapp.ShortcutName)}; !slices.Equal(p.sys.toastLnk, want) {
		t.Errorf("toast shortcuts %v, want %v", p.sys.toastLnk, want)
	}
	if !slices.Equal(p.sys.started, []string{exe + " open"}) {
		t.Errorf("started %v", p.sys.started)
	}
	if !strings.Contains(p.con.String(), "Connection OK (seq 1046)") {
		t.Errorf("output:\n%s", p.con.String())
	}

	// A second run from the install folder changes nothing and logs in nowhere.
	before, _ := os.ReadFile(p.env.Files.Config())
	p.mac.calls, p.mac.logins = nil, 0
	p.env.Self = exe
	if err := p.setup(Options{}); err != nil {
		t.Fatalf("second run: %v\n%s", err, p.con.String())
	}
	after, _ := os.ReadFile(p.env.Files.Config())
	if len(p.mac.log()) != 0 || p.mac.logins != 0 || !bytes.Equal(before, after) {
		t.Errorf("second run: commands %v, config changed %v", p.mac.log(), !bytes.Equal(before, after))
	}

	// --new-token asks the Mac for a new one; the kit is there in this version.
	p.mac.calls = nil
	p.token = "ts_" + strings.Repeat("Q", 30)
	if err := p.setup(Options{NewToken: true}, "pw", "yes"); err != nil {
		t.Fatalf("--new-token: %v\n%s", err, p.con.String())
	}
	if got := strings.Join(p.mac.log(), "\n"); strings.Contains(got, "pc-tunnel.pub") || !strings.Contains(got, "write pc-wants-token") || strings.Contains(got, "write bin/tidysafe") {
		t.Errorf("--new-token commands %v", p.mac.log())
	}
}

// A PC without OpenSSH (C112): setup asks for address and admin name and pins the host key only
// after the user compared its fingerprint.
func TestSetupWithoutOpenSSH(t *testing.T) {
	p := newPC(t)
	os.RemoveAll(filepath.Join(p.home, ".ssh"))
	k, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(p.tunnel.hostKey))

	if err := p.setup(Options{}, "10.10.10.10", "Admin", "admin", "no"); err == nil || !strings.Contains(err.Error(), "not confirmed") {
		t.Fatalf("not confirmed: %v\n%s", err, p.con.String())
	}
	out := p.con.String()
	for _, want := range []string{"Address of the Mac (its IP address or name): ", "Short name of your admin user on the Mac (Terminal: whoami): ",
		"That is not valid.", ssh.FingerprintSHA256(k), "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub", "Does the Mac show the same? Type yes:"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if exists(p.env.Files.Config()) || p.mac.logins != 0 {
		t.Error("an unconfirmed host key was stored or used")
	}
	p.con.Reset()
	if err := p.setup(Options{}, "10.10.10.10", "admin", "yes", "pw", "", "yes"); err != nil {
		t.Fatalf("%v\n%s", err, p.con.String())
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
	if err := p.setup(Options{}); err == nil || !strings.Contains(err.Error(), "not as administrator") {
		t.Errorf("elevated: %v", err)
	}

	p = newPC(t)
	if err := p.setup(Options{}, fresh("no")...); !errors.Is(err, ErrStopped) || !strings.Contains(p.con.String(), "Update the Mac…") {
		t.Errorf("installer declined: %v\n%s", err, p.con.String())
	}
	if len(p.sys.started) != 0 || p.sys.run != "" {
		t.Error("steps after the hand-over ran")
	}
	// The next run continues: the key is accepted after the installer ran.
	if err := p.setup(Options{}, "pw", "yes"); err != nil {
		t.Fatalf("continue: %v\n%s", err, p.con.String())
	}

	// The pinned host key differs from the one the Mac presents: replaced only after confirmation.
	cfg, _ := pcapp.LoadConfig(p.env.Files.Config())
	cfg.HostKey = hostKeyLine(t)
	pcapp.SaveConfig(p.env.Files.Config(), cfg)
	if err := p.setup(Options{}, "no"); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Errorf("host key not confirmed: %v", err)
	}
	if err := p.setup(Options{}, "yes"); err != nil {
		t.Errorf("host key confirmed: %v\n%s", err, p.con.String())
	}

	// Three wrong passwords end the run.
	p = newPC(t)
	if err := p.setup(Options{}, "", "", "a", "b", "c"); err == nil || !errors.Is(err, ErrWrongPassword) || p.mac.logins != 3 {
		t.Errorf("wrong passwords: %v, %d logins", err, p.mac.logins)
	}

	// The daemon does not run: the connection test names the cause and nothing after it runs.
	p = newPC(t)
	p.tunnel.ui = "127.0.0.1:1"
	if err := p.setup(Options{}, fresh("yes")...); err == nil || !strings.Contains(p.con.String(), "not reachable") && !strings.Contains(p.con.String(), "UI port") {
		t.Errorf("connection test: %v\n%s", err, p.con.String())
	}
	if p.sys.run != "" {
		t.Error("integration ran after a failed connection test")
	}

	// The installer fails: setup says so and stops.
	p = newPC(t)
	p.mac.installerOK = false
	if err := p.setup(Options{}, fresh("yes")...); err == nil || !strings.Contains(err.Error(), "installer") {
		t.Errorf("installer failed: %v", err)
	}
}

func TestSetupPlanChangesNothing(t *testing.T) {
	p := newPC(t)
	if err := p.setup(Options{Plan: true}); err != nil {
		t.Fatalf("%v\n%s", err, p.con.String())
	}
	for _, f := range []string{p.env.exe(), p.env.Files.Config(), p.env.Files.Key()} {
		if exists(f) {
			t.Errorf("--plan created %s", f)
		}
	}
	if p.mac.logins != 0 || len(p.mac.log()) != 0 {
		t.Errorf("--plan logged in: %v", p.mac.log())
	}
	if out := p.con.String(); !strings.Contains(out, "would ask for the Mac's address") || !strings.Contains(out, "would make a new key") || !strings.Contains(out, "would start") {
		t.Errorf("plan:\n%s", out)
	}
}

// Setup offers the update when the Mac runs another version (§20.3 step 6, C111).
func TestSetupOffersUpdate(t *testing.T) {
	p := newPC(t)
	if err := p.setup(Options{}, fresh("yes")...); err != nil {
		t.Fatal(err)
	}
	p.macVersion, p.mac.version = "v-old", "v-old"
	p.mac.calls = nil
	p.con.Reset()
	if err := p.setup(Options{}, "pw", "yes"); err != nil {
		t.Fatalf("%v\n%s", err, p.con.String())
	}
	if out := p.con.String(); !strings.Contains(out, "The Mac has another version of TidySafe than this app.") || !strings.Contains(out, "Install the version of this app now? Type yes:") {
		t.Errorf("output:\n%s", out)
	}
	if log := strings.Join(p.mac.log(), "\n"); !strings.Contains(log, "write bin/tidysafe") || !strings.Contains(log, "--settings in-force") {
		t.Errorf("commands:\n%s", log)
	}
	// Declined: setup goes on and ends well; nothing is copied.
	p.mac.version, p.mac.calls = "v-old", nil
	if err := p.setup(Options{}, "pw", "no"); err != nil || strings.Contains(strings.Join(p.mac.log(), "\n"), "write") {
		t.Errorf("declined: %v %v", err, p.mac.log())
	}
}

// Versions are shown as dates, and an app older than the Mac says so (§20.3.1, C134).
func TestVersionTexts(t *testing.T) {
	const older, newer = "20261222T2023Z.d3f2b90", "v1.0.0+20261222T2101Z.fe5b3a4"
	p := newPC(t)
	p.env.Zone = time.FixedZone("CET", 3600)
	p.env.Version, p.macVersion, p.mac.version = older, older, older
	if err := p.setup(Options{}, fresh("yes")...); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ app, mac, want, question string }{
		{newer, older, "There is an update for TidySafe on the Mac.\n   on the Mac:  22 December 2026, 21:23\n   this app:    1.0.0, 22 December 2026, 22:01\n", "Install the update now? Type yes:"},
		{newer, "d3f2b90", "on the Mac:  an earlier version\n", "Install the update now? Type yes:"},
		{older, older, "The Mac is up to date: 22 December 2026, 21:23.", "Install it again now? Type yes:"},
		{older, newer, "WARNING: this app is older than TidySafe on the Mac.", "Install the older version anyway? Type yes:"},
		{older, "", "TidySafe is not installed on the Mac yet. This app installs the version of 22 December 2026, 21:23.", "Install TidySafe on the Mac now? Type yes:"},
	} {
		p.env.Version, p.mac.version = c.app, c.mac
		p.mac.calls = nil
		p.con.Reset()
		p.con.answers = []string{"pw", "no"}
		err := MacUpdate(context.Background(), p.env)
		if out := p.con.String(); !errors.Is(err, ErrStopped) || !strings.Contains(out, c.want) || !strings.Contains(out, c.question) || strings.Contains(out, "fe5b3a4") || strings.Contains(out, "d3f2b90") {
			t.Errorf("app %s, Mac %q: %v\n%s", c.app, c.mac, err, out)
		}
	}
	// Setup with an app older than the Mac: no update is offered, nothing is copied.
	p.env.Version, p.macVersion, p.mac.version = older, newer, newer
	p.mac.calls = nil
	p.con.Reset()
	err := p.setup(Options{})
	if out := p.con.String(); err != nil || !strings.Contains(out, "this app is older than TidySafe on the Mac (1.0.0, 22 December 2026, 22:01)") || strings.Contains(strings.Join(p.mac.log(), "\n"), "write") {
		t.Errorf("%v\n%s", err, out)
	}
}

// Update the Mac… (§20.3.1): the kit and the installer; the user's settings stay.
func TestMacUpdate(t *testing.T) {
	p := newPC(t)
	if err := p.setup(Options{}, fresh("yes")...); err != nil {
		t.Fatal(err)
	}
	p.mac.files["policy.yaml"] = []byte("mine")
	p.mac.calls = nil
	p.con.Reset()
	p.con.answers = []string{"pw", "no"}
	if err := MacUpdate(context.Background(), p.env); !errors.Is(err, ErrStopped) || strings.Contains(strings.Join(p.mac.log(), "\n"), "write") {
		t.Errorf("declined: %v %v", err, p.mac.log())
	}
	if !strings.Contains(p.con.String(), "The Mac is up to date: v-test. Installing it again repairs it.") {
		t.Errorf("output:\n%s", p.con.String())
	}
	p.con.answers = []string{"pw", "yes"}
	if err := MacUpdate(context.Background(), p.env); err != nil {
		t.Fatalf("%v\n%s", err, p.con.String())
	}
	if string(p.mac.files["policy.yaml"]) != "mine" || !slices.Contains(p.mac.log(), "[tty] "+installerCmd("in-force")) {
		t.Errorf("update: %v %q", p.mac.log(), p.mac.files["policy.yaml"])
	}
	// Without a kit (a development build): it says so before it writes anything.
	p.env.Kit, p.mac.calls = embeddedKit{}, nil
	p.con.answers = []string{"pw", "yes"}
	if err := MacUpdate(context.Background(), p.env); !errors.Is(err, ErrNoKit) || strings.Contains(strings.Join(p.mac.log(), "\n"), "write") {
		t.Errorf("no kit: %v %v", err, p.mac.log())
	}
	// No admin_user: run setup.
	cfg, _ := pcapp.LoadConfig(p.env.Files.Config())
	cfg.AdminUser = ""
	pcapp.SaveConfig(p.env.Files.Config(), cfg)
	if err := MacUpdate(context.Background(), p.env); err == nil || !strings.Contains(err.Error(), "run setup") {
		t.Errorf("no admin_user: %v", err)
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
	if got := installerCmd(""); got != "/usr/bin/sudo -k -S -p '[tidysafe-sudo]' /bin/bash tidysafe-install/install.sh" {
		t.Error(got)
	}
	d := sshConfigHost(filepath.Join(t.TempDir(), "none"), "tidysafe-admin")
	if d != (sshDefaults{}) {
		t.Error("a missing file has defaults")
	}
}

func TestUninstall(t *testing.T) {
	p := newPC(t)
	if err := p.setup(Options{}, fresh("yes")...); err != nil {
		t.Fatal(err)
	}
	pcapp.AppendAnchor(p.env.Files.Anchors(), time.Now(), pcapp.Anchor{Seq: 9, Hash: strings.Repeat("c", 64)})
	os.MkdirAll(filepath.Join(p.env.Files.Dir, "Edge", "Default"), 0o755)
	if err := Uninstall(p.env, false); err != nil {
		t.Fatal(err)
	}
	if exists(p.env.exe()) || exists(p.env.ProgramDir) || p.sys.run != "" || len(p.sys.protocols) != 0 || exists(filepath.Join(p.sys.desktop, "TidySafe.lnk")) {
		t.Error("uninstall left program, folder, Run entry, protocol or shortcut")
	}
	if p.sys.cleared != 1 {
		t.Errorf("notifications cleared %d times", p.sys.cleared)
	}
	if !exists(p.env.Files.Key()) {
		t.Error("data removed without --remove-data")
	}
	if err := Uninstall(p.env, true); err != nil {
		t.Fatal(err)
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

func TestSetupNewKey(t *testing.T) {
	p := newPC(t)
	if err := p.setup(Options{}, fresh("yes")...); err != nil {
		t.Fatalf("%v\n%s", err, p.con.String())
	}
	// --new-key: a new key, handed over again; the token stays.
	first, _ := pcapp.LoadKey(fakeDPAPI{}, p.env.Files.Key())
	p.mac.calls = nil
	if err := p.setup(Options{NewKey: true}, "pw", "yes"); err != nil {
		t.Fatalf("--new-key: %v\n%s", err, p.con.String())
	}
	second, _ := pcapp.LoadKey(fakeDPAPI{}, p.env.Files.Key())
	log := strings.Join(p.mac.log(), "\n")
	if second.Equal(first) || !strings.Contains(log, "write pc-tunnel.pub") || strings.Contains(log, "pc-wants-token") {
		t.Errorf("--new-key: same key %v, commands:\n%s", second.Equal(first), log)
	}
}

func TestUninstallFromInstallFolder(t *testing.T) {
	p := newPC(t)
	if err := p.setup(Options{}, fresh("yes")...); err != nil {
		t.Fatal(err)
	}
	p.env.Self = p.env.exe()
	if err := Uninstall(p.env, false); err != nil {
		t.Fatal(err)
	}
	if exists(p.env.exe()) || exists(p.env.ProgramDir) {
		t.Error("the running program was not moved out of the install folder")
	}
}

// The Mac was reinstalled: it presents a new host key. Setup shows both fingerprints and the
// command for the Mac, and trusts the new key in config.json and known_hosts only after "yes"
// (§20.3 step 3, C81).
func TestSetupChangedHostKey(t *testing.T) {
	p := newPC(t)
	if err := p.setup(Options{}, fresh("yes")...); err != nil {
		t.Fatalf("first setup: %v\n%s", err, p.con.String())
	}
	old := p.tunnel.hostKey
	p.tunnel.mu.Lock()
	p.tunnel.hostKey = hostKeyLine(t) // the reinstalled Mac
	p.tunnel.mu.Unlock()
	oldKey, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(old))
	newKey, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(p.tunnel.hostKey))
	khPath := filepath.Join(p.home, ".ssh", "known_hosts")
	before, _ := os.ReadFile(khPath)

	for _, answer := range []string{"no", "y", ""} {
		p.con.Reset()
		err := p.setup(Options{}, answer)
		if err == nil || !strings.Contains(err.Error(), "stays blocked") {
			t.Errorf("answer %q: %v", answer, err)
		}
		out := p.con.String()
		for _, want := range []string{"identity has changed", ssh.FingerprintSHA256(oldKey), ssh.FingerprintSHA256(newKey),
			"ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub", "Type yes:"} {
			if !strings.Contains(out, want) {
				t.Errorf("answer %q: output lacks %q:\n%s", answer, want, out)
			}
		}
		if strings.Contains(out, "setup-ssh.ps1") {
			t.Errorf("answer %q: names the development script:\n%s", answer, out)
		}
		if cfg, _ := pcapp.LoadConfig(p.env.Files.Config()); !sameKey(cfg.HostKey, old) {
			t.Errorf("answer %q: config.json changed", answer)
		}
		if b, _ := os.ReadFile(khPath); string(b) != string(before) {
			t.Errorf("answer %q: known_hosts changed", answer)
		}
	}

	p.con.Reset()
	if err := p.setup(Options{}, "yes"); err != nil {
		t.Fatalf("yes: %v\n%s", err, p.con.String())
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
	// The next run asks nothing.
	p.con.Reset()
	if err := p.setup(Options{}); err != nil || strings.Contains(p.con.String(), "Type yes") {
		t.Errorf("second run: %v\n%s", err, p.con.String())
	}

	// The Mac does not answer the handshake: the pinned key stays, nothing is asked.
	p.tunnel.mu.Lock()
	p.tunnel.scanErr = errors.New("i/o timeout")
	p.tunnel.mu.Unlock()
	p.con.Reset()
	p.setup(Options{})
	if !strings.Contains(p.con.String(), "the Mac did not answer") || strings.Contains(p.con.String(), "Type yes") {
		t.Errorf("no handshake:\n%s", p.con.String())
	}
}

// Without Chrome setup stops before it changes anything (§20.3, C85).
func TestSetupNeedsChrome(t *testing.T) {
	p := newPC(t)
	p.sys.noChrome = true
	err := p.setup(Options{})
	if err == nil || !strings.Contains(err.Error(), "needs Google Chrome") {
		t.Fatalf("got %v", err)
	}
	if exists(p.env.exe()) || exists(p.env.Files.Config()) {
		t.Error("setup changed something without Chrome")
	}
}

// The installer question accepts only "yes" (C82).
func TestSetupAsksForYes(t *testing.T) {
	for _, answer := range []string{"", "y", "Y", "ja", "yes please"} {
		p := newPC(t)
		if err := p.setup(Options{}, fresh(answer)...); !errors.Is(err, ErrStopped) {
			t.Errorf("answer %q: %v", answer, err)
		}
	}
	p := newPC(t)
	if err := p.setup(Options{}, fresh(" YES ")...); err != nil {
		t.Errorf("YES: %v\n%s", err, p.con.String())
	}
}

// Edit settings… (§20.3.1, C113): the settings in force in Notepad; unchanged → nothing; changed →
// the installer with --settings new; refused → edit again with the edited text. The copy is gone.
func TestEditSettings(t *testing.T) {
	p := newPC(t)
	if err := p.setup(Options{}, fresh("yes")...); err != nil {
		t.Fatal(err)
	}
	p.mac.inForce = []byte("version: 1\nruntime:\n  mode: dry_run\n")
	edit := func(ctx context.Context, answers ...string) error {
		p.con.Reset()
		p.mac.calls = nil
		p.con.answers = answers
		return EditSettings(ctx, p.env)
	}
	ctx := context.Background()
	copyDir := filepath.Join(p.env.Files.Dir, "edit")

	if err := edit(ctx, "pw", ""); err != nil || !strings.Contains(p.con.String(), "Nothing changed.") || slices.Contains(p.mac.log(), "write policy.yaml") {
		t.Errorf("unchanged: %v %v\n%s", err, p.mac.log(), p.con.String())
	}
	if exists(copyDir) || len(p.editor.opened) == 0 || filepath.Dir(p.editor.opened[len(p.editor.opened)-1]) != copyDir {
		t.Errorf("copy: opened %v, left %v", p.editor.opened, exists(copyDir))
	}

	// Notepad saves with a BOM and \r\n: the Mac gets the file with \n.
	p.editor.edit = func(path string) {
		b, _ := os.ReadFile(path)
		os.WriteFile(path, append([]byte("\ufeff"), bytes.ReplaceAll(bytes.Replace(b, []byte("dry_run"), []byte("supervised"), 1), []byte("\n"), []byte("\r\n"))...), 0o600)
	}
	if err := edit(ctx, "pw", ""); err != nil {
		t.Fatalf("changed: %v\n%s", err, p.con.String())
	}
	if got := string(p.mac.files["policy.yaml"]); got != "version: 1\nruntime:\n  mode: supervised\n" {
		t.Errorf("written %q", got)
	}
	if !slices.Contains(p.mac.log(), "[tty] "+installerCmd("new")) || !strings.Contains(p.con.String(), "The new settings are in force.") || exists(copyDir) {
		t.Errorf("changed: %v\n%s", p.mac.log(), p.con.String())
	}

	// The installer refuses the file: edit again starts from the edited text.
	p.mac.inForce = []byte("version: 1\nruntime:\n  mode: dry_run\n")
	p.mac.installerOK = false
	var seen []string
	p.editor.edit = func(path string) {
		b, _ := os.ReadFile(path)
		seen = append(seen, string(b))
		os.WriteFile(path, append(b, "# again\n"...), 0o600)
	}
	if err := edit(ctx, "pw", "", "yes", "", "no"); !errors.Is(err, ErrStopped) {
		t.Errorf("refused: %v\n%s", err, p.con.String())
	}
	if len(seen) != 2 || !strings.HasSuffix(seen[1], "# again\n") || !strings.Contains(p.con.String(), "Edit again? Type yes:") || exists(copyDir) {
		t.Errorf("edit again: %q\n%s", seen, p.con.String())
	}

	// Nothing in force: setup first.
	p.mac.inForce = nil
	if err := edit(ctx, "pw"); err == nil || !strings.Contains(err.Error(), "no settings in force") {
		t.Errorf("not installed: %v", err)
	}
}

// A first install opens the policy.yaml of the example in Notepad before the installer runs.
func TestSetupEditsNewPolicy(t *testing.T) {
	p := newPC(t)
	p.editor.edit = func(path string) {
		b, _ := os.ReadFile(path)
		os.WriteFile(path, append(b, "\n# mine\n"...), 0o600)
	}
	if err := p.setup(Options{}, fresh("yes")...); err != nil {
		t.Fatalf("%v\n%s", err, p.con.String())
	}
	if got := string(p.mac.files["policy.yaml"]); got != "kit:policy.example.yaml\n# mine\n" {
		t.Errorf("policy.yaml %q", got)
	}
	log := p.mac.log()
	if i, j := slices.Index(log, "cat policy.yaml"), slices.Index(log, "[tty] "+installerCmd("in-force")); i < 0 || j < i {
		t.Errorf("edited after the installer: %v", log)
	}
	if !strings.Contains(p.con.String(), "policy.yaml on the Mac is the example") {
		t.Error(p.con.String())
	}
}
