package pcapp

import (
	"errors"
	"maps"
	"slices"
	"time"
)

// LinkState is the state of the connection as the window shows it (§18.4).
type LinkState int

const (
	LinkConnecting LinkState = iota
	LinkUp
	LinkOffline
	LinkDaemonDown
	LinkBlocked // the Mac's identity has changed
	LinkError   // key, token or data on this PC: run setup
)

// Link is what the window has to know about the connection.
type Link struct {
	State LinkState
	Since time.Time // of Offline and Daemon down
	Cause string    // of Blocked and Error: what is wrong and the fix
	Tail  int64     // the journal's end at the last poll: a new one means there is something new
	Mac   int       // -1: TidySafe there is older than this app, 1: newer
}

// Link derives it from the app's state. In contrast to the tray, the window has no grace period: its
// buttons need the Mac now.
func (a *App) Link() Link {
	a.mu.Lock()
	defer a.mu.Unlock()
	l := Link{State: LinkUp, Mac: a.mac}
	if a.sum != nil {
		l.Tail = a.sum.Tail
	}
	switch {
	case a.DataErr != nil:
		l.State, l.Cause = LinkError, a.DataErr.Error()
	case errors.Is(a.cause, ErrHostKey):
		l.State, l.Cause = LinkBlocked, blockedText
	case errors.Is(a.cause, ErrAuth):
		l.State, l.Cause = LinkError, "This PC's key is not authorized on the Mac. Run setup."
	case a.tokenRejected:
		l.State, l.Cause = LinkError, "The Mac does not know this PC any more. Run setup."
	case !a.up && a.cause == nil && a.upSince.IsZero():
		l.State = LinkConnecting
	case !a.up:
		l.State, l.Since = LinkOffline, a.downSince
	case a.daemonDown:
		l.State, l.Since = LinkDaemonDown, a.daemonSince
	}
	return l
}

// Watch calls f after every change of the connection, the journal's end or the settings of this PC,
// from any goroutine; nil stops it.
func (a *App) Watch(f func()) {
	a.mu.Lock()
	a.watch = f
	a.mu.Unlock()
}

// Unanswered is the window's report that the Mac did not answer although the tunnel is up: the
// poller looks at once instead of at its next turn.
func (a *App) Unanswered() {
	a.mu.Lock()
	a.lastPollAt = time.Time{}
	a.mu.Unlock()
}

// Place returns the saved place of the window, nil if there is none.
func (a *App) Place() *WindowPlace {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.Window == nil {
		return nil
	}
	p := *a.state.Window
	return &p
}

// SetPlace saves the place of the window.
func (a *App) SetPlace(p WindowPlace) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.Window != nil && *a.state.Window == p {
		return
	}
	a.state.Window = &p
	a.saveWindowLocked()
}

// Implausible widths are ignored (App. I.2).
const minColumn, maxColumn, maxColumns = 20, 3000, 20

// Columns returns the saved widths of a table with n columns, nil if there are none.
func (a *App) Columns(table string, n int) []int {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.state.Columns[table]
	if len(w) != n || n > maxColumns || slices.ContainsFunc(w, func(x int) bool { return x < minColumn || x > maxColumn }) {
		return nil
	}
	return slices.Clone(w)
}

// SetColumns saves the widths of a table; nil forgets them.
func (a *App) SetColumns(table string, w []int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if slices.Equal(a.state.Columns[table], w) {
		return
	}
	m := maps.Clone(a.state.Columns)
	if m == nil {
		m = map[string][]int{}
	}
	if m[table] = slices.Clone(w); w == nil {
		delete(m, table)
	}
	a.state.Columns = m
	a.saveWindowLocked()
}

// saveWindowLocked: before the first poll there is no last_seq yet, and a state.json without it would
// make the whole journal look new; the poll saves both.
func (a *App) saveWindowLocked() {
	if a.stateKnown {
		a.saveStateLocked()
	}
}
