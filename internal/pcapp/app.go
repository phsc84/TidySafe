package pcapp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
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

// IconNames are the embedded icon files, in Icon order.
var IconNames = []string{"connecting", "connected", "attention", "critical", "offline", "daemondown", "error"}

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
	offlineShown    bool
	daemonShown     bool
	warnedCauses    map[string]bool
	shownIcon       Icon
	shownTip        string
	shownOnce       bool
	notifyOffLogged bool // ErrNotificationsOff was logged; reset by any other answer
	watch           func()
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
	due := a.api != nil && !a.polling && now.Sub(a.lastPollAt) >= interval
	a.mu.Unlock()
	if due {
		go a.Poll(ctx)
	}
	a.refresh()
}

// Poll asks for the summary once (§20.7.4).
func (a *App) Poll(ctx context.Context) {
	a.mu.Lock()
	now := a.Clock.Now()
	if a.polling || a.api == nil {
		a.mu.Unlock()
		return
	}
	a.polling, a.lastPollAt = true, now
	api, known, after := a.api, a.stateKnown, a.state.LastSeq
	a.mu.Unlock()

	var afterp *int64
	if known {
		afterp = &after
	}
	s, err := api.Summary(ctx, afterp)

	a.mu.Lock()
	a.polling = false
	var notes []note
	switch {
	case err == nil:
		notes = a.summaryLocked(s)
	case errors.Is(err, ErrTokenRejected):
		// The first refusal is silent: while the installer runs, the Mac may know the new token before this PC.
		again := a.tokenRejected
		a.tokenRejected, a.mac = true, 0
		if again && !a.state.AuthWarned {
			a.state.AuthWarned = true
			notes = append(notes, note{KindError, "TidySafe: notifications stopped", "The Mac does not know this PC any more. Run setup.", false})
			a.saveStateLocked()
		}
	case errors.Is(err, ErrMacOlder): // from before C137: it answers, but not to this app
		a.mac, a.failedPolls, a.daemonDown, a.daemonShown = -1, 0, false, false
	case errors.Is(err, errBadRange):
		a.stateKnown = false // the journal is behind state.json (restored Mac): start again
	default:
		a.failedPolls++
		if errors.Is(err, ErrDaemonDown) || a.failedPolls >= failedPollsLimit {
			a.setDaemonDown()
		}
	}
	a.mu.Unlock()
	if err != nil {
		a.Log.Warn("poll failed", "error", err.Error())
	}
	for _, n := range notes {
		a.notify(n)
	}
	a.refresh()
}

// summaryLocked applies a successful poll and returns the notifications to show.
func (a *App) summaryLocked(s wire.Summary) []note {
	now := a.Clock.Now()
	a.sum, a.polled, a.failedPolls = &s, true, 0
	a.daemonDown, a.daemonShown, a.tokenRejected = false, false, false
	a.mac = cmp.Compare(s.API, wire.API)
	a.state.AuthWarned = false
	active := activeAttention(s)
	kinds := make([]string, 0, len(active))
	for _, it := range active {
		kinds = append(kinds, it.Kind)
	}
	if !a.stateKnown { // first run: remember and show nothing (§20.7.4)
		a.state.LastSeq, a.state.Attention, a.stateKnown = s.Tail, kinds, true
		a.saveStateLocked()
		return nil
	}
	var out []note
	a.state.LastSeq = s.Tail
	if a.Cfg.ShowNotifications {
		a.pending = sum(a.pending, s.Counts)
	} else {
		a.pending = wire.Counts{} // no flood when they are switched on again
	}
	if a.pending != (wire.Counts{}) && now.Sub(a.state.LastSummaryBalloon) >= time.Duration(a.Cfg.NotifyMinIntervalSeconds)*time.Second {
		t, b := SummaryText(a.pending, s.Mode == "dry_run")
		out = append(out, note{kind: KindSummary, title: t, text: b, waiting: a.pending.Review > 0})
		a.pending, a.state.LastSummaryBalloon = wire.Counts{}, now
	}
	prev := map[string]bool{}
	for _, k := range a.state.Attention {
		prev[k] = true
	}
	if a.state.LastCriticalBalloon == nil {
		a.state.LastCriticalBalloon = map[string]time.Time{}
	}
	var crit, warn []wire.SummaryAttention
	for _, it := range active {
		switch it.Severity {
		case "critical":
			if last, ok := a.state.LastCriticalBalloon[it.Kind]; !prev[it.Kind] || !ok || now.Sub(last) >= criticalRepeat {
				crit = append(crit, it)
				a.state.LastCriticalBalloon[it.Kind] = now
			}
		case "warning":
			if !prev[it.Kind] {
				warn = append(warn, it)
			}
		}
	}
	for k := range a.state.LastCriticalBalloon {
		if !slices.Contains(kinds, k) {
			delete(a.state.LastCriticalBalloon, k)
		}
	}
	if len(crit) > 0 {
		out = append(out, note{KindAttention, "TidySafe: needs you now", AttentionText(crit), hasWaiting(crit)})
	}
	if len(warn) > 0 {
		out = append(out, note{KindAttention, "TidySafe: needs attention", AttentionText(warn), hasWaiting(warn)})
	}
	a.state.Attention = kinds
	a.saveStateLocked()
	return out
}

func hasWaiting(items []wire.SummaryAttention) bool {
	return slices.ContainsFunc(items, func(a wire.SummaryAttention) bool { return a.Kind == "review_open" })
}

// activeAttention is the attention list of a summary; halted counts as critical even if the
// daemon has not listed it yet.
func activeAttention(s wire.Summary) []wire.SummaryAttention {
	out := slices.Clone(s.Attention)
	if s.Halted && !slices.ContainsFunc(out, func(a wire.SummaryAttention) bool { return a.Kind == "halted" }) {
		out = append(out, wire.SummaryAttention{Kind: "halted", Severity: "critical"})
	}
	return out
}

func (a *App) saveStateLocked() {
	if err := SaveState(a.Files.State(), a.state); err != nil {
		a.Log.Warn("state.json not written", "error", err.Error())
	}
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
		a.state.LastSeq, a.stateKnown, a.pending = r.Tail.Seq, true, wire.Counts{}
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

// SetShowNotifications and SetOpenAtLogon are the tray menu's switches; they save config.json.
func (a *App) SetShowNotifications(on bool) error {
	return a.updateConfig(func(c *Config) { c.ShowNotifications = on })
}

func (a *App) SetOpenAtLogon(on bool) error {
	return a.updateConfig(func(c *Config) { c.OpenAtLogon = on })
}

func (a *App) updateConfig(f func(*Config)) error {
	a.mu.Lock()
	f(&a.Cfg)
	c := a.Cfg
	a.mu.Unlock()
	return SaveConfig(a.Files.Config(), c)
}

// Settings returns the switches for the menu.
func (a *App) Settings() (showNotifications, openAtLogon bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Cfg.ShowNotifications, a.Cfg.OpenAtLogon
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

// blockedText is the notification of *Blocked* (§20.4.3, C81): what happened and what to do.
const blockedText = "The Mac's identity has changed. If the Mac was reinstalled or replaced, run setup. Otherwise do not connect: someone may be between this PC and the Mac."

// note is one notification: its kind (the toast's tag), title and text.
type note struct {
	kind        Kind
	title, text string
	waiting     bool // about a document that waits for the user
}

// notify shows a notification as a toast, else as a tray balloon (§20.7.4, C79). Each one is
// logged with Windows' answer, because a dropped notification leaves no other trace (C78); the
// balloon's answer is logged by the tray.
func (a *App) notify(n note) {
	a.mu.Lock()
	on := a.Cfg.ShowNotifications
	if on {
		a.waitingNote = n.waiting
	}
	a.mu.Unlock()
	if !on {
		a.Log.Info("notification not shown (switched off)", "kind", string(n.kind), "title", n.title)
		return
	}
	title, text := Truncate(n.title, 63), Truncate(n.text, 255)
	err := a.Shell.Toast(n.kind, title, text)
	a.mu.Lock()
	logOff := errors.Is(err, ErrNotificationsOff) && !a.notifyOffLogged
	a.notifyOffLogged = errors.Is(err, ErrNotificationsOff)
	a.mu.Unlock()
	switch {
	case err == nil:
		a.Log.Info("notification shown as toast", "kind", string(n.kind), "title", title)
	case errors.Is(err, ErrNotificationsOff):
		if logOff {
			a.Log.Warn("notifications not shown: turned off for TidySafe in Windows (Settings > System > Notifications)")
		}
	default:
		a.Log.Warn("toast not shown, balloon instead", "kind", string(n.kind), "title", title, "error", err.Error())
		a.Shell.Balloon(title, text)
	}
}

// View is the derived state of the app.
type View struct {
	Icon    Icon
	Name    string // "Connected", "Offline", …
	Since   time.Time
	Cause   string // for errors: what is wrong and the fix
	Tooltip string
	Status  string // the disabled status line of the menu
}

// View derives the state (§20.4.4). Priority: Blocked/Error, Offline/Daemon down, Critical,
// Attention, Connected; Connecting while starting or within the grace period.
func (a *App) View() View {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.viewLocked(a.Clock.Now())
}

func (a *App) viewLocked(now time.Time) View {
	v := View{}
	hhmm := func(t time.Time) string { return t.Local().Format("15:04") }
	switch {
	case a.DataErr != nil:
		v.Icon, v.Name, v.Cause = IconError, "Error", a.DataErr.Error()
	case errors.Is(a.cause, ErrHostKey):
		v.Icon, v.Name, v.Cause = IconError, "Blocked", "the Mac's identity has changed: if it was reinstalled or replaced, run setup; else do not connect"
	case errors.Is(a.cause, ErrAuth):
		v.Icon, v.Name, v.Cause = IconError, "Error", "key not authorized on the Mac: run setup"
	case a.tokenRejected:
		v.Icon, v.Name, v.Cause = IconError, "Error", "the Mac does not know this PC any more: run setup"
	case !a.up && now.Sub(a.downSince) > connectGrace:
		v.Icon, v.Name, v.Since = IconOffline, "Offline", a.downSince
		if a.cause != nil {
			v.Cause = a.cause.Error()
		}
	case !a.up:
		v.Icon, v.Name = IconConnecting, "Connecting"
	case a.daemonDown:
		v.Icon, v.Name, v.Since, v.Cause = IconDaemonDown, "Daemon down", a.daemonSince, "TidySafe does not answer on the Mac"
	case a.anchorCritical || a.hasSeverity("critical"):
		v.Icon, v.Name = IconCritical, "Critical"
	case a.hasSeverity("warning"):
		v.Icon, v.Name = IconAttention, "Attention"
	case a.mac < 0:
		v.Icon, v.Name = IconConnected, "Mac older than the app"
	case a.mac > 0:
		v.Icon, v.Name = IconConnected, "Mac newer than the app"
	case !a.polled:
		v.Icon, v.Name = IconConnecting, "Connecting"
	default:
		v.Icon, v.Name = IconConnected, "Connected"
	}

	tip := "TidySafe — " + strings.ToLower(v.Name)
	if v.Icon == IconError {
		tip += ": " + v.Cause
	} else if a.sum != nil && a.up {
		for _, it := range a.sum.Attention {
			if it.Kind == "review_open" && it.Count > 0 {
				tip += fmt.Sprintf(" · %d to review", it.Count)
			}
		}
		if a.sum.Mode == "dry_run" {
			tip += " · dry run"
		}
	}
	v.Tooltip = Truncate(tip, 127)

	switch v.Icon {
	case IconOffline:
		v.Status = "Offline since " + hhmm(v.Since) + " — retrying"
	case IconDaemonDown:
		v.Status = "Daemon down since " + hhmm(v.Since)
	case IconError:
		v.Status = v.Name + ": " + v.Cause
	default:
		v.Status = v.Name
		if a.sum != nil && a.up {
			v.Status += fmt.Sprintf(" · seq %d", a.sum.Tail)
		}
	}
	v.Status = Truncate(v.Status, 120)
	return v
}

func (a *App) hasSeverity(sev string) bool {
	if a.sum == nil {
		return false
	}
	return slices.ContainsFunc(activeAttention(*a.sum), func(it wire.SummaryAttention) bool { return it.Severity == sev })
}

// refresh pushes a changed state to the tray and shows the connection notifications of §20.4.4.
func (a *App) refresh() {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	a.mu.Lock()
	now := a.Clock.Now()
	v := a.viewLocked(now)
	var notes []note
	after := time.Duration(a.Cfg.OfflineNotifyAfterSeconds) * time.Second
	switch v.Icon {
	case IconOffline:
		if !a.offlineShown && now.Sub(a.downSince) >= after {
			a.offlineShown = true
			notes = append(notes, note{KindConnection, "TidySafe: Mac not reachable", "Mac not reachable since " + v.Since.Local().Format("15:04") + ".", false})
		}
	case IconDaemonDown:
		if !a.daemonShown && now.Sub(a.daemonSince) >= after {
			a.daemonShown = true
			notes = append(notes, note{KindConnection, "TidySafe is not running on the Mac", "No answer since " + v.Since.Local().Format("15:04") + ".", false})
		}
	case IconError:
		// Token rejected has its own notification in Poll, once until a poll succeeds.
		if !a.warnedCauses[v.Cause] && !a.tokenRejected {
			a.warnedCauses[v.Cause] = true
			text := v.Cause
			if errors.Is(a.cause, ErrHostKey) {
				text = blockedText
			}
			notes = append(notes, note{KindError, "TidySafe: " + strings.ToLower(v.Name), text, false})
		}
	}
	changed := !a.shownOnce || v.Icon != a.shownIcon || v.Tooltip != a.shownTip
	a.shownOnce, a.shownIcon, a.shownTip = true, v.Icon, v.Tooltip
	watch := a.watch
	a.mu.Unlock()
	if l := a.Link(); watch != nil && l != a.shownLink { // shownLink: guarded by refreshMu
		a.shownLink = l
		watch()
	}
	if changed {
		a.Log.Info("state", "state", v.Name, "cause", v.Cause)
		a.Shell.SetIcon(v.Icon, v.Tooltip)
	}
	for _, n := range notes {
		a.notify(n)
	}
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

// Truncate shortens s to at most n runes, ending with "…" when cut.
func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
