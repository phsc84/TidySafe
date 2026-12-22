package pcapp

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/clock"
)

// Failure classes of §20.4.3.
var (
	ErrUnreachable = errors.New("the Mac is not reachable")
	ErrHostKey     = errors.New("the Mac's host key differs from the pinned one")
	ErrAuth        = errors.New("the key is not authorized on the Mac")
	// ErrDaemonDown: the tunnel is up but the direct-tcpip open to the UI port is refused.
	ErrDaemonDown = errors.New("the daemon does not accept the connection")
	// errLost: an established connection ended.
	errLost = errors.New("connection lost")
)

// Conn is one SSH connection to the Mac. Its only channel type is direct-tcpip to the UI port
// (I15, I17, D30).
type Conn interface {
	// DialUI opens a direct-tcpip channel to 127.0.0.1:<ui port> on the Mac.
	DialUI(ctx context.Context) (net.Conn, error)
	// Keepalive sends keepalive@openssh.com with want-reply; any reply counts (§20.4.3).
	Keepalive(ctx context.Context) error
	Close() error
	// Done is closed when the connection has ended.
	Done() <-chan struct{}
}

// Dialer opens a Conn; the supervisor uses a fake in tests.
type Dialer interface {
	Dial(ctx context.Context) (Conn, error)
}

// SSHAlgorithms are the only algorithms the PC offers the Mac (§20.4.3, C121): a key exchange that
// also withstands a later quantum computer, else X25519, and authenticated ciphers. The library's
// defaults would also accept SHA-1.
func SSHAlgorithms() ssh.Config {
	return ssh.Config{
		KeyExchanges: []string{ssh.KeyExchangeMLKEM768X25519, ssh.KeyExchangeCurve25519},
		Ciphers:      []string{ssh.CipherAES256GCM, ssh.CipherChaCha20Poly1305, ssh.CipherAES128GCM},
	}
}

// SSHDialer is the embedded client of §20.4.3: user tidysafe-tunnel, public key only, the pinned
// host key with ssh-ed25519 as the only host key algorithm, connect timeout 10 s, TCP keepalive.
type SSHDialer struct {
	Addr    string // host:port of sshd on the Mac
	HostKey ssh.PublicKey
	Key     ed25519.PrivateKey
	UIAddr  string // 127.0.0.1:<ui port>
	Timeout time.Duration
}

// Dial connects, authenticates and returns the connection; it opens no channel.
func (d *SSHDialer) Dial(ctx context.Context) (Conn, error) {
	timeout := cmp.Or(d.Timeout, 10*time.Second)
	signer, err := ssh.NewSignerFromKey(d.Key)
	if err != nil {
		return nil, err
	}
	nd := net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	tcp, err := nd.DialContext(ctx, "tcp", d.Addr)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	tcp.SetDeadline(time.Now().Add(timeout)) // the handshake; I/O deadline, not logic time
	stop := context.AfterFunc(ctx, func() { tcp.Close() })
	defer stop()

	var mismatch bool
	fixed := ssh.FixedHostKey(d.HostKey)
	cfg := &ssh.ClientConfig{
		Config: SSHAlgorithms(),
		User:   TunnelUser,
		Auth:   []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: func(host string, remote net.Addr, key ssh.PublicKey) error {
			if err := fixed(host, remote, key); err != nil {
				mismatch = true
				return err
			}
			return nil
		},
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		Timeout:           timeout,
	}
	c, chans, reqs, err := ssh.NewClientConn(tcp, d.Addr, cfg)
	if err != nil {
		tcp.Close()
		switch {
		case mismatch:
			return nil, fmt.Errorf("%w (%v)", ErrHostKey, err)
		case strings.Contains(err.Error(), "unable to authenticate"):
			return nil, fmt.Errorf("%w (%v)", ErrAuth, err)
		}
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	tcp.SetDeadline(time.Time{})
	cl := ssh.NewClient(c, chans, reqs)
	sc := &sshConn{c: cl, ui: d.UIAddr, done: make(chan struct{})}
	go func() {
		cl.Wait()
		close(sc.done)
	}()
	return sc, nil
}

type sshConn struct {
	c    *ssh.Client
	ui   string
	done chan struct{}
}

func (s *sshConn) DialUI(ctx context.Context) (net.Conn, error) {
	// ssh.Client.DialContext opens a direct-tcpip channel, the one channel the tunnel user may open.
	c, err := s.c.DialContext(ctx, "tcp", s.ui)
	var oe *ssh.OpenChannelError
	if errors.As(err, &oe) {
		return nil, fmt.Errorf("%w (%v)", ErrDaemonDown, err)
	}
	return c, err
}

func (s *sshConn) Keepalive(ctx context.Context) error {
	ch := make(chan error, 1)
	go func() {
		_, _, err := s.c.SendRequest("keepalive@openssh.com", true, nil)
		ch <- err
	}()
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *sshConn) Close() error          { return s.c.Close() }
func (s *sshConn) Done() <-chan struct{} { return s.done }

// Backoff steps of §20.4.3 after the immediate first retry, capped at 60 s, ±20 % jitter.
var backoffSteps = []time.Duration{1, 2, 4, 8, 16, 30, 60}

const (
	keepaliveEvery  = 30 * time.Second
	keepaliveWithin = 10 * time.Second
	keepaliveMisses = 3
	authRetry       = 5 * time.Minute
	stableAfter     = 30 * time.Second
)

// Supervisor opens and keeps the SSH connection (§20.4.3).
type Supervisor struct {
	Dialer Dialer
	Clock  clock.Clock
	// After returns a channel that fires after d (time.After; tests make it fast).
	After func(d time.Duration) <-chan time.Time
	// OnUp is called with each new connection, OnDown after each failed attempt or lost
	// connection with the classified error.
	OnUp   func(Conn)
	OnDown func(error)

	mu   sync.Mutex
	cur  Conn
	kick chan struct{}
}

// Current returns the live connection or nil.
func (s *Supervisor) Current() Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur
}

// Reconnect drops the current connection and dials again at once with a fresh backoff: *Reconnect
// now*, resume from sleep, a network address change (§20.4.3). A *Blocked* host key stays blocked.
func (s *Supervisor) Reconnect() {
	s.init()
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *Supervisor) init() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kick == nil {
		s.kick = make(chan struct{}, 1)
	}
}

func (s *Supervisor) after(d time.Duration) <-chan time.Time {
	if s.After != nil {
		return s.After(d)
	}
	return time.After(d)
}

func backoff(attempt int) time.Duration {
	d := backoffSteps[min(attempt, len(backoffSteps)-1)] * time.Second
	return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
}

// Run supervises until ctx ends.
func (s *Supervisor) Run(ctx context.Context) {
	s.init()
	attempt := 0
	for ctx.Err() == nil {
		conn, err := s.Dialer.Dial(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.OnDown(err)
			var wait <-chan time.Time
			switch {
			case errors.Is(err, ErrHostKey):
				wait = nil // no retry: only setup clears it (§20.4.3)
			case errors.Is(err, ErrAuth):
				wait = s.after(authRetry)
			default:
				wait = s.after(backoff(attempt))
				attempt++
			}
			select {
			case <-ctx.Done():
				return
			case <-wait:
			case <-s.kick:
				if errors.Is(err, ErrHostKey) {
					<-ctx.Done() // Blocked stays blocked until the app starts again after setup
					return
				}
				attempt = 0
			}
			continue
		}
		start := s.Clock.Now()
		s.mu.Lock()
		s.cur = conn
		s.mu.Unlock()
		s.OnUp(conn)
		kicked := s.watch(ctx, conn)
		s.mu.Lock()
		s.cur = nil
		s.mu.Unlock()
		conn.Close()
		if ctx.Err() != nil {
			return
		}
		s.OnDown(errLost)
		if kicked || s.Clock.Now().Sub(start) >= stableAfter {
			attempt = 0
		}
		// The first retry after a lost connection is immediate (§20.4.3).
	}
}

// watch sends keepalives until the connection dies; it reports whether Reconnect ended it.
func (s *Supervisor) watch(ctx context.Context, conn Conn) (kicked bool) {
	misses := 0
	for {
		select {
		case <-ctx.Done():
			return false
		case <-conn.Done():
			return false
		case <-s.kick:
			return true
		case <-s.after(keepaliveEvery):
		}
		kctx, cancel := context.WithTimeout(ctx, keepaliveWithin)
		err := conn.Keepalive(kctx)
		cancel()
		switch {
		case err == nil:
			misses = 0
		case errors.Is(err, context.DeadlineExceeded):
			if misses++; misses >= keepaliveMisses {
				return false
			}
		default:
			return false // a transport error ends it at once
		}
	}
}
