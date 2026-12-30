package pcapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/wire"
)

type fakeShell struct {
	mu       sync.Mutex
	icon     Icon
	tooltip  string
	balloons []string // notifications shown as toasts, "title | text"
	kinds    []Kind
	toastErr error    // Toast's answer when set
	fallback []string // notifications shown as balloons
	alerts   []string
	opened   []bool // OpenWindow's argument each time
}

func (f *fakeShell) SetIcon(i Icon, tip string) {
	f.mu.Lock()
	f.icon, f.tooltip = i, tip
	f.mu.Unlock()
}
func (f *fakeShell) Toast(k Kind, title, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.toastErr != nil {
		return f.toastErr
	}
	f.balloons = append(f.balloons, title+" | "+text)
	f.kinds = append(f.kinds, k)
	return nil
}
func (f *fakeShell) Balloon(title, text string) {
	f.mu.Lock()
	f.fallback = append(f.fallback, title+" | "+text)
	f.mu.Unlock()
}
func (f *fakeShell) Alert(text string) { f.mu.Lock(); f.alerts = append(f.alerts, text); f.mu.Unlock() }
func (f *fakeShell) OpenWindow(dashboard bool) {
	f.mu.Lock()
	f.opened = append(f.opened, dashboard)
	f.mu.Unlock()
}

// take returns and clears the toasts shown so far.
func (f *fakeShell) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.balloons
	f.balloons = nil
	return b
}

func (f *fakeShell) state() (Icon, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.icon, f.tooltip
}

// fakeDaemon answers /v1/summary and /v1/anchor like the daemon (§20.7.3, §20.5).
type fakeDaemon struct {
	mu      sync.Mutex
	status  int // != 0: answer every summary with it
	summary wire.Summary
	afters  []string
	anchors map[int64]string
	tail    int64
	auth    []string
	token   string // != "": the only one it knows
	older   bool   // from before the API
}

func (d *fakeDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.Host != "127.0.0.1:8484" {
		w.WriteHeader(421)
		return
	}
	switch r.URL.Path {
	case "/v1/summary":
		d.auth = append(d.auth, r.Header.Get("Authorization"))
		if r.URL.Query().Has("after") {
			d.afters = append(d.afters, r.URL.Query().Get("after"))
		} else {
			d.afters = append(d.afters, "-")
		}
		if d.older {
			w.WriteHeader(404)
			return
		}
		if d.token != "" && r.Header.Get("Authorization") != "Bearer "+d.token {
			w.WriteHeader(401)
			return
		}
		if d.status != 0 {
			w.WriteHeader(d.status)
			return
		}
		s := d.summary
		s.Tail = d.tail
		if s.API == 0 {
			s.API = wire.API
		}
		if s.Attention == nil {
			s.Attention = []wire.SummaryAttention{}
		}
		json.NewEncoder(w).Encode(s)
		d.summary.Counts = wire.Counts{} // counted once
	case "/v1/anchor":
		seq := d.tail
		if q := r.URL.Query().Get("seq"); q != "" {
			fmt.Sscan(q, &seq)
		}
		h, ok := d.anchors[seq]
		if !ok {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(wire.Anchor{Seq: seq, Hash: h, TS: "2026-12-04T13:31:08.000Z"})
	default:
		http.NotFound(w, r)
	}
}

func (d *fakeDaemon) set(f func(d *fakeDaemon)) { d.mu.Lock(); f(d); d.mu.Unlock() }

func hash(n int) string { return strings.Repeat(fmt.Sprintf("%x", n%16), 64) }

type harness struct {
	t      *testing.T
	app    *App
	shell  *fakeShell
	clk    *clock.Fake
	daemon *fakeDaemon
	conn   *fakeConn
	ctx    context.Context
	token  string // in token.dpapi
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	d := &fakeDaemon{tail: 100, anchors: map[int64]string{100: hash(100)}}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	conn := newFakeConn()
	conn.dialUI = func(context.Context) (net.Conn, error) { return net.Dial("tcp", srv.Listener.Addr().String()) }
	clk := clock.NewFake(time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local))
	shell := &fakeShell{}
	h := &harness{t: t, shell: shell, clk: clk, daemon: d, conn: conn, ctx: context.Background(), token: "ts_" + strings.Repeat("x", 24)}
	cfg := DefaultConfig()
	cfg.Host, cfg.HostKey = "10.10.10.10", testHostKeyLine(t)
	h.app = &App{Cfg: cfg, Files: Files{Dir: t.TempDir()}, LoadToken: func() (string, error) { return h.token, nil }, Clock: clk,
		Log: slog.New(slog.NewTextHandler(testWriter{t}, nil)), Shell: shell}
	h.app.Init()
	return h
}

// up connects and waits until the anchor check and the first poll are done.
func (h *harness) up() {
	h.t.Helper()
	h.app.OnUp(h.conn)
	waitFor(h.t, func() bool {
		h.app.mu.Lock()
		defer h.app.mu.Unlock()
		return h.app.lastPollAt.Equal(h.clk.Now()) && !h.app.polling
	})
	h.app.refresh() // the poll's own refresh may still be on its way to the shell
}

func (h *harness) poll() {
	h.app.Poll(h.ctx)
}

func TestAppFirstRunThenSummaries(t *testing.T) {
	h := newHarness(t)
	h.up()
	if got := h.daemon.afters; len(got) != 1 || got[0] != "-" {
		t.Fatalf("first run must ask without after, got %v", got)
	}
	if b := h.shell.take(); len(b) != 0 {
		t.Errorf("first run shows nothing, got %v", b)
	}
	if !strings.HasPrefix(h.daemon.auth[0], "Bearer ts_") {
		t.Errorf("token not sent: %v", h.daemon.auth)
	}
	if icon, tip := h.shell.state(); icon != IconConnected || tip != "TidySafe — connected" {
		t.Errorf("state %v %q", icon, tip)
	}
	st, ok := LoadState(h.app.Files.State())
	if !ok || st.LastSeq != 100 {
		t.Fatalf("state.json %+v", st)
	}

	h.daemon.set(func(d *fakeDaemon) {
		d.tail = 110
		d.summary.Counts = wire.Counts{FiledRule: 2, FiledArchive: 1, Review: 1}
		d.summary.Attention = []wire.SummaryAttention{{Kind: "review_open", Severity: "info", Count: 1}}
	})
	h.clk.Advance(2 * time.Minute)
	h.poll()
	b := h.shell.take()
	if len(b) != 1 || b[0] != "TidySafe: 3 filed · 1 to review | 2 by rule, 1 like earlier documents" {
		t.Errorf("summary balloon %v", b)
	}
	if h.daemon.afters[1] != "100" {
		t.Errorf("after %v", h.daemon.afters)
	}
	if _, tip := h.shell.state(); tip != "TidySafe — connected · 1 to review" {
		t.Errorf("tooltip %q", tip)
	}
	// Within notify_min_interval the counts accumulate until shown.
	h.daemon.set(func(d *fakeDaemon) { d.tail = 111; d.summary.Counts = wire.Counts{FiledUser: 1} })
	h.clk.Advance(2 * time.Minute)
	h.poll()
	h.daemon.set(func(d *fakeDaemon) { d.tail = 112; d.summary.Counts = wire.Counts{FiledLLM: 1, Duplicate: 2} })
	h.clk.Advance(2 * time.Minute)
	h.poll()
	if b := h.shell.take(); len(b) != 0 {
		t.Errorf("too early: %v", b)
	}
	h.clk.Advance(6 * time.Minute)
	h.poll()
	if b := h.shell.take(); len(b) != 1 || b[0] != "TidySafe: 2 filed · 2 duplicates | 1 by the model, 1 by you" {
		t.Errorf("accumulated %v", b)
	}
}

func TestAppAttentionBalloons(t *testing.T) {
	h := newHarness(t)
	h.up()
	h.daemon.set(func(d *fakeDaemon) {
		d.summary.Attention = []wire.SummaryAttention{{Kind: "file_blocked", Severity: "warning", Count: 2}, {Kind: "review_open", Severity: "info", Count: 4}}
	})
	h.clk.Advance(2 * time.Minute)
	h.poll()
	if b := h.shell.take(); len(b) != 1 || b[0] != "TidySafe: needs attention | file blocked (2)" {
		t.Errorf("warning %v", b)
	}
	if icon, _ := h.shell.state(); icon != IconAttention {
		t.Errorf("icon %v", icon)
	}
	h.clk.Advance(2 * time.Minute)
	h.poll()
	if b := h.shell.take(); len(b) != 0 {
		t.Errorf("a warning shows once: %v", b)
	}
	h.daemon.set(func(d *fakeDaemon) { d.summary.Halted = true })
	h.clk.Advance(2 * time.Minute)
	h.poll()
	if b := h.shell.take(); len(b) != 1 || b[0] != "TidySafe: needs you now | halted" {
		t.Errorf("critical %v", b)
	}
	if icon, _ := h.shell.state(); icon != IconCritical {
		t.Errorf("icon %v", icon)
	}
	for range 29 {
		h.clk.Advance(2 * time.Minute)
		h.poll()
	}
	if b := h.shell.take(); len(b) != 0 {
		t.Errorf("repeated too early: %v", b)
	}
	h.clk.Advance(2 * time.Minute)
	h.poll()
	if b := h.shell.take(); len(b) != 1 {
		t.Errorf("critical every 60 min: %v", b)
	}
	// Notifications off: no balloons, the state still changes.
	h.app.SetShowNotifications(false)
	h.daemon.set(func(d *fakeDaemon) {
		d.summary.Attention = append(d.summary.Attention, wire.SummaryAttention{Kind: "llm_unavailable", Severity: "warning"})
	})
	h.clk.Advance(2 * time.Minute)
	h.poll()
	if b := h.shell.take(); len(b) != 0 {
		t.Errorf("notifications off: %v", b)
	}
	c, err := LoadConfig(h.app.Files.Config())
	if err != nil || c.ShowNotifications {
		t.Errorf("switch not saved: %+v %v", c, err)
	}
}

func TestAppErrorsAndDaemonDown(t *testing.T) {
	h := newHarness(t)
	h.up()
	h.daemon.set(func(d *fakeDaemon) { d.status = 401 })
	h.clk.Advance(2 * time.Minute)
	h.poll()
	h.clk.Advance(2 * time.Minute)
	h.poll()
	if b := h.shell.take(); len(b) != 1 || !strings.Contains(b[0], "does not know this PC any more. Run setup.") {
		t.Errorf("401: %v", b)
	}
	if icon, tip := h.shell.state(); icon != IconError || !strings.Contains(tip, "does not know this PC any more: run setup") {
		t.Errorf("401 state %v %q", icon, tip)
	}
	h.daemon.set(func(d *fakeDaemon) { d.status = 500 })
	for range 3 {
		h.clk.Advance(2 * time.Minute)
		h.poll()
	}
	if icon, _ := h.shell.state(); icon != IconError { // the token error stays until a poll succeeds
		t.Errorf("icon %v", icon)
	}
	h.daemon.set(func(d *fakeDaemon) { d.status = 0 })
	h.poll()
	if icon, _ := h.shell.state(); icon != IconConnected {
		t.Errorf("after success %v", icon)
	}
	h.daemon.set(func(d *fakeDaemon) { d.status = 500 })
	for range 3 {
		h.clk.Advance(2 * time.Minute)
		h.poll()
	}
	if icon, _ := h.shell.state(); icon != IconDaemonDown {
		t.Errorf("3 failed polls: %v", icon)
	}
	h.clk.Advance(9 * time.Minute)
	h.app.Tick(h.ctx)
	if b := h.shell.take(); len(b) != 0 {
		t.Errorf("daemon down too early: %v", b)
	}
	h.clk.Advance(2 * time.Minute)
	h.app.refresh()
	h.app.refresh()
	if b := h.shell.take(); len(b) != 1 || !strings.Contains(b[0], "not running on the Mac") {
		t.Errorf("daemon down balloon %v", b)
	}
}

func TestAppOfflineAndRestored(t *testing.T) {
	h := newHarness(t)
	h.app.OnDown(fmt.Errorf("%w: dial tcp: i/o timeout", ErrUnreachable))
	if icon, _ := h.shell.state(); icon != IconConnecting {
		t.Errorf("within 2 minutes: %v", icon)
	}
	h.clk.Advance(2*time.Minute + time.Second)
	h.app.refresh()
	v := h.app.View()
	if v.Icon != IconOffline || !strings.HasPrefix(v.Status, "Offline since 09:00") {
		t.Errorf("offline view %+v", v)
	}
	h.clk.Advance(8 * time.Minute)
	h.app.refresh()
	h.app.refresh()
	if b := h.shell.take(); len(b) != 1 || b[0] != "TidySafe: Mac not reachable | Mac not reachable since 09:00." {
		t.Errorf("offline balloon %v", b)
	}
	h.up()
	if b := h.shell.take(); len(b) != 1 || b[0] != "TidySafe | Connection restored" {
		t.Errorf("restored %v", b)
	}
	// Short outage: no balloon either way.
	h.app.OnDown(errLost)
	h.clk.Advance(5 * time.Minute)
	h.app.refresh()
	h.up()
	if b := h.shell.take(); len(b) != 0 {
		t.Errorf("short outage %v", b)
	}
	// Resume starts a new grace period.
	h.app.OnDown(errLost)
	h.clk.Advance(3 * time.Minute)
	h.app.Resume()
	h.app.refresh()
	if icon, _ := h.shell.state(); icon != IconConnecting {
		t.Errorf("after resume %v", icon)
	}
}

func TestAppBlocked(t *testing.T) {
	h := newHarness(t)
	h.app.OnDown(ErrHostKey)
	h.app.refresh()
	if icon, tip := h.shell.state(); icon != IconError || !strings.Contains(tip, "blocked: the Mac's identity has changed") || strings.Contains(tip, "setup-ssh") || len([]rune(tip)) > 127 || strings.HasSuffix(tip, "…") {
		t.Errorf("blocked %v %q", icon, tip)
	}
	// One notification in plain words, without development scripts (C81).
	if b := h.shell.take(); len(b) != 1 || b[0] != "TidySafe: blocked | "+blockedText {
		t.Errorf("one notification per cause: %v", b)
	}
	h3 := newHarness(t)
	h3.app.DataErr = fmt.Errorf("key.dpapi %w", ErrUnreadable)
	if v := h3.app.View(); v.Icon != IconError || !strings.Contains(v.Cause, "run setup again") {
		t.Errorf("unreadable data %+v", v)
	}
	h3.app.Open(h3.ctx) // the window says what is wrong
	if len(h3.shell.opened) != 1 {
		t.Error("no window")
	}
}

func TestAppAnchorsAndOpen(t *testing.T) {
	h := newHarness(t)
	h.up()
	last, ok, _, _ := LastAnchor(h.app.Files.Anchors())
	if !ok || last.Seq != 100 || last.Hash != hash(100) {
		t.Fatalf("tail not appended at the first connect: %+v %v", last, ok)
	}
	// The record at 100 is rewritten: mismatch, alert, Critical; the tail is appended.
	h.daemon.set(func(d *fakeDaemon) { d.tail = 120; d.anchors = map[int64]string{100: hash(7), 120: hash(120)} })
	h.app.Open(h.ctx)
	if len(h.shell.alerts) != 1 || !strings.Contains(h.shell.alerts[0], "mismatch at seq 100") {
		t.Errorf("alerts %v", h.shell.alerts)
	}
	if v := h.app.View(); v.Icon != IconCritical {
		t.Errorf("mismatch icon %v", v.Icon)
	}
	if len(h.shell.opened) != 1 || h.shell.opened[0] {
		t.Errorf("opened %v", h.shell.opened)
	}
	// Next check without a mismatch ends Critical; Open moves the poller's last_seq to the tail.
	h.daemon.set(func(d *fakeDaemon) {
		d.tail = 130
		d.anchors[130] = hash(130)
		d.summary.Counts = wire.Counts{FiledRule: 9}
	})
	h.app.Open(h.ctx)
	if v := h.app.View(); v.Icon != IconConnected {
		t.Errorf("after a good check %v", v.Icon)
	}
	if len(h.shell.alerts) != 1 {
		t.Errorf("a mismatch is reported once: %v", h.shell.alerts)
	}
	if got := h.daemon.afters[len(h.daemon.afters)-1]; got != "130" {
		t.Errorf("poll after Open asks after %s, want 130", got)
	}
	// Truncation: the tail is before the recorded seq.
	h.daemon.set(func(d *fakeDaemon) { d.tail = 50; d.anchors = map[int64]string{50: hash(50)} })
	r := h.app.checkAnchor(h.ctx)
	if r.Outcome != AnchorMismatch || !strings.Contains(r.Detail, "truncation") {
		t.Errorf("truncation %+v", r)
	}
	// Refusals and network errors are no mismatch and append nothing.
	before, _ := os.ReadFile(h.app.Files.Anchors())
	h.daemon.set(func(d *fakeDaemon) { d.anchors = map[int64]string{} })
	if r := h.app.checkAnchor(h.ctx); r.Outcome != AnchorSkipped {
		t.Errorf("404 on the tail %+v", r)
	}
	after, _ := os.ReadFile(h.app.Files.Anchors())
	if string(before) != string(after) {
		t.Error("a skipped check appended")
	}
}

func TestLastAnchorSkipsBadLines(t *testing.T) {
	path := t.TempDir() + "/anchors.log"
	os.WriteFile(path, []byte("\ufeff2026-12-14T10:11:12.1234567+01:00 5 "+hash(5)+"\nnonsense\n2026-12-14T10:11:12Z 0 "+hash(1)+"\n2026-12-15T08:00:00Z 9 "+strings.ToUpper(hash(9))+"\n"), 0o600)
	last, ok, bad, err := LastAnchor(path)
	if err != nil || !ok || last.Seq != 9 || last.Hash != hash(9) || len(bad) != 2 {
		t.Errorf("got %+v %v %v %v", last, ok, bad, err)
	}
	if err := AppendAnchor(path, time.Now(), wire.Anchor{Seq: 0, Hash: hash(1)}); err == nil {
		t.Error("seq 0 is no anchor (verify-log would reject the line)")
	}
}

func TestSummaryTextDryRun(t *testing.T) {
	title, text := SummaryText(wire.Counts{FiledRule: 3, Review: 1}, true)
	if title != "TidySafe: 3 would be filed · 1 would need you" || text != "3 by rule. Dry run: nothing was moved" {
		t.Errorf("%q %q", title, text)
	}
	title, text = SummaryText(wire.Counts{Ingested: 1, RulesCreated: 2}, false)
	if title != "TidySafe: activity" || text != "1 upload taken in. 2 new rules" {
		t.Errorf("%q %q", title, text)
	}
	if got := Truncate(strings.Repeat("ä", 70), 63); len([]rune(got)) != 63 || !strings.HasSuffix(got, "…") {
		t.Errorf("truncate %q", got)
	}
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

// Each notification carries its kind as the toast tag; a failed toast falls back to a balloon
// and the next one tries a toast again; notifications turned off in Windows give neither (§20.7.4, C79).
func TestAppToastKindsAndFallback(t *testing.T) {
	h := newHarness(t)
	h.app.OnDown(errLost)
	h.clk.Advance(10*time.Minute + time.Second)
	h.app.refresh()
	h.up()
	h.daemon.set(func(d *fakeDaemon) {
		d.tail = 110
		d.summary.Counts = wire.Counts{FiledRule: 1}
		d.summary.Attention = []wire.SummaryAttention{{Kind: "halted", Severity: "critical"}}
	})
	h.clk.Advance(2 * time.Minute)
	h.poll()
	h.shell.mu.Lock()
	kinds := slices.Clone(h.shell.kinds)
	h.shell.mu.Unlock()
	if want := []Kind{KindConnection, KindConnection, KindSummary, KindAttention}; !slices.Equal(kinds, want) {
		t.Errorf("kinds %v, want %v", kinds, want)
	}
	h.shell.take()

	h.shell.mu.Lock()
	h.shell.toastErr = errors.New("Start menu shortcut missing")
	h.shell.mu.Unlock()
	h.app.notify(note{KindSummary, "TidySafe: 1 filed", "1 by rule", false})
	h.shell.mu.Lock()
	fb := slices.Clone(h.shell.fallback)
	h.shell.toastErr = ErrNotificationsOff
	h.shell.mu.Unlock()
	if len(fb) != 1 || fb[0] != "TidySafe: 1 filed | 1 by rule" {
		t.Errorf("fallback balloons %v", fb)
	}
	h.app.notify(note{KindSummary, "TidySafe: 2 filed", "", false})
	h.app.notify(note{KindSummary, "TidySafe: 3 filed", "", false})
	h.shell.mu.Lock()
	fb = slices.Clone(h.shell.fallback)
	h.shell.toastErr = nil
	h.shell.mu.Unlock()
	if len(fb) != 1 {
		t.Errorf("turned off in Windows: no balloon either, got %v", fb)
	}
	h.app.notify(note{KindSummary, "TidySafe: 4 filed", "", false})
	if b := h.shell.take(); len(b) != 1 || b[0] != "TidySafe: 4 filed | " {
		t.Errorf("toasts again: %v", b)
	}
}

// While *Daemon down* the poller asks every 15 s and returns to the interval after a success
// (§20.4.3, C80).
func TestAppDaemonDownPollsEvery15s(t *testing.T) {
	h := newHarness(t)
	h.app.Cfg.PollIntervalSeconds = 90
	h.up()
	h.daemon.set(func(d *fakeDaemon) { d.status = 500 })
	for range 3 {
		h.clk.Advance(2 * time.Minute)
		h.poll()
	}
	if icon, _ := h.shell.state(); icon != IconDaemonDown {
		t.Fatalf("3 failed polls: %v", icon)
	}
	polls := func() int { h.daemon.mu.Lock(); defer h.daemon.mu.Unlock(); return len(h.daemon.afters) }
	// tick runs Tick and waits for the poll it starts, if any (Tick polls on a goroutine).
	tick := func(want int) {
		t.Helper()
		h.app.Tick(h.ctx)
		time.Sleep(50 * time.Millisecond)
		waitFor(t, func() bool {
			h.app.mu.Lock()
			defer h.app.mu.Unlock()
			return polls() == want && !h.app.polling
		})
	}
	n := polls()
	h.clk.Advance(14 * time.Second)
	tick(n)                                            // not yet
	h.daemon.set(func(d *fakeDaemon) { d.status = 0 }) // the daemon is back
	h.clk.Advance(time.Second)
	tick(n + 1) // 15 s after the last poll
	h.app.refresh()
	if icon, _ := h.shell.state(); icon != IconConnected {
		t.Errorf("after the daemon is back: %v", icon)
	}
	n = polls()
	h.clk.Advance(15 * time.Second)
	tick(n) // back to poll_interval_seconds after a success
}

// Three pictures for all states: green, amber, and red for what does not work (C199).
func TestIconNames(t *testing.T) {
	want := map[Icon]string{IconConnected: "connected", IconAttention: "attention", IconConnecting: "attention",
		IconCritical: "error", IconOffline: "error", IconDaemonDown: "error", IconError: "error"}
	if len(IconNames) != len(want) {
		t.Fatalf("%d names for %d states", len(IconNames), len(want))
	}
	for icon, name := range want {
		if IconNames[icon] != name {
			t.Errorf("state %d: %q, want %q", icon, IconNames[icon], name)
		}
	}
}

// A Mac with another version: the app stays connected and says so, asks every 15 s, and returns to normal
// after the update, with the new token a maintenance run has fetched (§20.4.4, C137).
func TestAppMacVersions(t *testing.T) {
	h := newHarness(t)
	h.up()
	h.daemon.set(func(d *fakeDaemon) { d.older = true })
	h.clk.Advance(2 * time.Minute)
	h.poll()
	if v := h.app.View(); v.Icon != IconAttention || v.Name != "Mac older than the app" || h.app.Link().Mac != -1 {
		t.Errorf("older %+v", v)
	}
	if b := h.shell.take(); len(b) != 0 {
		t.Errorf("an older Mac is no refusal: %v", b)
	}
	h.token = "ts_" + strings.Repeat("n", 24)
	h.daemon.set(func(d *fakeDaemon) { d.older, d.token = false, h.token })
	h.app.Tick(h.ctx) // at once, without a new start
	waitFor(t, func() bool { return h.app.View().Name == "Connected" })
	if h.app.Token() != h.token || h.app.Link().Mac != 0 {
		t.Errorf("token %q, %+v", h.app.Token(), h.app.Link())
	}
	h.daemon.set(func(d *fakeDaemon) { d.summary.API = wire.API + 1 })
	h.clk.Advance(2 * time.Minute)
	h.poll()
	if v := h.app.View(); v.Icon != IconAttention || v.Name != "Mac newer than the app" || h.app.Link().Mac != 1 {
		t.Errorf("newer %+v", v)
	}
}

// Without a new token the refusal stays; one that a maintenance run fetches is taken over.
func TestAppNewToken(t *testing.T) {
	h := newHarness(t)
	h.daemon.set(func(d *fakeDaemon) { d.token = "ts_" + strings.Repeat("n", 24) })
	h.app.OnUp(h.conn)
	waitFor(t, func() bool { return h.app.View().Icon == IconError })
	h.app.newToken()
	if h.app.Token() != h.token {
		t.Error("another token")
	}
	h.token = h.daemon.token
	h.app.Tick(h.ctx)
	waitFor(t, func() bool { return h.app.View().Icon == IconConnected })
}

// A click on a notification about a document that waits leads to the Dashboard, once; every other one
// opens the window as it is (§20.4.6).
func TestAppOpenNote(t *testing.T) {
	h := newHarness(t)
	h.up()
	h.daemon.set(func(d *fakeDaemon) {
		d.tail, d.anchors[110] = 110, hash(110)
		d.summary.Counts = wire.Counts{Review: 1}
	})
	h.clk.Advance(2 * time.Minute)
	h.poll()
	h.app.OpenNote(h.ctx)
	h.app.OpenNote(h.ctx)
	h.daemon.set(func(d *fakeDaemon) {
		d.tail, d.anchors[120] = 120, hash(120)
		d.summary.Counts = wire.Counts{FiledRule: 1}
	})
	h.clk.Advance(20 * time.Minute)
	h.poll()
	h.app.OpenNote(h.ctx)
	if want := []bool{true, false, false}; !slices.Equal(h.shell.opened, want) {
		t.Errorf("opened %v, want %v", h.shell.opened, want)
	}
}

// At logon the window opens before the Mac answers, if it is switched on; else never by itself.
func TestAppWindowAtLogon(t *testing.T) {
	for _, c := range []struct {
		logon, on bool
		want      int
	}{{true, true, 1}, {true, false, 0}, {false, true, 0}} {
		h := newHarness(t)
		h.app.Cfg.OpenAtLogon = c.on
		h.app.DataErr = ErrUnreadable // Run then only waits
		ctx, cancel := context.WithCancel(h.ctx)
		cancel()
		h.app.Run(ctx, nil, c.logon)
		if len(h.shell.opened) != c.want {
			t.Errorf("logon %v, switch %v: %v", c.logon, c.on, h.shell.opened)
		}
	}
}
