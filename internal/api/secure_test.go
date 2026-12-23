package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckBind(t *testing.T) {
	for _, bind := range []string{"localhost:8484", "0.0.0.0:8484", "[::1]:8484", "10.10.10.10:8484", "127.0.0.1:0", "127.0.0.1", "127.0.0.2:8484"} {
		if _, err := CheckBind(bind); err == nil {
			t.Errorf("%s accepted", bind)
		}
	}
	if h, err := CheckBind("127.0.0.1:8484"); err != nil || h != "127.0.0.1:8484" {
		t.Errorf("%s %v", h, err)
	}
}

// Another Host (DNS rebinding) and every browser are refused, whatever the address; refusals carry
// the same headers.
func TestGuard(t *testing.T) {
	h := guard("127.0.0.1:8484", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	for _, c := range []struct {
		name, host, header, value string
		want                      int
	}{
		{"the app", "127.0.0.1:8484", "", "", 200},
		{"localhost", "localhost:8484", "", "", 421},
		{"rebinding", "evil.example.com:8484", "", "", 421},
		{"other port", "127.0.0.1:9999", "", "", 421},
		{"own origin", "127.0.0.1:8484", "Origin", "http://127.0.0.1:8484", 403},
		{"null origin", "127.0.0.1:8484", "Origin", "null", 403},
		{"cookie", "127.0.0.1:8484", "Cookie", "a=b", 403},
		{"navigation", "127.0.0.1:8484", "Sec-Fetch-Site", "none", 403},
		{"fetch", "127.0.0.1:8484", "Sec-Fetch-Mode", "cors", 403},
	} {
		r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		r.Host = c.host
		if c.header != "" {
			r.Header.Set(c.header, c.value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want || c.want != 200 && w.Body.Len() != 0 {
			t.Errorf("%s: %d %q, want %d", c.name, w.Code, w.Body, c.want)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %v", c.name, w.Header())
		}
	}
}
