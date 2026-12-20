package pcapp

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

type portEvents struct {
	mu   sync.Mutex
	errs []error
}

func (p *portEvents) on(err error) { p.mu.Lock(); p.errs = append(p.errs, err); p.mu.Unlock() }
func (p *portEvents) last() (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.errs) == 0 {
		return 0, nil
	}
	return len(p.errs), p.errs[len(p.errs)-1]
}

func request(t *testing.T, addr, method, body string) (int, string, http.Header) {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	req, _ := http.NewRequest(method, "http://"+addr+"/review/42", strings.NewReader(body))
	req.Header.Set("Authorization", "Basic c2VjcmV0")
	req.Write(c)
	resp, err := http.ReadResponse(bufio.NewReader(c), req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func TestLocalPortBridgeAndOfflinePage(t *testing.T) {
	var gotHost, gotAuth string
	ui := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost, gotAuth = r.Host, r.Header.Get("Authorization")
		io.WriteString(w, "from the Mac")
	}))
	defer ui.Close()
	var mu sync.Mutex
	var tunnel Conn // nil: down
	setTunnel := func(c Conn) { mu.Lock(); tunnel = c; mu.Unlock() }
	refused := 0
	addr := freePort(t)
	ev := &portEvents{}
	lp := &LocalPort{Addr: addr,
		Tunnel: func() Conn { mu.Lock(); defer mu.Unlock(); return tunnel },
		Offline: func(dd bool) OfflineInfo {
			return OfflineInfo{DaemonDown: dd, State: "Offline", Since: "09:12", Cause: "the Mac <is> not reachable"}
		},
		OnListen:  ev.on,
		OnRefused: func() { mu.Lock(); refused++; mu.Unlock() },
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go lp.Run(ctx)
	waitFor(t, func() bool { n, _ := ev.last(); return n > 0 })

	// Down: GET gets the page with a refresh, the header and body of the request are not echoed.
	code, body, h := request(t, addr, "GET", "")
	if code != 503 || !strings.Contains(body, `http-equiv="refresh" content="5"`) || !strings.Contains(body, "<title>The Mac is not reachable – TidySafe</title>") || !strings.Contains(body, "<h1>The Mac is not reachable</h1>") ||
		!strings.Contains(body, "Offline since 09:12") || strings.Contains(body, "c2VjcmV0") || strings.Contains(body, "/review/42") ||
		!strings.Contains(body, "the Mac &lt;is&gt; not reachable") {
		t.Errorf("offline GET: %d %q", code, body)
	}
	if !strings.HasPrefix(h.Get("Content-Security-Policy"), "default-src 'none'; style-src 'sha256-") || h.Get("Cache-Control") != "no-store" || strings.Contains(body, "<script") || strings.Count(body, "<style>") != 1 {
		t.Errorf("offline headers %v", h)
	}
	// A POST is "not sent" and never refreshes (§20.4.5).
	code, body, _ = request(t, addr, "POST", "action=approve&version=3&csrf=abc")
	if code != 503 || strings.Contains(body, "refresh") || !strings.Contains(body, "Not sent: the Mac was not reachable. Go back and send it again.") || strings.Contains(body, "approve") {
		t.Errorf("offline POST: %d %q", code, body)
	}

	// Up, daemon refusing: the daemon-down page.
	down := newFakeConn()
	setTunnel(down)
	_, body, _ = request(t, addr, "GET", "")
	if !strings.Contains(body, "TidySafe is not running on the Mac") || refused != 1 {
		t.Errorf("daemon down: %q (refused %d)", body, refused)
	}

	// Up, the daemon does not answer at all (its replies dropped): after uiDialTimeout the
	// daemon-down page, not sshd's own timeout (C99).
	defer func(d time.Duration) { uiDialTimeout = d }(uiDialTimeout)
	uiDialTimeout = 100 * time.Millisecond
	silent := newFakeConn()
	silent.dialUI = func(ctx context.Context) (net.Conn, error) { <-ctx.Done(); return nil, ctx.Err() }
	setTunnel(silent)
	start := time.Now()
	_, body, _ = request(t, addr, "GET", "")
	if !strings.Contains(body, "TidySafe is not running on the Mac") || refused != 2 || time.Since(start) > 3*time.Second {
		t.Errorf("daemon silent: %q (refused %d, after %v)", body, refused, time.Since(start))
	}

	// Up: bytes are bridged unchanged; the browser's own credentials pass, nothing is added.
	upConn := newFakeConn()
	upConn.dialUI = func(ctx context.Context) (net.Conn, error) { return net.Dial("tcp", ui.Listener.Addr().String()) }
	setTunnel(upConn)
	code, body, _ = request(t, addr, "GET", "")
	if code != 200 || body != "from the Mac" || gotHost != addr || gotAuth != "Basic c2VjcmV0" {
		t.Errorf("bridge: %d %q host %q auth %q", code, body, gotHost, gotAuth)
	}
}

func TestLocalPortTaken(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := taken.Addr().String()
	ev := &portEvents{}
	retry := make(chan time.Time)
	lp := &LocalPort{Addr: addr, Tunnel: func() Conn { return nil }, Offline: func(bool) OfflineInfo { return OfflineInfo{} },
		OnListen: ev.on, After: func(d time.Duration) <-chan time.Time {
			if d != portRetry {
				t.Errorf("retry after %v, want 30 s", d)
			}
			return retry
		}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go lp.Run(ctx)
	waitFor(t, func() bool { n, err := ev.last(); return n == 1 && err != nil })
	taken.Close()
	retry <- time.Now()
	waitFor(t, func() bool { n, err := ev.last(); return n == 2 && err == nil })
	if code, _, _ := request(t, addr, "GET", ""); code != 503 {
		t.Errorf("after taking the port: %d", code)
	}
}

func TestLocalPortLimit(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	open := 0
	c := newFakeConn()
	c.dialUI = func(context.Context) (net.Conn, error) {
		mu.Lock()
		open++
		mu.Unlock()
		a, b := net.Pipe()
		go func() { <-release; b.Close() }()
		return a, nil
	}
	addr := freePort(t)
	ev := &portEvents{}
	lp := &LocalPort{Addr: addr, Tunnel: func() Conn { return c }, Offline: func(bool) OfflineInfo { return OfflineInfo{} }, OnListen: ev.on}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go lp.Run(ctx)
	waitFor(t, func() bool { n, _ := ev.last(); return n > 0 })
	var conns []net.Conn
	for range MaxBridged + 3 {
		cc, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, cc)
	}
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return open == MaxBridged })
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	if open != MaxBridged {
		t.Errorf("%d bridged at once, want %d", open, MaxBridged)
	}
	mu.Unlock()
	close(release) // the Mac ends the bridged connections; the browser closes its side
	for _, cc := range conns[:MaxBridged] {
		cc.Close()
	}
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return open == MaxBridged+3 })
	for _, cc := range conns[MaxBridged:] {
		cc.Close()
	}
}

// The offline page has a title and heading per state, and its CSP allows exactly its one style
// block by hash (§20.4.5, C83).
func TestOfflinePageStates(t *testing.T) {
	for _, c := range []struct {
		info    OfflineInfo
		heading string
	}{
		{OfflineInfo{State: "Connecting"}, "Connecting to the Mac…"},
		{OfflineInfo{State: "Offline", Since: "09:12"}, "The Mac is not reachable"},
		{OfflineInfo{State: "Daemon down"}, "TidySafe is not running on the Mac"},
		{OfflineInfo{DaemonDown: true, State: "Connected"}, "TidySafe is not running on the Mac"},
		{OfflineInfo{State: "Blocked", Cause: "the Mac's identity has changed"}, "Blocked: the Mac's identity has changed"},
		{OfflineInfo{State: "Error", Cause: "key not authorized on the Mac: run setup"}, "TidySafe needs attention on this PC"},
	} {
		page := OfflinePage(c.info, false)
		if !strings.Contains(page, "<title>"+html.EscapeString(c.heading)+" – TidySafe</title>") || !strings.Contains(page, "<h1>"+html.EscapeString(c.heading)+"</h1>") {
			t.Errorf("%+v: heading %q missing:\n%s", c.info, c.heading, page)
		}
		if strings.Contains(page, "setup-ssh") {
			t.Errorf("%+v names a development script", c.info)
		}
	}
	page := OfflinePage(OfflineInfo{State: "Offline"}, false)
	start, end := strings.Index(page, "<style>"), strings.Index(page, "</style>")
	style := page[start+len("<style>") : end]
	sum := sha256.Sum256([]byte(style))
	if want := "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"; offlineCSP != want {
		t.Errorf("CSP %q, want %q", offlineCSP, want)
	}
	if strings.Contains(style, "url(") || strings.Contains(style, "@import") {
		t.Error("the style block loads a resource")
	}
}
