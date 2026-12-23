package pcsetup

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// testMac is a minimal sshd for the admin login (§20.3.1): password or keyboard-interactive auth,
// exec on session channels, a PTY for the installer. It records commands, PTY requests and stdin.
type testMac struct {
	ln       net.Listener
	hostKey  ssh.Signer
	password string
	sudo     string // "": asks; nopasswd, refuse, silent
	mu       sync.Mutex
	cmds     []string
	stdin    map[string]string
	pty      []bool
	answered []string // what the installer read after the password
	sudoPW   []string // the first line the installer read: the password for sudo -S
}

func newTestMac(t *testing.T, password string) *testMac {
	t.Helper()
	_, hk, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(hk)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := &testMac{ln: ln, hostKey: signer, password: password, stdin: map[string]string{}}
	t.Cleanup(func() { ln.Close() })
	go m.serve()
	return m
}

func (m *testMac) cfg(user string) pcapp.Config {
	c := pcapp.DefaultConfig()
	host, port, _ := net.SplitHostPort(m.ln.Addr().String())
	c.Host, c.AdminUser = host, user
	c.SSHPort, _ = strconv.Atoi(port)
	c.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(m.hostKey.PublicKey())))
	return c
}

func (m *testMac) serve() {
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(md ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if md.User() == "admin" && string(pw) == m.password {
				return nil, nil
			}
			return nil, errors.New("no")
		},
	}
	cfg.AddHostKey(m.hostKey)
	for {
		c, err := m.ln.Accept()
		if err != nil {
			return
		}
		go func() {
			_, chans, reqs, err := ssh.NewServerConn(c, cfg)
			if err != nil {
				c.Close()
				return
			}
			go ssh.DiscardRequests(reqs)
			for nc := range chans {
				if nc.ChannelType() != "session" {
					nc.Reject(ssh.Prohibited, "only sessions")
					continue
				}
				ch, creqs, _ := nc.Accept()
				go m.session(ch, creqs)
			}
		}()
	}
}

func (m *testMac) session(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	pty := false
	for r := range reqs {
		switch r.Type {
		case "pty-req":
			pty = true
			r.Reply(true, nil)
		case "exec":
			r.Reply(true, nil)
			n := binary.BigEndian.Uint32(r.Payload)
			cmd := string(r.Payload[4 : 4+n])
			m.mu.Lock()
			m.cmds, m.pty = append(m.cmds, cmd), append(m.pty, pty)
			m.mu.Unlock()
			status := m.run(cmd, ch)
			ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, status))
			return
		default:
			r.Reply(false, nil)
		}
	}
}

func (m *testMac) run(cmd string, ch ssh.Channel) uint32 {
	switch {
	case cmd == macVersionCmd:
		io.WriteString(ch, "tidysafe v-mac (commit abc, go1.27)\n")
	case strings.HasPrefix(cmd, "umask 077 && "):
		b, _ := io.ReadAll(ch)
		m.mu.Lock()
		m.stdin[cmd] = string(b)
		m.mu.Unlock()
	case strings.HasPrefix(cmd, "/usr/bin/sudo -k -S"):
		// Like sudo on a terminal: it discards what arrived before it asks.
		lines := make(chan string, 8)
		go func() {
			r := bufio.NewReader(ch)
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					close(lines)
					return
				}
				lines <- strings.TrimSpace(l)
			}
		}()
		if m.sudo == "silent" {
			<-lines
			return 1
		}
		pw := ""
		if m.sudo != "nopasswd" {
			time.Sleep(100 * time.Millisecond)
			for len(lines) > 0 {
				<-lines
			}
			io.WriteString(ch, "[tidysafe")
			io.WriteString(ch, "-sudo]")
			pw = <-lines
			if m.sudo == "refuse" {
				io.WriteString(ch, "\nSorry, try again.\n[tidysafe-sudo]")
				<-lines
				return 1
			}
		}
		io.WriteString(ch, "[summary] Continue? Type yes: ")
		a := <-lines
		m.mu.Lock()
		m.sudoPW, m.answered = append(m.sudoPW, pw), append(m.answered, a)
		m.mu.Unlock()
		if a != "yes" {
			io.WriteString(ch, "\nSTOPPED: not confirmed\n")
			return 1
		}
		io.WriteString(ch, "\nInstalled.\n")
	default:
		io.WriteString(ch.Stderr(), "command not found\n")
		return 127
	}
	return 0
}

// lockedConsole is a console for the relay, which reads it from another goroutine.
type lockedConsole struct {
	mu      sync.Mutex
	out     bytes.Buffer
	answers []string
}

func (c *lockedConsole) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.out.Write(p)
}
func (c *lockedConsole) String() string { c.mu.Lock(); defer c.mu.Unlock(); return c.out.String() }
func (c *lockedConsole) ReadLine() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.answers) == 0 {
		return "", io.EOF
	}
	a := c.answers[0]
	c.answers = c.answers[1:]
	return a, nil
}
func (c *lockedConsole) ReadPassword() (string, error) { return c.ReadLine() }

// The admin login over the real SSH client: password, the pinned host key, fixed commands, the
// installer with a PTY and the password sent only to sudo -S.
func TestSSHLogin(t *testing.T) {
	mac := newTestMac(t, "secret")
	ctx := context.Background()

	if _, err := SSHLogin(ctx, mac.cfg("admin"), []byte("wrong")); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("wrong password: %v", err)
	}
	other := mac.cfg("admin")
	other.HostKey = hostKeyLine(t)
	if _, err := SSHLogin(ctx, other, []byte("secret")); !errors.Is(err, pcapp.ErrHostKey) {
		t.Errorf("other host key: %v", err)
	}

	m, err := SSHLogin(ctx, mac.cfg("admin"), []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if v := macVersion(ctx, m); v != "v-mac" {
		t.Errorf("version %q", v)
	}
	if err := macWrite(ctx, m, "pc-tunnel.pub", []byte("ssh-ed25519 AAAA pc\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Output(ctx, "/bin/sh -c id", nil); err == nil || !strings.Contains(err.Error(), "command not found") {
		t.Errorf("stderr in the error: %v", err)
	}

	con := &lockedConsole{answers: []string{"yes"}}
	if err := m.Interactive(ctx, installerCmd("in-force", ""), []byte("secret"), con); err != nil {
		t.Fatalf("installer: %v\n%s", err, con.String())
	}
	con = &lockedConsole{answers: []string{"no"}}
	var ee *ssh.ExitError
	if err := m.Interactive(ctx, installerCmd("", ""), []byte("secret"), con); !errors.As(err, &ee) || ee.ExitStatus() != 1 || !strings.Contains(con.String(), "STOPPED: not confirmed") {
		t.Errorf("declined: %v\n%s", err, con.String())
	}

	mac.mu.Lock()
	defer mac.mu.Unlock()
	wantCmd, _ := writeCmd("pc-tunnel.pub")
	if mac.stdin[wantCmd] != "ssh-ed25519 AAAA pc\n" {
		t.Errorf("written: %q", mac.stdin)
	}
	if strings.Join(mac.sudoPW, ",") != "secret,secret" || strings.Join(mac.answered, ",") != "yes,no" {
		t.Errorf("sudo got %q, the installer %q", mac.sudoPW, mac.answered)
	}
	for i, c := range mac.cmds {
		if mac.pty[i] != strings.HasPrefix(c, "/usr/bin/sudo") {
			t.Errorf("PTY for %q: %v", c, mac.pty[i])
		}
		if strings.Contains(c, "secret") {
			t.Errorf("the password is in a command: %q", c)
		}
	}
}

// The password goes out only when sudo asks, and only to sudo; its prompt is not shown.
func TestInstallerSudo(t *testing.T) {
	old := sudoTimeout
	defer func() { sudoTimeout = old }()
	run := func(sudo string) (*testMac, *lockedConsole, error) {
		mac := newTestMac(t, "secret")
		mac.sudo = sudo
		m, err := SSHLogin(context.Background(), mac.cfg("admin"), []byte("secret"))
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		con := &lockedConsole{answers: []string{"yes"}}
		return mac, con, m.Interactive(context.Background(), installerCmd("in-force", ""), []byte("secret"), con)
	}
	if _, con, err := run(""); err != nil || strings.Contains(con.String(), "tidysafe-sudo") || !strings.Contains(con.String(), "[summary] Continue?") {
		t.Errorf("asked: %v\n%s", err, con.String())
	}
	if mac, _, err := run("nopasswd"); err != nil || strings.Join(mac.sudoPW, "") != "" || strings.Join(mac.answered, ",") != "yes" {
		t.Errorf("no password needed: %v %q %q", err, mac.sudoPW, mac.answered)
	}
	if _, _, err := run("refuse"); err == nil || !strings.Contains(err.Error(), "refused the password") {
		t.Errorf("refused: %v", err)
	}
	sudoTimeout = 200 * time.Millisecond
	if _, _, err := run("silent"); err == nil || !strings.Contains(err.Error(), "did not ask") {
		t.Errorf("silent: %v", err)
	}
}

// A Mac that accepts the connection and then says nothing does not hold setup for ever (C121).
func TestLoginToSilentMac(t *testing.T) {
	defer func(d time.Duration) { loginTimeout = d }(loginTimeout)
	loginTimeout = 200 * time.Millisecond
	m := newTestMac(t, "secret")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cfg := m.cfg("admin")
	cfg.SSHPort = ln.Addr().(*net.TCPAddr).Port
	done := make(chan error, 1)
	go func() { _, err := SSHLogin(context.Background(), cfg, []byte("secret")); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("login without a server")
		}
	case <-time.After(5 * time.Second):
		t.Error("the login still waits")
	}
}
