package pcapp

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/phsc84/tidysafe/internal/wire"
)

// newTestClient is a client whose tunnel leads to h; hellos counts the greetings.
func newTestClient(t *testing.T, h http.HandlerFunc) (c *Client, conn *fakeConn) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/hello" {
			fmt.Fprintf(w, `{"api":%d,"shell":{},"page":{"version":"v"}}`, wire.API)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	conn = newFakeConn()
	conn.dialUI = func(context.Context) (net.Conn, error) { return net.Dial("tcp", srv.Listener.Addr().String()) }
	c = NewClient(func() Conn { return conn }, "127.0.0.1:8484", func() string { return "ts_secret" })
	t.Cleanup(c.Close)
	return c, conn
}

func page(w http.ResponseWriter, api int, p any) {
	json.NewEncoder(w).Encode(wire.Envelope[any]{API: api, Shell: wire.Shell{Version: "v1"}, Page: p})
}

func TestClientRequests(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "127.0.0.1:8484" || r.Header.Get("Authorization") != "Bearer ts_secret" || r.Header.Get("Origin")+r.Header.Get("Cookie") != "" {
			t.Errorf("request %v %v", r.Host, r.Header)
		}
		var s wire.Seen
		if r.Method == "POST" {
			json.NewDecoder(r.Body).Decode(&s)
		}
		page(w, wire.API, wire.Done{Message: fmt.Sprintf("%s %s %d", r.Method, r.URL, s.ToSeq)})
	})
	var d wire.Done
	if sh, err := c.Get(context.Background(), "/v1/x?a=1", &d); err != nil || d.Message != "GET /v1/x?a=1 0" || sh.Version != "v1" {
		t.Errorf("%+v %+v %v", d, sh, err)
	}
	if _, err := c.Post(context.Background(), "/v1/seen", wire.Seen{ToSeq: 7}, &d); err != nil || d.Message != "POST /v1/seen 7" {
		t.Errorf("%+v %v", d, err)
	}
}

func TestClientRefusals(t *testing.T) {
	status := 409
	body := `{"api":1,"error":{"code":"conflict","message":"Changed.\u202e","fields":{"date":"x"}}}`
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status); fmt.Fprint(w, body) })
	var d wire.Done
	_, err := c.Post(context.Background(), "/v1/seen", wire.Seen{}, &d)
	var no *Refused
	if !errors.As(err, &no) || no.Status != 409 || no.Code != wire.CodeConflict || no.Message != "Changed." || no.Fields["date"] != "x" {
		t.Errorf("%#v", err)
	}
	status, body = 401, ""
	if _, err := c.Get(context.Background(), "/v1/x", &d); !errors.Is(err, ErrTokenRejected) {
		t.Errorf("401: %v", err)
	}
	status, body = 500, "<html>"
	if _, err := c.Get(context.Background(), "/v1/x", &d); !errors.As(err, &no) || no.Status != 500 || no.Code != "" {
		t.Errorf("500: %v", err)
	}
}

// Another API number, and a Mac from before the API.
func TestClientVersions(t *testing.T) {
	api := wire.API - 1
	c, conn := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { page(w, api, wire.Done{}) })
	var d wire.Done
	if _, err := c.Get(context.Background(), "/v1/x", &d); !errors.Is(err, ErrMacOlder) {
		t.Errorf("older: %v", err)
	}
	api = wire.API + 1
	if _, err := c.Get(context.Background(), "/v1/x", &d); !errors.Is(err, ErrMacNewer) {
		t.Errorf("newer: %v", err)
	}
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	c.Close()
	c.forget()
	conn.dialUI = func(context.Context) (net.Conn, error) { return net.Dial("tcp", old.Listener.Addr().String()) }
	if _, err := c.Get(context.Background(), "/v1/x", &d); !errors.Is(err, ErrMacOlder) {
		t.Errorf("before the API: %v", err)
	}
	// One from before C137 asks for the password of its web pages.
	basic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", "Basic")
		w.WriteHeader(401)
	}))
	defer basic.Close()
	c.Close()
	c.forget()
	conn.dialUI = func(context.Context) (net.Conn, error) { return net.Dial("tcp", basic.Listener.Addr().String()) }
	if _, err := c.Get(context.Background(), "/v1/x", &d); !errors.Is(err, ErrMacOlder) {
		t.Errorf("before the tokens: %v", err)
	}
}

// The tunnel ends before, while and after the Mac handles a request: an action is sent once at most,
// and only when the Mac may have got it, its answer counts as lost.
func TestClientNeverSendsAnActionTwice(t *testing.T) {
	var got atomic.Int32
	cut := func(w http.ResponseWriter, r *http.Request) {
		got.Add(1)
		c, _, _ := w.(http.Hijacker).Hijack()
		c.Close()
	}
	half := func(w http.ResponseWriter, r *http.Request) {
		got.Add(1)
		w.Header().Set("Content-Length", "500")
		fmt.Fprint(w, `{"api":1,`)
	}
	strange := func(w http.ResponseWriter, r *http.Request) { got.Add(1); fmt.Fprint(w, "hello") }
	for i, h := range []http.HandlerFunc{cut, half, strange} {
		got.Store(0)
		c, _ := newTestClient(t, h)
		var d wire.Done
		if _, err := c.Post(context.Background(), "/v1/seen", wire.Seen{}, &d); !errors.Is(err, ErrLost) || got.Load() != 1 {
			t.Errorf("%d: %v after %d requests", i, err, got.Load())
		}
		if _, err := c.Get(context.Background(), "/v1/x", &d); err == nil || errors.Is(err, ErrLost) {
			t.Errorf("%d: a page is not an action: %v", i, err)
		}
	}
	got.Store(0)
	c, conn := newTestClient(t, cut)
	conn.dialUI = nil // the daemon does not accept the connection
	if _, err := c.Post(context.Background(), "/v1/seen", wire.Seen{}, &wire.Done{}); !errors.Is(err, ErrDaemonDown) || errors.Is(err, ErrLost) || got.Load() != 0 {
		t.Errorf("not sent: %v", err)
	}
	c.tunnel = func() Conn { return nil }
	if _, err := c.Post(context.Background(), "/v1/seen", wire.Seen{}, &wire.Done{}); !errors.Is(err, ErrOffline) {
		t.Errorf("offline: %v", err)
	}
}

func TestClientLimits(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/file" {
			w.Write(make([]byte, 100))
			return
		}
		page(w, wire.API, wire.Done{Message: strings.Repeat("x", maxAnswer)})
	})
	if _, err := c.Get(context.Background(), "/v1/x", &wire.Done{}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("%v", err)
	}
	var b bytes.Buffer
	if err := c.Download(context.Background(), "/v1/file", &b); err != nil || b.Len() != 100 {
		t.Errorf("%d %v", b.Len(), err)
	}
}

func TestClean(t *testing.T) {
	const hostile = "a\r\nb\x00\x1b[31m\u202efdp.exe\u2066\u200e <a href=x>&\u2028c"
	d := wire.Document{Name: hostile, Place: &wire.Place{File: hostile}, Open: []string{hostile},
		Events: []wire.LogEntry{{Text: hostile, Data: "{\n  \"x\": 1\r\n}\u202e"}}}
	Clean(&d)
	const want = "a b[31mfdp.exe <a href=x>& c"
	if d.Name != want || d.Place.File != want || d.Open[0] != want || d.Events[0].Text != want || d.Events[0].Data != "{\n  \"x\": 1\n}" {
		t.Errorf("%q %q", d.Name, d.Events[0].Data)
	}
	p := wire.Preview{Fields: map[string]string{"date": hostile}}
	Clean(&p)
	if p.Fields["date"] != want {
		t.Errorf("%q", p.Fields["date"])
	}
	if s := CleanText(strings.Repeat("ä", 10000)); utf8.RuneCountInString(s) != maxText+1 || !strings.HasSuffix(s, "…") {
		t.Errorf("%d", utf8.RuneCountInString(s))
	}
}

func FuzzClean(f *testing.F) {
	f.Add("a\u202e\n\xff")
	f.Fuzz(func(t *testing.T, s string) {
		c := CleanText(s)
		if !utf8.ValidString(c) || strings.ContainsAny(c, "\r\n\t\x00\u202e\u2066") || utf8.RuneCountInString(c) > maxText+1 {
			t.Errorf("%q → %q", s, c)
		}
	})
}

// Whatever answers, the window gets clean text or an error.
func FuzzDecodeAnswer(f *testing.F) {
	f.Add(`{"api":1,"shell":{"version":"v"},"page":{"rows":[{"name":"a\u202eb"}],"problem":"x\n"}}`)
	f.Add(`{"api":1,"shell":{},"page":null}`)
	f.Fuzz(func(t *testing.T, s string) {
		for _, v := range []any{new(wire.Dashboard), new(wire.Waiting), new(wire.Documents), new(wire.Document), new(wire.Log), new(wire.Rules), new(wire.Settings), new(wire.Done)} {
			sh, err := decodeAnswer([]byte(s), v)
			if err != nil {
				continue
			}
			if sh.Version != CleanText(sh.Version) {
				t.Errorf("version %q", sh.Version)
			}
			if d, ok := v.(*wire.Documents); ok {
				for _, r := range d.Rows {
					if r.Name != CleanText(r.Name) {
						t.Errorf("name %q", r.Name)
					}
				}
			}
		}
	})
}

func TestDecodePage(t *testing.T) {
	var ok bytes.Buffer
	png.Encode(&ok, image.NewGray(image.Rect(0, 0, 30, 40)))
	if img, err := DecodePage(ok.Bytes()); err != nil || img.Bounds().Dy() != 40 {
		t.Errorf("%v", err)
	}
	// sized replaces the size in the header, with a right checksum.
	sized := func(w, h uint32) []byte {
		b := slices.Clone(ok.Bytes())
		binary.BigEndian.PutUint32(b[16:], w)
		binary.BigEndian.PutUint32(b[20:], h)
		binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
		return b
	}
	for name, b := range map[string][]byte{"cut off": ok.Bytes()[:ok.Len()-20], "too high": sized(1, 100000), "too wide": sized(6001, 1),
		"wrong size": sized(300, 400), "not PNG": []byte("GIF89a"), "empty": nil} {
		if _, err := DecodePage(b); !errors.Is(err, ErrImage) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLinkAndWatch(t *testing.T) {
	h := newHarness(t)
	var calls atomic.Int32
	h.app.Watch(func() { calls.Add(1) })
	if l := h.app.Link(); l.State != LinkConnecting {
		t.Errorf("%+v", l)
	}
	h.up()
	if l := h.app.Link(); l.State != LinkUp || l.Tail != 100 || calls.Load() == 0 {
		t.Errorf("%+v, %d calls", l, calls.Load())
	}
	h.app.OnDown(ErrUnreachable)
	if l := h.app.Link(); l.State != LinkOffline || !l.Since.Equal(h.clk.Now()) {
		t.Errorf("%+v", l)
	}
	h.app.OnDown(ErrHostKey)
	if l := h.app.Link(); l.State != LinkBlocked || l.Cause == "" {
		t.Errorf("%+v", l)
	}
	h.app.OnDown(ErrAuth)
	if l := h.app.Link(); l.State != LinkError {
		t.Errorf("%+v", l)
	}
	n := calls.Load()
	h.app.refresh()
	if calls.Load() != n {
		t.Error("called without a change")
	}
}

func TestWindowState(t *testing.T) {
	h := newHarness(t)
	h.app.SetPlace(WindowPlace{X: 1, Width: 900, Height: 700})
	if _, ok := LoadState(h.app.Files.State()); ok {
		t.Error("state.json without last_seq: the whole journal would look new")
	}
	h.up()
	h.app.SetColumns("waiting", []int{100, 200})
	s, ok := LoadState(h.app.Files.State())
	if !ok || s.LastSeq != 100 || s.Window == nil || s.Window.Width != 900 || !slices.Equal(h.app.Columns("waiting", 2), []int{100, 200}) {
		t.Errorf("%+v", s)
	}
	if h.app.Columns("waiting", 3) != nil || h.app.Columns("other", 2) != nil {
		t.Error("widths of another table")
	}
	h.app.SetColumns("waiting", []int{100, 2_000_000})
	if h.app.Columns("waiting", 2) != nil {
		t.Error("implausible widths")
	}
	h.app.SetColumns("waiting", nil)
	if s, _ := LoadState(h.app.Files.State()); len(s.Columns) != 0 {
		t.Errorf("%+v", s.Columns)
	}
}
