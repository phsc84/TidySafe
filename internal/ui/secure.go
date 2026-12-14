// Package ui serves the TidySafe web interface (SPEC-webui.md, §18).
//
// secure.go is the request guard shared in design with DeskSafe
// (github.com/phsc84/DeskSafe, internal/server, SEC-3 to SEC-5): the same
// Host and Origin rules and the same response headers, so both tools behave
// alike. Authentication (Basic auth, API token, CSRF) is TidySafe-specific
// and lives in auth.go (M2).
package ui

import (
	"fmt"
	"net"
	"net/http"
	"strings"
)

// CSP is DeskSafe's Content-Security-Policy (internal/server) with one change:
// TidySafe submits forms, so form-action is 'self' instead of 'none' (§18.3).
const CSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; " +
	"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// Guard checks every request before it reaches a handler:
//   - Host must be exactly "127.0.0.1:<port>" (DNS rebinding), else 421;
//   - Origin, when present, must be "http://127.0.0.1:<port>", else 403;
//   - every response carries nosniff, the referrer policy and the CSP;
//   - responses other than static assets carry Cache-Control: no-store.
type Guard struct {
	host   string // "127.0.0.1:8484"
	origin string // "http://127.0.0.1:8484"
	static string // path prefix of immutable static assets, e.g. "/static/"
}

// NewGuard validates bind (from ui.bind) and returns a guard for it.
// Only the IPv4 loopback literal 127.0.0.1 is accepted (SPEC D2, S13).
func NewGuard(bind, staticPrefix string) (*Guard, error) {
	h, p, err := net.SplitHostPort(bind)
	if err != nil {
		return nil, fmt.Errorf("ui.bind: %w", err)
	}
	if h != "127.0.0.1" {
		return nil, fmt.Errorf("ui.bind host must be 127.0.0.1, got %q", h)
	}
	if p == "" || p == "0" {
		return nil, fmt.Errorf("ui.bind needs a fixed port, got %q", p)
	}
	host := net.JoinHostPort(h, p)
	return &Guard{host: host, origin: "http://" + host, static: staticPrefix}, nil
}

// Host returns the only accepted Host header value.
func (g *Guard) Host() string { return g.host }

// Origin returns the UI origin.
func (g *Guard) Origin() string { return g.origin }

// Wrap applies the guard to next.
func (g *Guard) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr := w.Header()
		hdr.Set("X-Content-Type-Options", "nosniff")
		// Not "no-referrer": with it browsers send "Origin: null" for every form, which is refused
		// below. Other sites get nothing either way.
		hdr.Set("Referrer-Policy", "same-origin")
		hdr.Set("Content-Security-Policy", CSP)
		if r.Host != g.host {
			http.Error(w, "misdirected request", http.StatusMisdirectedRequest)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != g.origin {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if !(g.static != "" && strings.HasPrefix(r.URL.Path, g.static)) {
			hdr.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}
