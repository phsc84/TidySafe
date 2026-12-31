package pcapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/phsc84/tidysafe/internal/wire"
)

// Limits of §18.3.1, §18.9 and §20.4.3.
const (
	maxAnswer      = 8 << 20
	maxImage       = 32 << 20
	maxImageWidth  = 6000
	maxImageHeight = 9000
	maxText        = 4000
	maxData        = 64 << 10
	windowChannels = 4 // of the 6 at once
	readTimeout    = 20 * time.Second
	actionTimeout  = 80 * time.Second // the Mac waits 60 s for its worker, then answers 504
)

// Why the window got no answer.
var (
	ErrOffline  = errors.New("no connection to the Mac")
	ErrMacOlder = errors.New("TidySafe on the Mac is older than this app")
	ErrMacNewer = errors.New("this app is older than TidySafe on the Mac")
	// ErrLost: an action was sent, but its answer did not arrive. It may have been carried out, so it
	// is never sent again by itself (§18.3.4).
	ErrLost     = errors.New("the answer of the Mac was lost")
	ErrTooLarge = errors.New("the answer of the Mac is too large")
	ErrImage    = errors.New("this page cannot be shown")
)

// Refused is a request that the Mac refused (§18.3.4).
type Refused struct {
	Status        int
	Code, Message string
	Fields        map[string]string
}

func (e *Refused) Error() string { return fmt.Sprintf("HTTP %d %s: %s", e.Status, e.Code, e.Message) }

// Client is the window's side of the API (§18.3). It uses the live connection of the supervisor,
// never one of its own, and opens no port.
type Client struct {
	base   string
	token  func() string
	tunnel func() Conn
	tr     *http.Transport
	c      *http.Client

	mu    sync.Mutex
	hello Conn // the connection whose daemon has the right API number
}

// NewClient returns a client that dials through the connection tunnel returns at that moment.
func NewClient(tunnel func() Conn, uiAddr string, token func() string) *Client {
	c := &Client{base: "http://" + uiAddr, token: token, tunnel: tunnel}
	c.tr = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn := tunnel()
			if conn == nil {
				return nil, ErrOffline
			}
			return conn.DialUI(ctx)
		},
		Proxy:           nil, // never a proxy: the only peer is the tunnel (I17)
		MaxConnsPerHost: windowChannels,
		IdleConnTimeout: 60 * time.Second,
	}
	c.c = &http.Client{Transport: c.tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return c
}

// Close drops idle connections.
func (c *Client) Close() { c.tr.CloseIdleConnections() }

// Get asks for a page and fills v with it.
func (c *Client) Get(ctx context.Context, path string, v any) (wire.Shell, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if err := c.greet(ctx); err != nil {
		return wire.Shell{}, err
	}
	return c.exchange(ctx, http.MethodGet, path, nil, v)
}

// Post sends an action and fills v with its result. It never sends one twice: if the answer is lost,
// the error is ErrLost.
func (c *Client) Post(ctx context.Context, path string, body, v any) (wire.Shell, error) {
	ctx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	if err := c.greet(ctx); err != nil {
		return wire.Shell{}, err
	}
	return c.exchange(ctx, http.MethodPost, path, body, v)
}

// greet compares the API numbers once per connection, before the first page (§18.3.2).
func (c *Client) greet(ctx context.Context) error {
	conn := c.tunnel()
	if conn == nil {
		return ErrOffline
	}
	c.mu.Lock()
	known := c.hello == conn
	c.mu.Unlock()
	if known {
		return nil
	}
	c.Close() // channels of an earlier connection
	var h wire.Hello
	_, err := c.exchange(ctx, http.MethodGet, "/v1/hello", nil, &h)
	var no *Refused
	if errors.As(err, &no) && no.Status == http.StatusNotFound {
		return ErrMacOlder
	}
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.hello = conn
	c.mu.Unlock()
	return nil
}

func (c *Client) forget() {
	c.mu.Lock()
	c.hello = nil
	c.mu.Unlock()
}

// send does one request; the caller closes the body. sent tells whether the Mac may have got it.
func (c *Client) send(ctx context.Context, method, path string, body any) (resp *http.Response, sent bool, err error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, false, err
		}
		rd = bytes.NewReader(b)
	}
	var got atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { got.Store(true) }})
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err = c.c.Do(req)
	return resp, got.Load(), err
}

func (c *Client) exchange(ctx context.Context, method, path string, body, v any) (wire.Shell, error) {
	resp, sent, err := c.send(ctx, method, path, body)
	lost := func(err error) error {
		c.forget() // another daemon may answer next time
		if method != http.MethodGet && sent {
			return fmt.Errorf("%w: %v", ErrLost, err)
		}
		return err
	}
	if err != nil {
		return wire.Shell{}, lost(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return wire.Shell{}, c.refused(resp)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return wire.Shell{}, lost(err)
	}
	if len(b) > maxAnswer {
		return wire.Shell{}, ErrTooLarge
	}
	sh, err := decodeAnswer(b, v)
	switch {
	case errors.Is(err, ErrMacOlder) || errors.Is(err, ErrMacNewer):
		c.forget()
		return wire.Shell{}, err
	case err != nil:
		return wire.Shell{}, lost(err)
	}
	return sh, nil
}

// decodeAnswer fills v with the page of an answer and returns what stands around it, both cleaned.
func decodeAnswer(b []byte, v any) (wire.Shell, error) {
	var env wire.Envelope[json.RawMessage]
	if err := json.Unmarshal(b, &env); err != nil {
		return wire.Shell{}, fmt.Errorf("not an answer of TidySafe: %w", err)
	}
	if err := sameAPI(env.API); err != nil {
		return wire.Shell{}, err
	}
	if err := json.Unmarshal(env.Page, v); err != nil {
		return wire.Shell{}, fmt.Errorf("not an answer of TidySafe: %w", err)
	}
	Clean(v)
	Clean(&env.Shell)
	return env.Shell, nil
}

func sameAPI(n int) error {
	switch {
	case n < wire.API:
		return ErrMacOlder
	case n > wire.API:
		return ErrMacNewer
	}
	return nil
}

func (c *Client) refused(resp *http.Response) error {
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrTokenRejected
	}
	no := &Refused{Status: resp.StatusCode}
	var f wire.Failure
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err == nil && json.Unmarshal(b, &f) == nil {
		if f.API > wire.API {
			return ErrMacNewer
		}
		Clean(&f.Error)
		no.Code, no.Message, no.Fields = f.Error.Code, f.Error.Message, f.Error.Fields
	}
	return no
}

// Image asks for a page of a document. The size is read before the picture is decoded (§18.9).
func (c *Client) Image(ctx context.Context, path string) (image.Image, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if err := c.greet(ctx); err != nil {
		return nil, err
	}
	resp, _, err := c.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, c.refused(resp)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxImage+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxImage {
		return nil, ErrImage
	}
	return DecodePage(b)
}

// DecodePage decodes a page image: PNG only, at most 6,000 × 9,000 pixels.
func DecodePage(b []byte) (image.Image, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxImageWidth || cfg.Height > maxImageHeight {
		return nil, ErrImage
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, ErrImage
	}
	return img, nil
}

// Download copies a file of the Mac to w, without a limit on its size. It returns when the file was last
// changed, zero if the Mac does not say (C235).
func (c *Client) Download(ctx context.Context, path string, w io.Writer) (time.Time, error) {
	if err := c.greet(ctx); err != nil {
		return time.Time{}, err
	}
	resp, _, err := c.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return time.Time{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return time.Time{}, c.refused(resp)
	}
	changed, _ := http.ParseTime(resp.Header.Get("Last-Modified")) // zero without one
	_, err = io.Copy(w, resp.Body)
	return changed, err
}

// Clean makes every text in v, a pointer to an answer, safe to show (§18.9): control characters and
// characters that change the writing direction go, line breaks become spaces, long texts are cut. The
// data of the technical log keeps its lines.
func Clean(v any) { cleanValue(reflect.ValueOf(v), "") }

func cleanValue(v reflect.Value, field string) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			cleanValue(v.Elem(), field)
		}
	case reflect.Struct:
		if v.CanAddr() && v.Type() == reflect.TypeFor[wire.Section]() { // a value can have one entry per line
			s := v.Addr().Interface().(*wire.Section)
			s.ID, s.Title = CleanText(s.ID), CleanText(s.Title)
			for i := range s.Rows {
				text := cleanString(s.Rows[i].Text, true, maxText)
				cleanValue(v.FieldByName("Rows").Index(i), "")
				s.Rows[i].Text = text
			}
			return
		}
		logEntry := v.Type() == reflect.TypeFor[wire.LogEntry]()
		for i := range v.NumField() {
			name := ""
			if logEntry {
				name = v.Type().Field(i).Name
			}
			cleanValue(v.Field(i), name)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			cleanValue(v.Index(i), "")
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			if e := v.MapIndex(k); e.Kind() == reflect.String {
				v.SetMapIndex(k, reflect.ValueOf(CleanText(e.String())).Convert(e.Type()))
			}
		}
	case reflect.String:
		if !v.CanSet() {
			return
		}
		if field == "Data" {
			v.SetString(cleanString(v.String(), true, maxData))
			return
		}
		v.SetString(CleanText(v.String()))
	}
}

// CleanText is Clean for one text.
func CleanText(s string) string { return cleanString(s, false, maxText) }

func cleanString(s string, lines bool, most int) string {
	bad := func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == 0x2028 || r == 0x2029
	}
	if utf8.ValidString(s) && len(s) <= most && !strings.ContainsFunc(s, bad) {
		return s
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		switch {
		case lines && r == '\n':
		case r == '\n', r == '\t', r == 0x2028, r == 0x2029:
			r = ' '
		case bad(r):
			continue
		}
		if n++; n > most {
			b.WriteRune('…')
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}
