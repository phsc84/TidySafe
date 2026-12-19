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
	protocol  string
	shortcuts []string
	toastLnk  []string // shortcuts written with the app ID
	balloons  int
	cleared   int
	noChrome  bool
	started   []string
	desktop   string
	programs  string
}

func (s *fakeSys) Elevated() bool                { return s.elevated }
func (s *fakeSys) Protector() pcapp.Protector    { return fakeDPAPI{} }
func (s *fakeSys) InstanceRunning() bool         { return s.running }
func (s *fakeSys) AskQuit() bool                 { s.quitAsked = true; s.running = false; return true }
func (s *fakeSys) WaitGone(time.Duration) bool   { return !s.running }
func (s *fakeSys) SetRunEntry(c string) error    { s.run = c; return nil }
func (s *fakeSys) RunEntry() string              { return s.run }
func (s *fakeSys) DeleteRunEntry() error         { s.run = ""; return nil }
func (s *fakeSys) SetProtocol(c, _ string) error { s.protocol = c; return nil }
func (s *fakeSys) ProtocolCommand() string       { return s.protocol }
func (s *fakeSys) DeleteProtocol() error         { s.protocol = ""; return nil }
func (s *fakeSys) TestNotify() (string, error)   { s.balloons++; return "toast", nil }
func (s *fakeSys) ClearNotifications() error     { s.cleared++; return nil }
func (s *fakeSys) ChromeInstalled() bool         { return !s.noChrome }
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

// fakeMac answers the admin login's commands like the Mac with the installer kit.
type fakeMac struct {
	mu          sync.Mutex
	calls       []string
	kit         bool
	pubCopied   bool
	wantsToken  bool
	token       string // left by the installer in ~/tidysafe-install/api-token
	authorize   func() // the installer adds the key
	installerOK bool
}

func (m *fakeMac) Run(_ context.Context, tool string, args []string, interactive bool) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	line := tool + " " + strings.Join(args, " ")
	if interactive {
		line = "[tty] " + line
	}
	m.calls = append(m.calls, line)
	switch {
	case tool == "ssh" && args[0] == "-G":
		return []byte("user admin\nhostname 10.10.10.10\nport 22\n"), nil
	case tool == "ssh" && strings.HasSuffix(line, "test -f "+kitInstaller):
		if !m.kit {
			return nil, errors.New("exit status 1")
		}
		return nil, nil
	case tool == "scp":
		m.pubCopied = true
		return nil, nil
	case tool == "ssh" && strings.HasSuffix(line, "touch "+kitWants):
		m.wantsToken = true
		return nil, nil
	case interactive && strings.HasSuffix(line, "sudo bash ~/"+kitInstaller):
		if !m.installerOK {
			return nil, errors.New("exit status 1")
		}
		if m.pubCopied && m.authorize != nil {
			m.authorize()
		}
		if m.wantsToken {
			m.token = "ts_" + strings.Repeat("Q", 30)
		}
		return nil, nil
	case tool == "ssh" && strings.Contains(line, "cat "+kitToken):
		return []byte(m.token + "\n"), nil
	case tool == "ssh" && strings.HasSuffix(line, "rm -f "+kitToken):
		m.token = ""
		return nil, nil
	}
	return nil, fmt.Errorf("unexpected: %s", line)
}

func (m *fakeMac) log() []string { m.mu.Lock(); defer m.mu.Unlock(); return slices.Clone(m.calls) }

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
func (c *fakeConsole) Files() (*os.File, *os.File)   { return nil, nil }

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
	t      *testing.T
	env    *Env
	sys    *fakeSys
	mac    *fakeMac
	con    *fakeConsole
	tunnel *fakeTunnel
	home   string
	dist   string
	token  string // the token the fake daemon accepts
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

	p := &pc{t: t, home: home, dist: dist, token: "ts_" + strings.Repeat("Q", 30)}
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/anchor":
			json.NewEncoder(w).Encode(pcapp.Anchor{Seq: 1046, Hash: strings.Repeat("a", 64)})
		case "/api/summary":
			if r.Header.Get("Authorization") != "Bearer "+p.token {
				w.WriteHeader(401)
				return
			}
			json.NewEncoder(w).Encode(pcapp.Summary{V: 1, Tail: 1046})
		}
	}))
	t.Cleanup(daemon.Close)
	p.tunnel = &fakeTunnel{authorized: map[string]bool{}, hostKey: hk, ui: daemon.Listener.Addr().String()}
	p.sys = &fakeSys{desktop: filepath.Join(home, "Desktop"), programs: filepath.Join(home, "Programs")}
	p.mac = &fakeMac{kit: true, installerOK: true}
	p.con = &fakeConsole{}
	files := pcapp.Files{Dir: filepath.Join(local, "TidySafe")}
	p.mac.authorize = func() {
		b, _ := os.ReadFile(files.PubKey())
		p.tunnel.authorize(strings.TrimSpace(string(b)))
	}
	p.env = &Env{Files: files, ProgramDir: filepath.Join(local, "Programs", "TidySafe"), Self: self, Home: home,
		Computer: "PC1", Version: "v-test", Sys: p.sys, Run: p.mac, Con: p.con, Dial: p.tunnel.dial, Scan: p.tunnel.scan, QuitTimeout: time.Millisecond}
	return p
}

func (p *pc) setup(o Options, answers ...string) error {
	p.con.answers = answers
	return Setup(context.Background(), p.env, o)
}

func TestSetupFreshPC(t *testing.T) {
	p := newPC(t)
	p.sys.running = true // an older version runs and is asked to quit
	if err := p.setup(Options{}, "yes"); err != nil {
		t.Fatalf("%v\n%s", err, p.con.String())
	}
	if !p.sys.quitAsked {
		t.Error("the running instance was not asked to quit")
	}
	if b, _ := os.ReadFile(p.env.exe()); string(b) != "new exe" {
		t.Error("program not installed")
	}
	cfg, err := pcapp.LoadConfig(p.env.Files.Config())
	if err != nil || cfg.Host != "10.10.10.10" || cfg.SSHPort != 22 || cfg.UIPort != 8484 || !sameKey(cfg.HostKey, p.tunnel.hostKey) {
		t.Fatalf("config %+v %v", cfg, err)
	}
	pub, _ := os.ReadFile(p.env.Files.PubKey())
	if !strings.HasPrefix(string(pub), "ssh-ed25519 ") || !strings.HasSuffix(string(pub), " tidysafe-pc@PC1\n") {
		t.Errorf("pc-tunnel.pub %q", pub)
	}
	want := []string{
		"ssh -G tidysafe-admin",
		"ssh -o BatchMode=yes tidysafe-admin test -f tidysafe-install/install.sh",
		"scp -q -o BatchMode=yes " + p.env.Files.PubKey() + " tidysafe-admin:tidysafe-install/pc-tunnel.pub",
		"ssh -o BatchMode=yes tidysafe-admin touch tidysafe-install/pc-wants-token",
		"[tty] ssh -t tidysafe-admin sudo bash ~/tidysafe-install/install.sh",
		"ssh -o BatchMode=yes tidysafe-admin cat tidysafe-install/api-token 2>/dev/null",
		"ssh -o BatchMode=yes tidysafe-admin rm -f tidysafe-install/api-token",
	}
	if got := p.mac.log(); !slices.Equal(got, want) {
		t.Errorf("commands\n got %q\nwant %q", got, want)
	}
	if tok, err := pcapp.LoadToken(fakeDPAPI{}, p.env.Files.Token()); err != nil || tok != p.token {
		t.Errorf("token %q %v", tok, err)
	}
	exe := p.env.exe()
	if p.sys.run != `"`+exe+`" run --logon` || p.sys.protocol != `"`+exe+`" open` || len(p.sys.shortcuts) != 2 || p.sys.balloons != 1 {
		t.Errorf("integration: run %q protocol %q shortcuts %v balloons %d", p.sys.run, p.sys.protocol, p.sys.shortcuts, p.sys.balloons)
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

	// A second run from the install folder changes nothing and runs no tool.
	before, _ := os.ReadFile(p.env.Files.Config())
	p.mac.calls = nil
	p.env.Self = exe
	if err := p.setup(Options{}); err != nil {
		t.Fatalf("second run: %v\n%s", err, p.con.String())
	}
	after, _ := os.ReadFile(p.env.Files.Config())
	if len(p.mac.log()) != 0 || !bytes.Equal(before, after) {
		t.Errorf("second run: commands %v, config changed %v", p.mac.log(), !bytes.Equal(before, after))
	}

	// --new-token asks the Mac for a new one.
	p.mac.calls = nil
	p.token = "ts_" + strings.Repeat("Q", 30)
	if err := p.setup(Options{NewToken: true}, "yes"); err != nil {
		t.Fatalf("--new-token: %v\n%s", err, p.con.String())
	}
	if got := strings.Join(p.mac.log(), "\n"); strings.Contains(got, "scp") || !strings.Contains(got, "touch tidysafe-install/pc-wants-token") {
		t.Errorf("--new-token commands %v", p.mac.log())
	}
}

func TestSetupRefusalsAndStops(t *testing.T) {
	p := newPC(t)
	p.sys.elevated = true
	if err := p.setup(Options{}); err == nil || !strings.Contains(err.Error(), "not as administrator") {
		t.Errorf("elevated: %v", err)
	}

	p = newPC(t)
	os.WriteFile(filepath.Join(p.home, ".ssh", "known_hosts"), []byte("10.10.10.9 "+hostKeyLine(t)+"\n"), 0o644)
	if err := p.setup(Options{}); err == nil || !strings.Contains(err.Error(), "setup-ssh.ps1") {
		t.Errorf("no host key: %v", err)
	}

	p = newPC(t)
	if err := p.setup(Options{}, "no"); !errors.Is(err, ErrStopped) || !strings.Contains(p.con.String(), `ssh -t tidysafe-admin "sudo bash ~/tidysafe-install/install.sh"`) {
		t.Errorf("installer declined: %v\n%s", err, p.con.String())
	}
	if len(p.sys.started) != 0 || p.sys.run != "" {
		t.Error("steps after the hand-over ran")
	}
	// The next run continues: the key is accepted after the installer ran.
	if err := p.setup(Options{}, "yes"); err != nil {
		t.Fatalf("continue: %v\n%s", err, p.con.String())
	}

	// The pinned host key differs from known_hosts: replaced only after confirmation.
	cfg, _ := pcapp.LoadConfig(p.env.Files.Config())
	cfg.HostKey = hostKeyLine(t)
	pcapp.SaveConfig(p.env.Files.Config(), cfg)
	if err := p.setup(Options{}, "no"); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Errorf("host key not confirmed: %v", err)
	}
	if err := p.setup(Options{}, "yes"); err != nil {
		t.Errorf("host key confirmed: %v\n%s", err, p.con.String())
	}

	// The daemon does not run: the connection test names the cause and nothing after it runs.
	p = newPC(t)
	p.tunnel.ui = "127.0.0.1:1"
	if err := p.setup(Options{}, "yes"); err == nil || !strings.Contains(p.con.String(), "not reachable") && !strings.Contains(p.con.String(), "UI port") {
		t.Errorf("connection test: %v\n%s", err, p.con.String())
	}
	if p.sys.run != "" {
		t.Error("integration ran after a failed connection test")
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
	if got := p.mac.log(); !slices.Equal(got, []string{"ssh -G tidysafe-admin"}) {
		t.Errorf("--plan ran %v", got)
	}
	if out := p.con.String(); !strings.Contains(out, "would make a new key") || !strings.Contains(out, "would start") {
		t.Errorf("plan:\n%s", out)
	}
}

func TestUninstall(t *testing.T) {
	p := newPC(t)
	if err := p.setup(Options{}, "yes"); err != nil {
		t.Fatal(err)
	}
	pcapp.AppendAnchor(p.env.Files.Anchors(), time.Now(), pcapp.Anchor{Seq: 9, Hash: strings.Repeat("c", 64)})
	os.MkdirAll(filepath.Join(p.env.Files.Dir, "Edge", "Default"), 0o755)
	if err := Uninstall(p.env, false); err != nil {
		t.Fatal(err)
	}
	if exists(p.env.exe()) || exists(p.env.ProgramDir) || p.sys.run != "" || p.sys.protocol != "" || exists(filepath.Join(p.sys.desktop, "TidySafe.lnk")) {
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

func TestToolRunnerAllowsOnlyTheTools(t *testing.T) {
	r := &ToolRunner{WinDir: `C:\Windows`}
	for _, tool := range []string{"cmd", "powershell", "ssh-keygen", "../ssh"} {
		if _, err := r.Run(context.Background(), tool, nil, false); err == nil {
			t.Errorf("%s allowed", tool)
		}
	}
	if p, _ := r.path("ssh"); p != filepath.Join(`C:\Windows`, "System32", "OpenSSH", "ssh.exe") {
		t.Errorf("ssh path %s", p)
	}
}

func TestSetupNewKey(t *testing.T) {
	p := newPC(t)
	if err := p.setup(Options{}, "yes"); err != nil {
		t.Fatalf("%v\n%s", err, p.con.String())
	}
	// --new-key: a new key, handed over again; the token stays.
	first, _ := pcapp.LoadKey(fakeDPAPI{}, p.env.Files.Key())
	p.mac.calls = nil
	if err := p.setup(Options{NewKey: true}, "yes"); err != nil {
		t.Fatalf("--new-key: %v\n%s", err, p.con.String())
	}
	second, _ := pcapp.LoadKey(fakeDPAPI{}, p.env.Files.Key())
	log := strings.Join(p.mac.log(), "\n")
	if second.Equal(first) || !strings.Contains(log, "scp") || strings.Contains(log, "pc-wants-token") {
		t.Errorf("--new-key: same key %v, commands:\n%s", second.Equal(first), log)
	}
}

func TestUninstallFromInstallFolder(t *testing.T) {
	p := newPC(t)
	if err := p.setup(Options{}, "yes"); err != nil {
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
	if err := p.setup(Options{}, "yes"); err != nil {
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
		if err := p.setup(Options{}, answer); !errors.Is(err, ErrStopped) {
			t.Errorf("answer %q: %v", answer, err)
		}
	}
	p := newPC(t)
	if err := p.setup(Options{}, " YES "); err != nil {
		t.Errorf("YES: %v\n%s", err, p.con.String())
	}
}
