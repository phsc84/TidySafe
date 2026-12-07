package ui

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func newTestGuard(t *testing.T) http.Handler {
	t.Helper()
	g, err := NewGuard("127.0.0.1:8484", "/static/")
	if err != nil {
		t.Fatal(err)
	}
	return g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
}

func TestNewGuardRejectsNonLoopbackLiteral(t *testing.T) {
	for _, bind := range []string{"localhost:8484", "0.0.0.0:8484", "[::1]:8484", "10.10.10.10:8484", "127.0.0.1:0", "127.0.0.1", "127.0.0.2:8484"} {
		if _, err := NewGuard(bind, ""); err == nil {
			t.Errorf("%s accepted", bind)
		}
	}
}

func TestGuard(t *testing.T) {
	h := newTestGuard(t)
	cases := []struct {
		name, path, host, origin string
		want                     int
	}{
		{"ok", "/since", "127.0.0.1:8484", "", 200},
		{"same origin", "/since/seen", "127.0.0.1:8484", "http://127.0.0.1:8484", 200},
		{"localhost host", "/since", "localhost:8484", "", 421},
		{"rebinding host", "/since", "evil.example.com:8484", "", 421},
		{"wrong port", "/since", "127.0.0.1:9999", "", 421},
		{"foreign origin", "/since", "127.0.0.1:8484", "http://evil.example.com", 403},
		{"localhost origin", "/since", "127.0.0.1:8484", "http://localhost:8484", 403},
		{"null origin", "/since", "127.0.0.1:8484", "null", 403},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, c.path, nil)
		r.Host = c.host
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s: got %d, want %d", c.name, w.Code, c.want)
		}
		// Security headers are present on every response, including refusals.
		if w.Header().Get("Content-Security-Policy") != CSP || w.Header().Get("X-Content-Type-Options") != "nosniff" ||
			w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: security headers missing: %v", c.name, w.Header())
		}
	}
}

func TestCacheControl(t *testing.T) {
	h := newTestGuard(t)
	for path, want := range map[string]string{"/since": "no-store", "/static/app.3f2a.css": ""} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "127.0.0.1:8484"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if got := w.Header().Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control %q, want %q", path, got, want)
		}
	}
}
