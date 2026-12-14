package ui

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/secrets"
)

// Basic auth, CSRF tokens and the flash cookie (§18.2, §18.3).

const (
	authCacheFor   = 10 * time.Minute
	failWindow     = 5 * time.Minute
	failsForDelay  = 5
	failDelay      = 2 * time.Second
	flashCookie    = "ts_flash"
	flashLifetime  = time.Minute
	csrfField      = "csrf"
	maxFormBytes   = 64 << 10
	authRealm      = `Basic realm="TidySafe", charset="UTF-8"`
	csrfDateFormat = "2006-01-02"
)

// newKey returns a random key that lives as long as the process.
func newKey() []byte {
	k := make([]byte, 32)
	rand.Read(k) // never fails (crypto/rand)
	return k
}

// mac is the HMAC-SHA256 over parts, separated by NUL.
func mac(key []byte, parts ...string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(strings.Join(parts, "\x00")))
	return m.Sum(nil)
}

// basicAuth checks the UI password. bcrypt is slow on purpose, so a correct password is
// remembered for 10 minutes: only its HMAC, bound to the stored hash, so that a new password
// replaces the old one at once.
type basicAuth struct {
	clk   clock.Clock
	load  func() (*secrets.File, error)
	sleep func(context.Context, time.Duration) error
	key   []byte
	turn  chan struct{} // one bcrypt check at a time: parallel attempts cannot avoid the delay

	mu    sync.Mutex
	known map[string]time.Time // HMAC of accepted credentials → valid until
	fails []time.Time

	hash   func(*secrets.File) string
	verify func(f *secrets.File, pw string) bool
}

func newBasicAuth(clk clock.Clock, load func() (*secrets.File, error)) *basicAuth {
	return &basicAuth{clk: clk, load: load, sleep: sleepCtx, key: newKey(), turn: make(chan struct{}, 1), known: map[string]time.Time{},
		hash: func(f *secrets.File) string { return f.UIPasswordBcrypt }, verify: func(f *secrets.File, pw string) bool { return f.PasswordOK([]byte(pw)) }}
}

// newTokenAuth checks the API token with the same cache and delay (§18.3).
func newTokenAuth(clk clock.Clock, load func() (*secrets.File, error)) *basicAuth {
	a := newBasicAuth(clk, load)
	a.hash = func(f *secrets.File) string { return f.APITokenBcrypt }
	a.verify = func(f *secrets.File, token string) bool { return f.TokenOK(token) }
	return a
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// check reports whether user and pw are the configured user and the stored password.
func (a *basicAuth) check(ctx context.Context, wantUser, user, pw string) (bool, error) {
	f, err := a.load()
	if err != nil {
		return false, err
	}
	id := string(mac(a.key, wantUser, user, pw, a.hash(f)))
	if a.remembered(id) {
		return true, nil
	}
	select {
	case a.turn <- struct{}{}:
		defer func() { <-a.turn }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	if a.remembered(id) { // the same browser's parallel requests
		return true, nil
	}
	if a.slow() {
		if err := a.sleep(ctx, failDelay); err != nil {
			return false, err
		}
	}
	userOK := hmac.Equal(mac(a.key, user), mac(a.key, wantUser))
	ok := a.verify(f, pw) && userOK // the password is always checked: same time for a wrong user
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.clk.Now()
	if !ok {
		a.fails = append(a.fails, now)
		return false, nil
	}
	a.fails = nil
	for k, until := range a.known {
		if !now.Before(until) {
			delete(a.known, k)
		}
	}
	a.known[id] = now.Add(authCacheFor)
	return true, nil
}

func (a *basicAuth) remembered(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.clk.Now().Before(a.known[id])
}

// slow: at least 5 failures within the last 5 minutes.
func (a *basicAuth) slow() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cut := a.clk.Now().Add(-failWindow)
	for len(a.fails) > 0 && a.fails[0].Before(cut) {
		a.fails = a.fails[1:]
	}
	return len(a.fails) >= failsForDelay
}

// csrfToken is the token of a form: base64url(HMAC(k, user|path|day)) (§18.3).
func (s *Server) csrfToken(user, path string, day time.Time) string {
	return base64.RawURLEncoding.EncodeToString(mac(s.key, "csrf", user, path, day.UTC().Format(csrfDateFormat)))
}

// csrfOK accepts today's and yesterday's token for the request's path.
func (s *Server) csrfOK(r *http.Request, user string) bool {
	got := []byte(r.PostFormValue(csrfField))
	now := s.clk.Now()
	return hmac.Equal(got, []byte(s.csrfToken(user, r.URL.Path, now))) ||
		hmac.Equal(got, []byte(s.csrfToken(user, r.URL.Path, now.AddDate(0, 0, -1))))
}

// flash is the message shown once after a redirect (Post/Redirect/Get).
type flash struct {
	Error bool      `json:"e"`
	Text  string    `json:"t"`
	Until time.Time `json:"u"`
}

// redirect answers a successful POST: 303 to path (a fixed path of this UI) with a message.
func (s *Server) redirect(w http.ResponseWriter, r *http.Request, path, text string) {
	s.redirectWith(w, r, path, flash{Text: text})
}

func (s *Server) redirectWith(w http.ResponseWriter, r *http.Request, path string, f flash) {
	f.Until = s.clk.Now().Add(flashLifetime)
	b, _ := json.Marshal(f)
	v := base64.RawURLEncoding.EncodeToString(b)
	sig := base64.RawURLEncoding.EncodeToString(mac(s.key, "flash", v))
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Value: v + "." + sig, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(flashLifetime.Seconds())})
	http.Redirect(w, r, path, http.StatusSeeOther)
}

// takeFlash returns the message of the request's flash cookie and removes the cookie.
func (s *Server) takeFlash(w http.ResponseWriter, r *http.Request) *flash {
	c, err := r.Cookie(flashCookie)
	if err != nil {
		return nil
	}
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	v, sig, _ := strings.Cut(c.Value, ".")
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, mac(s.key, "flash", v)) {
		return nil
	}
	var f flash
	b, _ := base64.RawURLEncoding.DecodeString(v)
	if json.Unmarshal(b, &f) != nil || s.clk.Now().After(f.Until) {
		return nil
	}
	return &f
}
