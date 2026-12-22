package pcapp

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// MaxBridged is the number of browser connections served at once (§20.4.3); further ones wait.
const MaxBridged = 32

const portRetry = 30 * time.Second

// OfflineInfo is what the offline page shows (§20.4.5).
type OfflineInfo struct {
	DaemonDown bool   // "TidySafe is not running on the Mac" instead of "connecting"
	State      string // e.g. "Offline"
	Since      string // e.g. "09:12"; empty if not known
	Cause      string // e.g. "the Mac is not reachable"
}

// LocalPort listens on 127.0.0.1:<ui port> for the app's whole life (§20.4.3). Each connection is
// bridged into the tunnel (direct-tcpip), byte for byte and never parsed or logged; while the
// tunnel is down or the daemon refuses, the connection gets the offline page.
type LocalPort struct {
	Addr string
	// Tunnel returns the live connection or nil.
	Tunnel func() Conn
	// Offline describes the state for the offline page; daemonDown is set when the open was refused.
	Offline func(daemonDown bool) OfflineInfo
	// OnListen reports nil once listening, or the error while the port is taken.
	OnListen func(error)
	// OnRefused is called when the daemon refused a bridged connection (feeds *Daemon down*).
	OnRefused func()
	// Listen and After are net.Listen and time.After; tests replace them.
	Listen func(network, addr string) (net.Listener, error)
	After  func(time.Duration) <-chan time.Time
	// DialTimeout bounds the wait for the daemon through the tunnel (C99); 0 = uiDialTimeout.
	DialTimeout time.Duration
}

// Run listens until ctx ends, retrying every 30 s while the port is taken.
func (lp *LocalPort) Run(ctx context.Context) {
	listen, after := lp.Listen, lp.After
	if listen == nil {
		listen = net.Listen
	}
	if after == nil {
		after = time.After
	}
	for ctx.Err() == nil {
		ln, err := listen("tcp", lp.Addr)
		if err != nil {
			lp.OnListen(err)
			select {
			case <-ctx.Done():
				return
			case <-after(portRetry):
			}
			continue
		}
		lp.OnListen(nil)
		lp.serve(ctx, ln)
	}
}

func (lp *LocalPort) serve(ctx context.Context, ln net.Listener) {
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	defer ln.Close()
	slots := make(chan struct{}, MaxBridged)
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return // relisten
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			c.Close()
			return
		}
		go func() {
			defer func() { <-slots }()
			lp.handle(ctx, c)
		}()
	}
}

const uiDialTimeout = 5 * time.Second

func (lp *LocalPort) handle(ctx context.Context, c net.Conn) {
	defer c.Close()
	refused := false
	if t := lp.Tunnel(); t != nil {
		// The daemon answers on the Mac within milliseconds; with the tunnel up, no answer in time
		// means it does not run or its replies are dropped, and the window gets the page that says so
		// instead of waiting for sshd's own timeout (C99).
		dctx, cancel := context.WithTimeout(ctx, cmp.Or(lp.DialTimeout, uiDialTimeout))
		up, err := t.DialUI(dctx)
		timedOut := dctx.Err() == context.DeadlineExceeded && ctx.Err() == nil
		cancel()
		if err == nil {
			bridge(c, up)
			return
		}
		if errors.Is(err, ErrDaemonDown) || timedOut {
			refused = true
			if lp.OnRefused != nil {
				lp.OnRefused()
			}
		}
	}
	ServeOffline(c, lp.Offline(refused))
}

// bridge copies both ways until both directions are done or one fails.
func bridge(a, b net.Conn) {
	defer b.Close()
	errc := make(chan error, 2)
	cp := func(dst, src net.Conn) {
		_, err := io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok && err == nil {
			cw.CloseWrite()
		} else {
			dst.Close()
			src.Close()
		}
		errc <- err
	}
	go cp(b, a)
	go cp(a, b)
	if err := <-errc; err != nil {
		a.Close()
		b.Close()
	}
	<-errc
}

// ServeOffline answers one request with 503 and the offline page (§20.4.5). The request line is
// read only for its method; headers and body are discarded, never logged.
func ServeOffline(c net.Conn, info OfflineInfo) {
	c.SetDeadline(time.Now().Add(10 * time.Second)) // I/O deadline
	method := http.MethodGet
	if req, err := http.ReadRequest(bufio.NewReader(io.LimitReader(c, 1<<20))); err == nil {
		method = req.Method
		io.Copy(io.Discard, io.LimitReader(req.Body, 10<<20))
	}
	page := OfflinePage(info, method != http.MethodGet && method != http.MethodHead)
	var b strings.Builder
	b.WriteString("HTTP/1.1 503 Service Unavailable\r\n")
	b.WriteString("Content-Type: text/html; charset=utf-8\r\n")
	b.WriteString("Content-Security-Policy: " + offlineCSP + "\r\n")
	b.WriteString("Cache-Control: no-store\r\n")
	b.WriteString("X-Content-Type-Options: nosniff\r\n")
	b.WriteString("Referrer-Policy: no-referrer\r\n")
	fmt.Fprintf(&b, "Content-Length: %d\r\n", len(page))
	b.WriteString("Connection: close\r\n\r\n")
	if method != http.MethodHead {
		b.WriteString(page)
	}
	io.WriteString(c, b.String())
}

// offlineStyle is the offline page's one style block, in the look of the web UI (§18.7: the same
// color tokens, Segoe UI Variable, card and spacing). The CSP allows exactly this block by its
// hash, so the page stays without any other style, script or resource (§20.4.5, C83).
const offlineStyle = `:root{--text:#1B2026;--text-2:#5A6572;--surface:#FFFFFF;--surface-alt:#F0F2F5;--lines:#D8DCE2;--error:#B3261E;--error-back:#FBE6E4;--radius:8px;--font:"Segoe UI Variable Text","Segoe UI",system-ui,sans-serif;color-scheme:light}
*{box-sizing:border-box}
body{margin:0;padding:32px 18px;font:13px/1.4 var(--font);color:var(--text);background:var(--surface-alt)}
main{max-width:560px;margin:0 auto;padding:18px 20px;background:var(--surface);border:1px solid var(--lines);border-radius:var(--radius)}
h1{font-size:20px;font-weight:600;margin:0 0 12px}
p{margin:0 0 8px}
.state{color:var(--text-2)}
.warn{padding:10px 12px;border:1px solid;border-radius:4px;color:var(--error);background:var(--error-back)}
.hint{margin:12px 0 0;color:var(--text-2);font-size:12px}
@media (forced-colors:active){main{border-color:CanvasText}.warn{forced-color-adjust:auto}}`

// offlineCSP allows the style block by its hash and nothing else.
var offlineCSP = func() string {
	sum := sha256.Sum256([]byte(offlineStyle))
	return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

// offlineText is the heading and what to do, per state (§20.4.5, C83).
func offlineText(info OfflineInfo) (heading, todo string) {
	switch {
	case info.DaemonDown || info.State == "Daemon down":
		return "TidySafe is not running on the Mac", "The Mac is reachable, but TidySafe there does not answer. It is restarted by itself; this window shows TidySafe again as soon as it answers."
	case info.State == "Blocked":
		return "Blocked: the Mac's identity has changed", "If the Mac was reinstalled or replaced, run setup (tidysafe-pc.exe setup): it shows the new fingerprint and asks. Otherwise do not connect: someone may be between this PC and the Mac."
	case info.State == "Error":
		return "TidySafe needs attention on this PC", "The tray icon's tooltip and app.log name the cause."
	case info.State == "Offline":
		return "The Mac is not reachable", "Check that the Mac is on and on the network. TidySafe keeps trying by itself."
	}
	return "Connecting to the Mac…", "TidySafe is connecting; this takes a few seconds."
}

// OfflinePage is the static page: the same for every path, no request data, no scripts and no
// external resources; its title and heading follow the state. A GET page refreshes every 5 s so
// the open window recovers by itself; the page for any other method says the request was not sent
// and never refreshes, so a review decision is never resubmitted unseen (§20.4.5).
func OfflinePage(info OfflineInfo, notSent bool) string {
	heading, todo := offlineText(info)
	esc := html.EscapeString
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html lang=\"en\" translate=\"no\"><head><meta charset=\"utf-8\"><meta name=\"google\" content=\"notranslate\">")
	if !notSent {
		b.WriteString(`<meta http-equiv="refresh" content="5">`)
	}
	b.WriteString("<title>" + esc(heading) + " – TidySafe</title>\n<style>" + offlineStyle + "</style></head>\n<body><main>\n")
	b.WriteString("<h1>" + esc(heading) + "</h1>\n")
	if notSent {
		b.WriteString("<p class=\"warn\">Not sent: the Mac was not reachable. Go back and send it again.</p>\n")
	}
	state := info.State
	if info.Since != "" {
		state += " since " + info.Since
	}
	if state != "" {
		b.WriteString("<p class=\"state\">" + esc(state) + "</p>\n")
	}
	if info.Cause != "" {
		b.WriteString("<p>Cause: " + esc(info.Cause) + "</p>\n")
	}
	b.WriteString("<p>" + esc(todo) + "</p>\n")
	if !notSent {
		b.WriteString("<p class=\"hint\">This page reloads by itself.</p>\n")
	}
	b.WriteString("</main></body></html>\n")
	return b.String()
}
