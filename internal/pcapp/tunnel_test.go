package pcapp

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/clock"
)

func TestSSHDialerOnlyDirectTCPIP(t *testing.T) {
	ui := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "host="+r.Host)
	}))
	defer ui.Close()
	key, _ := NewKey()
	srv := newTestSSHServer(t, key, ui.Listener.Addr().String())
	d := &SSHDialer{Addr: srv.ln.Addr().String(), HostKey: srv.hostPub(), Key: key, UIAddr: "127.0.0.1:8484"}
	ctx := context.Background()
	conn, err := d.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	api := NewAPI(conn, "127.0.0.1:8484", func() string { return "" })
	var got struct{}
	err = api.get(ctx, "/x", &got) // body is not JSON; we only want the request through
	if err == nil {
		t.Fatal("want a decode error")
	}
	c, err := conn.DialUI(ctx)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(c, "GET / HTTP/1.1\r\nHost: 127.0.0.1:8484\r\nConnection: close\r\n\r\n")
	b, _ := io.ReadAll(c)
	if !strings.Contains(string(b), "host=127.0.0.1:8484") {
		t.Errorf("answer %q", b)
	}
	if err := conn.Keepalive(ctx); err != nil {
		t.Errorf("a failure reply counts as a reply: %v", err)
	}
	channels, requests, users := srv.seen()
	for _, ch := range channels {
		if ch != "direct-tcpip" {
			t.Errorf("channel %q opened; only direct-tcpip is allowed (I15, I17)", ch)
		}
	}
	if !slices.Contains(requests, "keepalive@openssh.com") || slices.ContainsFunc(users, func(u string) bool { return u != TunnelUser }) {
		t.Errorf("requests %v users %v", requests, users)
	}
}

func TestSSHDialerFailureClasses(t *testing.T) {
	key, _ := NewKey()
	other, _ := NewKey()
	srv := newTestSSHServer(t, key, "")
	wrongHost := newTestSSHServer(t, key, "")
	ctx := context.Background()

	_, err := (&SSHDialer{Addr: srv.ln.Addr().String(), HostKey: wrongHost.hostPub(), Key: key}).Dial(ctx)
	if !errors.Is(err, ErrHostKey) {
		t.Errorf("host key: %v", err)
	}
	_, err = (&SSHDialer{Addr: srv.ln.Addr().String(), HostKey: srv.hostPub(), Key: other}).Dial(ctx)
	if !errors.Is(err, ErrAuth) {
		t.Errorf("auth: %v", err)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	_, err = (&SSHDialer{Addr: addr, HostKey: srv.hostPub(), Key: key, Timeout: 2 * time.Second}).Dial(ctx)
	if !errors.Is(err, ErrUnreachable) {
		t.Errorf("unreachable: %v", err)
	}
	// Daemon down: the tunnel is up, the open is refused.
	conn, err := (&SSHDialer{Addr: srv.ln.Addr().String(), HostKey: srv.hostPub(), Key: key, UIAddr: "127.0.0.1:8484"}).Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.DialUI(ctx); !errors.Is(err, ErrDaemonDown) {
		t.Errorf("refused open: %v", err)
	}
	srv.dropAll()
	select {
	case <-conn.Done():
	case <-time.After(5 * time.Second):
		t.Error("Done not closed after the server dropped the connection")
	}
}

// fakeConn is a Conn whose behavior the test sets.
type fakeConn struct {
	mu        sync.Mutex
	done      chan struct{}
	closed    bool
	keepalive func() error
	dialUI    func(context.Context) (net.Conn, error)
}

func newFakeConn() *fakeConn { return &fakeConn{done: make(chan struct{})} }

func (f *fakeConn) DialUI(ctx context.Context) (net.Conn, error) {
	if f.dialUI != nil {
		return f.dialUI(ctx)
	}
	return nil, ErrDaemonDown
}

func (f *fakeConn) Keepalive(ctx context.Context) error {
	if f.keepalive != nil {
		return f.keepalive()
	}
	return nil
}

func (f *fakeConn) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		close(f.done)
	}
	return nil
}

func (f *fakeConn) Done() <-chan struct{} { return f.done }

func (f *fakeConn) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

// script is a Dialer that returns the next result of a list.
type script struct {
	mu    sync.Mutex
	steps []func() (Conn, error)
	n     int
}

func (s *script) Dial(ctx context.Context) (Conn, error) {
	s.mu.Lock()
	i := s.n
	s.n++
	s.mu.Unlock()
	if i >= len(s.steps) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return s.steps[i]()
}

// waits records the durations the supervisor waited and fires at once.
type waits struct {
	mu sync.Mutex
	d  []time.Duration
}

func (w *waits) after(d time.Duration) <-chan time.Time {
	w.mu.Lock()
	w.d = append(w.d, d)
	w.mu.Unlock()
	c := make(chan time.Time, 1)
	c <- time.Time{}
	return c
}

func (w *waits) list() []time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.d)
}

func fail(err error) func() (Conn, error) { return func() (Conn, error) { return nil, err } }

func TestSupervisorBackoff(t *testing.T) {
	var steps []func() (Conn, error)
	for range 9 {
		steps = append(steps, fail(ErrUnreachable))
	}
	d := &script{steps: steps}
	w := &waits{}
	var downs []error
	var mu sync.Mutex
	ctx, cancel := context.WithCancel(context.Background())
	s := &Supervisor{Dialer: d, Clock: clock.NewFake(time.Now()), After: w.after,
		OnUp: func(Conn) {}, OnDown: func(err error) { mu.Lock(); downs = append(downs, err); mu.Unlock() }}
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	waitFor(t, func() bool { return len(w.list()) >= 9 })
	cancel()
	<-done
	want := []time.Duration{1, 2, 4, 8, 16, 30, 60, 60, 60}
	for i, got := range w.list()[:9] {
		lo, hi := time.Duration(float64(want[i]*time.Second)*0.8), time.Duration(float64(want[i]*time.Second)*1.2)
		if got < lo || got > hi {
			t.Errorf("wait %d = %v, want %v ±20 %%", i, got, want[i]*time.Second)
		}
	}
}

func TestSupervisorHostKeyNoRetryAuthEvery5Min(t *testing.T) {
	w := &waits{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := &script{steps: []func() (Conn, error){fail(ErrAuth), fail(ErrAuth), fail(ErrHostKey), fail(ErrUnreachable)}}
	s := &Supervisor{Dialer: d, Clock: clock.NewFake(time.Now()), After: w.after, OnUp: func(Conn) {}, OnDown: func(error) {}}
	go s.Run(ctx)
	waitFor(t, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.n >= 3 })
	s.Reconnect() // Blocked stays blocked
	time.Sleep(50 * time.Millisecond)
	if got := w.list(); !slices.Equal(got, []time.Duration{authRetry, authRetry}) {
		t.Errorf("waits %v", got)
	}
	d.mu.Lock()
	n := d.n
	d.mu.Unlock()
	if n != 3 {
		t.Errorf("dialed %d times; after a host key mismatch there is no retry", n)
	}
}

func TestSupervisorKeepaliveAndReconnect(t *testing.T) {
	clk := clock.NewFake(time.Now())
	misses := newFakeConn()
	misses.keepalive = func() error { return context.DeadlineExceeded }
	broken := newFakeConn()
	broken.keepalive = func() error { return io.EOF }
	kicked := newFakeConn()
	kicked.keepalive = func() error { return nil }
	var ups []Conn
	var mu sync.Mutex
	d := &script{steps: []func() (Conn, error){
		func() (Conn, error) { return misses, nil },
		func() (Conn, error) { return broken, nil },
		func() (Conn, error) { return kicked, nil },
	}}
	w := &waits{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var s *Supervisor
	s = &Supervisor{Dialer: d, Clock: clk, After: w.after, OnDown: func(error) {},
		OnUp: func(c Conn) {
			mu.Lock()
			ups = append(ups, c)
			mu.Unlock()
			if c == kicked {
				go func() {
					waitFor(t, func() bool { return s.Current() == kicked })
					s.Reconnect()
				}()
			}
		}}
	go s.Run(ctx)
	waitFor(t, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.n >= 4 })
	if !misses.isClosed() || !broken.isClosed() || !kicked.isClosed() {
		t.Error("a dead connection was not closed")
	}
	// 3 missed keepalives end the first connection; a transport error ends the second at once.
	keepalives := 0
	for _, x := range w.list() {
		if x == keepaliveEvery {
			keepalives++
		}
	}
	if keepalives < 4 { // 3 for the first, 1 for the second
		t.Errorf("keepalive waits %v", w.list())
	}
	if s.Current() != nil {
		t.Error("Current must be nil without a connection")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timeout")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSupervisorResetAfterStableConnection(t *testing.T) {
	clk := clock.NewFake(time.Now())
	var steps []func() (Conn, error)
	steps = append(steps, fail(ErrUnreachable), fail(ErrUnreachable), fail(ErrUnreachable))
	stable := newFakeConn()
	steps = append(steps, func() (Conn, error) { return stable, nil }, fail(ErrUnreachable))
	d := &script{steps: steps}
	w := &waits{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Supervisor{Dialer: d, Clock: clk, After: w.after, OnDown: func(error) {},
		OnUp: func(c Conn) {
			clk.Advance(31 * time.Second) // the connection lasts longer than 30 s
			go c.Close()
		}}
	go s.Run(ctx)
	waitFor(t, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.n >= 6 })
	var backoffs []time.Duration
	for _, x := range w.list() {
		if x != keepaliveEvery {
			backoffs = append(backoffs, x)
		}
	}
	// 1, 2, 4 s before the connection; after it the backoff starts again at 1 s.
	if len(backoffs) < 4 || backoffs[3] > 1200*time.Millisecond {
		t.Errorf("backoffs %v", backoffs)
	}
}

// The tunnel uses the key exchange that also withstands a quantum computer, and never falls back
// to SHA-1 (§20.4.3, C121).
func TestSSHAlgorithms(t *testing.T) {
	key, _ := NewKey()
	srv := newTestSSHServer(t, key, "")
	d := &SSHDialer{Addr: srv.ln.Addr().String(), HostKey: srv.hostPub(), Key: key, UIAddr: "127.0.0.1:8484"}
	c, err := d.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	a := c.(*sshConn).c.Conn.(ssh.AlgorithmsConnMetadata).Algorithms()
	if a.KeyExchange != ssh.KeyExchangeMLKEM768X25519 || a.Write.Cipher != ssh.CipherAES256GCM {
		t.Errorf("negotiated %+v", a)
	}
	weak := ssh.InsecureAlgorithms()
	cfg := SSHAlgorithms()
	for _, k := range append(append([]string{}, cfg.KeyExchanges...), cfg.Ciphers...) {
		if slices.Contains(weak.KeyExchanges, k) || slices.Contains(weak.Ciphers, k) {
			t.Errorf("%s is offered", k)
		}
	}
}
