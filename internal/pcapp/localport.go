package pcapp

import (
	"bufio"
	"context"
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

func (lp *LocalPort) handle(ctx context.Context, c net.Conn) {
	defer c.Close()
	refused := false
	if t := lp.Tunnel(); t != nil {
		dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		up, err := t.DialUI(dctx)
		cancel()
		if err == nil {
			bridge(c, up)
			return
		}
		if errors.Is(err, ErrDaemonDown) {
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
	b.WriteString("Content-Security-Policy: default-src 'none'\r\n")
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

// OfflinePage is the static page: the same for every path, no request data, no scripts, styles or
// external resources. A GET page refreshes every 5 s so the open window recovers by itself; the
// page for any other method says the request was not sent and never refreshes, so a review
// decision is never resubmitted unseen (§20.4.5).
func OfflinePage(info OfflineInfo, notSent bool) string {
	heading := "TidySafe — connecting to the Mac…"
	if info.DaemonDown {
		heading = "TidySafe is not running on the Mac"
	}
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html lang=\"en\"><head><meta charset=\"utf-8\">")
	if !notSent {
		b.WriteString(`<meta http-equiv="refresh" content="5">`)
	}
	b.WriteString("<title>TidySafe</title></head><body>\n")
	if notSent {
		b.WriteString("<h1>Not sent</h1>\n<p>Not sent: the Mac was not reachable. Go back and send it again.</p>\n")
	} else {
		b.WriteString("<h1>" + html.EscapeString(heading) + "</h1>\n")
	}
	state := info.State
	if info.Since != "" {
		state += " since " + info.Since
	}
	if state != "" {
		b.WriteString("<p>State: " + html.EscapeString(state) + "</p>\n")
	}
	if info.Cause != "" {
		b.WriteString("<p>Cause: " + html.EscapeString(info.Cause) + "</p>\n")
	}
	if !notSent {
		b.WriteString("<p>This page reloads by itself.</p>\n")
	}
	b.WriteString("</body></html>\n")
	return b.String()
}
