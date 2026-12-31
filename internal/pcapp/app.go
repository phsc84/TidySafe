package pcapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/wire"
)

// Icon is the tray icon of a state (§20.4.4, App. I.4).
type Icon int

const (
	IconConnecting Icon = iota
	IconConnected
	IconAttention
	IconCritical
	IconOffline
	IconDaemonDown
	IconError
)

// IconNames are the embedded icon files, in Icon order; the tooltip names the state (C199).
var IconNames = []string{"attention", "connected", "attention", "error", "error", "error", "error"}

// Shell is the Windows layer the app drives (pcapp/win; a fake in tests).
type Shell interface {
	SetIcon(icon Icon, tooltip string)
	// Toast shows a notification as a Windows toast, tagged with its kind (§20.7.4, C79). It
	// returns an error if the toast cannot be shown (then the app falls back to Balloon), and
	// ErrNotificationsOff if the user or a policy turned TidySafe's notifications off.
	Toast(kind Kind, title, text string) error
	// Balloon shows a notification as a tray balloon, the fallback; a click on it is *Open*.
	Balloon(title, text string)
	// Alert shows a message box without blocking the caller.
	Alert(text string)
	// OpenWindow brings the window to the front on the page it shows, else opens it on the Dashboard; with
	// dashboard it goes there in any case (§20.4.6). It returns at once.
	OpenWindow(dashboard bool)
}

// Timings of §20.4 and §20.7.4.
const (
	connectGrace     = 2 * time.Minute
	criticalRepeat   = 60 * time.Minute
	failedPollsLimit = 3
	// soonPoll is the poll interval while *Daemon down* (§20.4.3, C80) and while the Mac has another
	// version: the state ends within 15 s after the daemon is back, not after poll_interval_seconds.
	soonPoll = 15 * time.Second
	// refusedPoll is the poll interval while the Mac refuses the token: every wrong one counts there, and
	// a maintenance run that fetches a new one has this long before the user is told.
	refusedPoll = 2 * time.Minute
	// moreWithin is how long a notification waits for uploads that are still being read (C225).
	moreWithin = 2 * time.Minute
)

// App is the resident app: it keeps the inputs of the state machine and derives the tray state,
// the notifications and what the window says about the connection from them. All fields after mu are guarded by it.
type App struct {
	Cfg     Config
	Files   Files
	Version string
	Clock   clock.Clock
	Log     *slog.Logger
	Shell   Shell
	// Tunnel returns the live connection; Reconnect restarts it (the Supervisor's methods).
	Tunnel    func() Conn
	Reconnect func()
	// DataErr: key or token unreadable at start (§20.4.2).
	DataErr error
	// LoadToken reads token.dpapi. It is asked again after the Mac refused the token, because a maintenance
	// run may have fetched a new one.
	LoadToken func() (string, error)

	// refreshMu orders refreshes: each computes and pushes its state before the next one starts,
	// so the tray never ends on an older state. Taken before mu.
	refreshMu sync.Mutex

	mu              sync.Mutex
	started         time.Time
	up              bool
	upSince         time.Time
	downSince       time.Time
	cause           error
	token           string
	mac             int // version of the Mac against this app: -1 older, 1 newer
	daemonDown      bool
	daemonSince     time.Time
	failedPolls     int
	tokenRejected   bool
	anchorCritical  bool
	anchorChecked   bool // after the first connect of this run (§20.5)
	api             *API
	polled          bool // a poll succeeded since the last connect
	lastPollAt      time.Time
	polling         bool
	sum             *wire.Summary
	state           State
	stateKnown      bool
	pending         wire.Counts
	pendingSince    time.Time // when the first result of pending came; zero: none yet
	pollFailure     string    // the last failure in the log; the same one is not logged at every poll
	saved           []byte    // state.json as written last
	offlineShown    bool
	daemonShown     bool
	warnedCauses    map[string]bool
	shownIcon       Icon
	shownTip        string
	shownOnce       bool
	notifyOffLogged bool // ErrNotificationsOff was logged; reset by any other answer
	watch           func()
	saveMu          sync.Mutex // held while config.json is written
	shownLink       Link
	waitingNote     bool // the last notification was about a document that waits
}

// Init loads the token and state.json and sets the start time; call it before Run.
func (a *App) Init() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.LoadToken != nil && a.DataErr == nil {
		a.token, a.DataErr = a.LoadToken()
	}
	a.started = a.Clock.Now()
	a.downSince = a.started
	a.state, a.stateKnown = LoadState(a.Files.State())
	a.warnedCauses = map[string]bool{}
}

// OnUp is the supervisor's callback for a new connection.
func (a *App) OnUp(c Conn) {
	a.mu.Lock()
	if a.api != nil {
		a.api.Close()
	}
	a.api = NewAPI(c, a.Cfg.UIAddr(), a.Token)
	a.up, a.upSince, a.cause = true, a.Clock.Now(), nil
	a.polled, a.failedPolls = false, 0
	restored := a.offlineShown
	a.offlineShown = false
	firstConnect := !a.anchorChecked
	a.anchorChecked = true
	a.mu.Unlock()
	a.Log.Info("connected")
	if restored {
		a.notify(note{KindConnection, "TidySafe", "Connection restored", false})
	}
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if firstConnect {
			a.checkAnchor(ctx)
		}
		a.Poll(ctx)
	}()
}

// OnDown is the supervisor's callback for a failed attempt or a lost connection.
func (a *App) OnDown(err error) {
	a.mu.Lock()
	if a.up {
		a.up, a.downSince = false, a.Clock.Now()
		if a.api != nil {
			a.api.Close()
			a.api = nil
		}
	}
	same := a.cause != nil && a.cause.Error() == err.Error()
	if !errors.Is(err, errLost) {
		a.cause = err
	}
	a.mu.Unlock()
	if !same { // the backoff retries the same cause many times a day
		a.Log.Info("not connected", "cause", err.Error())
	}
	a.refresh()
}

func (a *App) setDaemonDown() {
	if !a.daemonDown {
		a.daemonDown, a.daemonSince = true, a.Clock.Now()
	}
}

// Resume rebuilds the connection after sleep with a 2-minute grace period (§20.4.3).
func (a *App) Resume() {
	a.mu.Lock()
	a.downSince = a.Clock.Now()
	a.mu.Unlock()
	a.Log.Info("resumed from sleep")
	if a.Reconnect != nil {
		a.Reconnect()
	}
}

// AddressChanged reconnects with a fresh backoff (§20.4.3).
func (a *App) AddressChanged() {
	if a.Reconnect != nil {
		a.Reconnect()
	}
}

// Tick runs every few seconds: polls when due and updates the tray (§20.7.4).
func (a *App) Tick(ctx context.Context) {
	a.newToken()
	a.mu.Lock()
	now := a.Clock.Now()
	interval := time.Duration(a.Cfg.PollIntervalSeconds) * time.Second
	if (a.daemonDown || a.mac != 0) && interval > soonPoll {
		interval = soonPoll
	}
	if a.tokenRejected {
		interval = max(interval, refusedPoll)
	}
	due := a.api != nil && !a.polling && now.Sub(a.lastPollAt) >= interval
	a.mu.Unlock()
	if due {
		go a.Poll(ctx)
	}
	a.refresh()
}

func (a *App) saveStateLocked() {
	b, err := json.Marshal(a.state)
	if err == nil && bytes.Equal(b, a.saved) {
		return // most polls bring nothing new
	}
	if err := SaveState(a.Files.State(), a.state); err != nil {
		a.Log.Warn("state.json not written", "error", err.Error())
		return
	}
	a.saved = b
}

// checkAnchor runs the anchor check (§20.5) and reports whether it got through.
func (a *App) checkAnchor(ctx context.Context) AnchorResult {
	a.mu.Lock()
	api := a.api
	a.mu.Unlock()
	if api == nil {
		return AnchorResult{Outcome: AnchorSkipped}
	}
	r := CheckAnchor(ctx, api, a.Files.Anchors(), a.Clock.Now())
	if len(r.BadLines) > 0 {
		a.Log.Warn("anchors.log: unreadable lines skipped", "lines", fmt.Sprint(r.BadLines))
	}
	a.mu.Lock()
	switch r.Outcome {
	case AnchorMismatch:
		a.anchorCritical = true
	case AnchorOK:
		a.anchorCritical = false
	}
	a.mu.Unlock()
	switch r.Outcome {
	case AnchorMismatch:
		a.Log.Error("journal anchor mismatch", "seq", r.At, "detail", r.Detail)
		a.Shell.Alert(fmt.Sprintf("Journal anchor mismatch at seq %d. Run `tidysafe verify-log` on the Mac.", r.At))
	case AnchorSkipped:
		if r.Detail != "" {
			a.Log.Info("anchor check skipped", "detail", r.Detail)
		}
	}
	a.refresh()
	return r
}

// Open is the *Open* action (§20.4.6): the window, and beside it the anchor check and a poll that
// starts after what the user is about to see.
func (a *App) Open(ctx context.Context) { a.open(ctx, false) }

// OpenNote is a click on a notification: one about a document that waits leads to the Dashboard.
func (a *App) OpenNote(ctx context.Context) {
	a.mu.Lock()
	dashboard := a.waitingNote
	a.waitingNote = false
	a.mu.Unlock()
	a.open(ctx, dashboard)
}

func (a *App) open(ctx context.Context, dashboard bool) {
	a.Shell.OpenWindow(dashboard)
	if a.DataErr != nil {
		return // the window says what is wrong
	}
	if r := a.checkAnchor(ctx); r.Outcome != AnchorMismatch && r.Tail.Seq > 0 {
		a.mu.Lock()
		a.state.LastSeq, a.stateKnown, a.pending, a.pendingSince = r.Tail.Seq, true, wire.Counts{}, time.Time{}
		a.saveStateLocked()
		a.mu.Unlock()
	}
	a.Poll(ctx)
}

// Token is the token of this PC, for each request.
func (a *App) Token() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.token
}

// newToken takes over a token that a maintenance run has fetched after the Mac refused the old one, and
// polls at once.
func (a *App) newToken() {
	a.mu.Lock()
	refused := a.LoadToken != nil && (a.tokenRejected || a.mac < 0)
	a.mu.Unlock()
	if !refused {
		return
	}
	t, err := a.LoadToken()
	a.mu.Lock()
	defer a.mu.Unlock()
	if err == nil && t != a.token {
		a.token, a.lastPollAt = t, time.Time{}
	}
}

// SetShowNotifications and SetOpenAtLogon are the switches of the tray menu and the window; they save config.json.
func (a *App) SetShowNotifications(on bool) error {
	return a.updateConfig(func(c *Config) { c.ShowNotifications = on })
}

func (a *App) SetOpenAtLogon(on bool) error {
	return a.updateConfig(func(c *Config) { c.OpenAtLogon = on })
}

// SetInterval keeps one of the times; it counts from the next tick.
func (a *App) SetInterval(i Interval, seconds int) error {
	if err := i.check(seconds); err != nil {
		return err
	}
	return a.updateConfig(func(c *Config) { *i.of(c) = seconds })
}

// ErrNotRead says that the app runs without its settings: saving would replace the damaged file, with
// the address and key of the Mac, by defaults.
var ErrNotRead = errors.New("the settings were not read at the start")

func (a *App) updateConfig(f func(*Config)) error {
	if a.DataErr != nil {
		return ErrNotRead
	}
	a.saveMu.Lock() // the tray menu and the window may save at the same time
	defer a.saveMu.Unlock()
	a.mu.Lock()
	f(&a.Cfg)
	c, watch := a.Cfg, a.watch
	a.mu.Unlock()
	if watch != nil {
		watch() // the window shows what the tray menu changed
	}
	return SaveConfig(a.Files.Config(), c)
}

// Settings are the settings of this PC in force.
func (a *App) Settings() Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Cfg
}

// MacVersion is the daemon's version from the last summary ("" if unknown).
func (a *App) MacVersion() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sum == nil {
		return ""
	}
	return a.sum.Version
}

// Run supervises the tunnel and ticks until ctx ends (§20.4.2).
func (a *App) Run(ctx context.Context, sup *Supervisor, logon bool) {
	a.refresh()
	if logon && a.Cfg.OpenAtLogon { // it shows *Connecting* until the Mac answers
		a.Shell.OpenWindow(false)
	}
	if a.DataErr != nil {
		a.Log.Error("not started", "error", a.DataErr.Error())
		<-ctx.Done()
		return
	}
	go sup.Run(ctx)
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.Tick(ctx)
		}
	}
}
