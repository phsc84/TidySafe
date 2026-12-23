package api

import (
	"fmt"
	"net"
	"net/http"
	"strings"
)

// The request guard (SPEC-gui §18.3.1): one Host, no browser, nothing kept.

// CheckBind returns the only accepted Host for ui.bind: the IPv4 loopback literal 127.0.0.1 with a
// fixed port (SPEC D2, S13).
func CheckBind(bind string) (string, error) {
	h, p, err := net.SplitHostPort(bind)
	if err != nil {
		return "", fmt.Errorf("ui.bind: %w", err)
	}
	if h != "127.0.0.1" {
		return "", fmt.Errorf("ui.bind host must be 127.0.0.1, got %q", h)
	}
	if p == "" || p == "0" {
		return "", fmt.Errorf("ui.bind needs a fixed port, got %q", p)
	}
	return net.JoinHostPort(h, p), nil
}

// guard checks every request before it reaches a handler: another Host → 421, a browser → 403.
func guard(host string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case r.Host != host:
			w.WriteHeader(http.StatusMisdirectedRequest)
		case fromBrowser(r):
			w.WriteHeader(http.StatusForbidden)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// fromBrowser: the app never sends one of these headers, a browser at least one with every request
// a page of somebody else can make.
func fromBrowser(r *http.Request) bool {
	for name := range r.Header {
		if name == "Origin" || name == "Cookie" || strings.HasPrefix(name, "Sec-Fetch-") {
			return true
		}
	}
	return false
}
