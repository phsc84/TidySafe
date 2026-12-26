package pcsetup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Maintenance runs (§20.3.1, C111): the admin login over the embedded SSH client, with the pinned
// host key and the Mac password typed once per run. Only the fixed commands below are run.

// Mac is the admin login of one maintenance run.
type Mac interface {
	// Output runs one fixed command and returns its standard output.
	Output(ctx context.Context, cmd string, stdin []byte) ([]byte, error)
	// Run runs the installer with a terminal for the maintenance window (§20.3.2).
	Run(ctx context.Context, cmd string, password []byte, t Terminal) error
	Close() error
}

// Terminal is the app's side of an installer run. The password that sudo asks for is not part of it.
type Terminal struct {
	Out       io.Writer
	In        <-chan string   // answers, one line each
	Interrupt <-chan struct{} // Stop: ^C
}

// errSudo: sudo on the Mac did not let the installer run.
var errSudo = errors.New("the Mac did not let the installer run as administrator")

// ErrWrongPassword says that the Mac refused the password.
var ErrWrongPassword = errors.New("the Mac refused the password")

// MacLogin logs in as the admin user; tests replace it.
type MacLogin func(ctx context.Context, cfg pcapp.Config, password []byte) (Mac, error)

// SSHLogin is the admin login over golang.org/x/crypto/ssh.
func SSHLogin(ctx context.Context, cfg pcapp.Config, password []byte) (Mac, error) {
	hk, err := cfg.HostPublicKey()
	if err != nil {
		return nil, err
	}
	answer := func(_, _ string, questions []string, _ []bool) ([]string, error) {
		out := make([]string, len(questions))
		for i := range out {
			out[i] = string(password)
		}
		return out, nil
	}
	fixed, mismatch := ssh.FixedHostKey(hk), false
	check := func(host string, remote net.Addr, key ssh.PublicKey) error {
		err := fixed(host, remote, key)
		mismatch = err != nil
		return err
	}
	conf := &ssh.ClientConfig{Config: pcapp.SSHAlgorithms(), User: cfg.AdminUser, HostKeyCallback: check, HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		Auth: []ssh.AuthMethod{ssh.Password(string(password)), ssh.KeyboardInteractive(answer)}, Timeout: loginTimeout}
	d := net.Dialer{Timeout: loginTimeout}
	nc, err := d.DialContext(ctx, "tcp", cfg.SSHAddr())
	if err != nil {
		return nil, fmt.Errorf("the Mac is not reachable at %s: %w", cfg.SSHAddr(), err)
	}
	nc.SetDeadline(time.Now().Add(loginTimeout)) // the login; ssh.ClientConfig.Timeout covers only ssh.Dial
	stop := context.AfterFunc(ctx, func() { nc.Close() })
	defer stop()
	c, chans, reqs, err := ssh.NewClientConn(nc, cfg.SSHAddr(), conf)
	if err != nil {
		nc.Close()
		switch {
		case mismatch:
			return nil, pcapp.ErrHostKey
		case strings.Contains(err.Error(), "unable to authenticate"):
			return nil, ErrWrongPassword
		}
		return nil, fmt.Errorf("SSH login to the Mac: %w", err)
	}
	nc.SetDeadline(time.Time{})
	m := &sshMac{c: ssh.NewClient(c, chans, reqs)}
	go m.keepalive()
	return m, nil
}

// keepaliveEvery is how often the Mac is asked whether it is still there; tests shorten it.
var keepaliveEvery = 10 * time.Second

// keepalive closes a connection that no longer answers (cable pulled, Mac asleep), so a run ends
// instead of waiting for ever; it also keeps an editor's connection open.
func (m *sshMac) keepalive() {
	done := make(chan struct{})
	go func() { m.c.Wait(); close(done) }()
	for missed := 0; missed < 3; {
		select {
		case <-done:
			return
		case <-time.After(keepaliveEvery):
		}
		reply := make(chan error, 1)
		go func() {
			_, _, err := m.c.SendRequest("keepalive@openssh.com", true, nil)
			reply <- err
		}()
		select {
		case <-done:
			return
		case err := <-reply:
			if err != nil {
				m.c.Close()
				return
			}
			missed = 0
		case <-time.After(keepaliveEvery):
			missed++
		}
	}
	m.c.Close()
}

// loginTimeout bounds the connection and the login; tests shorten it.
var loginTimeout = 10 * time.Second

type sshMac struct{ c *ssh.Client }

func (m *sshMac) Close() error { return m.c.Close() }

func (m *sshMac) Output(ctx context.Context, cmd string, stdin []byte) ([]byte, error) {
	s, err := m.c.NewSession()
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if stdin != nil {
		s.Stdin = bytes.NewReader(stdin)
	}
	var out, stderr bytes.Buffer
	s.Stdout, s.Stderr = &out, &stderr
	done := make(chan error, 1)
	go func() { done <- s.Run(cmd) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		s.Close()
		return nil, ctx.Err()
	}
	var ee *ssh.ExitError
	if errors.As(err, &ee) {
		return out.Bytes(), &CommandError{Status: ee.ExitStatus(), Message: strings.TrimSpace(stderr.String())}
	}
	return out.Bytes(), err
}

// CommandError says that a command on the Mac ran and refused; Message is what it wrote to stderr.
type CommandError struct {
	Status  int
	Message string
}

func (e *CommandError) Error() string {
	s := fmt.Sprintf("the command ended with status %d", e.Status)
	if e.Message != "" {
		s += ": " + e.Message
	}
	return s
}

// Run runs cmd with a PTY and the remote echo off. The password goes out only when sudo asks for it
// with sudoMarker: sudo discards what arrived on the terminal before that, so a password sent at
// once is lost and sudo waits without a word. It is cleared as soon as it is sent. Then the answers
// are passed on.
func (m *sshMac) Run(ctx context.Context, cmd string, password []byte, t Terminal) error {
	s, err := m.c.NewSession()
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.RequestPty("xterm", 40, 120, ssh.TerminalModes{ssh.ECHO: 0, ssh.TTY_OP_ISPEED: 38400, ssh.TTY_OP_OSPEED: 38400}); err != nil {
		return err
	}
	in, err := s.StdinPipe()
	if err != nil {
		return err
	}
	out := &sudoOutput{w: t.Out, asked: make(chan struct{}, 1), started: make(chan struct{})}
	s.Stdout, s.Stderr = out, out
	if err := s.Start(cmd); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- s.Wait() }()

	silent := time.NewTimer(sudoTimeout)
	defer silent.Stop()
	select {
	case <-out.asked:
		line := append(append(make([]byte, 0, len(password)+1), password...), '\n')
		_, err := in.Write(line)
		clear(line)
		clear(password)
		if err != nil {
			return err
		}
	case <-out.started: // sudo needs no password: nothing is sent
	case err := <-done:
		out.flush()
		return err
	case <-silent.C:
		return fmt.Errorf("%w: sudo on the Mac did not ask for the password; nothing was installed", errSudo)
	case <-ctx.Done():
		return ctx.Err()
	}

	for {
		select {
		case err := <-done:
			out.flush()
			return err
		case <-out.asked:
			return fmt.Errorf("%w: sudo on the Mac refused the password; is this user an administrator there? Nothing was installed", errSudo)
		case <-t.Interrupt:
			in.Write([]byte{3})
		case l := <-t.In:
			io.WriteString(in, l+"\n")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// sudoMarker is the prompt sudo is told to use (-p); the user never sees it.
const sudoMarker = "[tidysafe-sudo]"

// sudoTimeout is how long sudo may stay silent at the start; tests shorten it.
var sudoTimeout = 30 * time.Second

// sudoOutput passes the output on without sudoMarker and reports each marker.
type sudoOutput struct {
	w       io.Writer
	asked   chan struct{} // sudo waits for the password
	started chan struct{} // closed at the first output that is not the marker

	mu   sync.Mutex
	buf  []byte // the end of the output that may be the start of a marker
	seen bool
}

func (o *sudoOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.buf = append(o.buf, p...)
	for {
		i := bytes.Index(o.buf, []byte(sudoMarker))
		if i < 0 {
			break
		}
		if err := o.pass(i); err != nil {
			return 0, err
		}
		o.buf = o.buf[len(sudoMarker):]
		select {
		case o.asked <- struct{}{}:
		default:
		}
	}
	keep := min(len(o.buf), len(sudoMarker)-1)
	for ; keep > 0 && !strings.HasPrefix(sudoMarker, string(o.buf[len(o.buf)-keep:])); keep-- {
	}
	if err := o.pass(len(o.buf) - keep); err != nil {
		return 0, err
	}
	return len(p), nil
}

// pass passes the first n bytes of buf on.
func (o *sudoOutput) pass(n int) error {
	if n == 0 {
		return nil
	}
	if !o.seen && len(bytes.TrimSpace(o.buf[:n])) > 0 {
		o.seen = true
		close(o.started)
	}
	_, err := o.w.Write(o.buf[:n])
	o.buf = o.buf[n:]
	return err
}

func (o *sudoOutput) flush() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.pass(len(o.buf))
}

// --- The fixed commands (§20.3.1) ---

const (
	macVersionCmd = macTidySafe + " version"
	macPolicyCmd  = "/bin/cat /usr/local/etc/tidysafe/policy.yaml"
)

// kitName: the names a maintenance run may write below ~/tidysafe-install.
var kitNameRE = regexp.MustCompile(`^(bin/tidysafe|[a-z][a-z.-]*\.(sh|plist|anchor|conf|yaml|pub)|pc-wants-token|anchors\.log)$`)

func writeCmd(name string) (string, error) {
	if !kitNameRE.MatchString(name) {
		return "", fmt.Errorf("not a file of the kit: %q", name)
	}
	p := kit + "/" + name
	mode := "600"
	if strings.HasSuffix(name, ".sh") || name == "bin/tidysafe" {
		mode = "700"
	}
	return "umask 077 && /bin/mkdir -p " + kit + "/bin && /bin/chmod 700 " + kit + " && /bin/cat > " + p + ".tmp && /bin/chmod " + mode + " " + p + ".tmp && /bin/mv -f " + p + ".tmp " + p, nil
}

func existsCmd(name string) string { return "/bin/test -e " + kit + "/" + name }

// installerCmd runs install.sh; with a nonce it reports to the window (§20.3.2).
func installerCmd(settings, nonce string) string {
	c := "/usr/bin/sudo -k -S -p '" + sudoMarker + "' /bin/bash " + kit + "/install.sh"
	if settings != "" {
		c += " --settings " + settings
	}
	if nonce != "" {
		c += " --app " + nonce
	}
	return c
}

// uninstallerCmd runs uninstall.sh (§20.3.3); options are fixed words and the name of this PC.
func uninstallerCmd(options, nonce string) string {
	return "/usr/bin/sudo -k -S -p '" + sudoMarker + "' /bin/bash " + kit + "/uninstall.sh " + options + " --app " + nonce
}

// macWrite writes one file of the kit on the Mac.
func macWrite(ctx context.Context, m Mac, name string, data []byte) error {
	cmd, err := writeCmd(name)
	if err != nil {
		return err
	}
	if _, err := m.Output(ctx, cmd, data); err != nil {
		return fmt.Errorf("~/%s/%s could not be written: %w", kit, name, err)
	}
	return nil
}

// macVersion is the version of the installed TidySafe, "" if there is none.
func macVersion(ctx context.Context, m Mac) string {
	out, err := m.Output(ctx, macVersionCmd, nil)
	if err != nil {
		return ""
	}
	return parseVersion(string(out))
}

// parseVersion takes the version from "tidysafe <version> (commit …)".
func parseVersion(s string) string {
	f := strings.Fields(s)
	if len(f) >= 2 && f[0] == "tidysafe" {
		return f[1]
	}
	return ""
}
