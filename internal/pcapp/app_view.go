package pcapp

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/wire"
)

// What the app shows of its state: the icon, its text and the notifications (§20.7).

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
	v := a.stateLocked(now)
	v.Tooltip = Truncate(a.tooltipLocked(v), 127)

	since := v.Since.Local().Format("15:04")
	switch v.Icon {
	case IconOffline:
		v.Status = "Offline since " + since + " — retrying"
	case IconDaemonDown:
		v.Status = "Daemon down since " + since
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

// stateLocked is the state with its cause, without the texts made of it.
func (a *App) stateLocked(now time.Time) View {
	switch {
	case a.DataErr != nil:
		return View{Icon: IconError, Name: "Error", Cause: a.DataErr.Error()}
	case errors.Is(a.cause, ErrHostKey):
		return View{Icon: IconError, Name: "Blocked", Cause: "the Mac's identity has changed: if it was reinstalled or replaced, run setup; else do not connect"}
	case errors.Is(a.cause, ErrAuth):
		return View{Icon: IconError, Name: "Error", Cause: "key not authorized on the Mac: run setup"}
	case a.tokenRejected:
		return View{Icon: IconError, Name: "Error", Cause: "the Mac does not know this PC any more: run setup"}
	case !a.up && now.Sub(a.downSince) > connectGrace:
		v := View{Icon: IconOffline, Name: "Offline", Since: a.downSince}
		if a.cause != nil {
			v.Cause = a.cause.Error()
		}
		return v
	case !a.up:
		return View{Icon: IconConnecting, Name: "Connecting"}
	case a.daemonDown:
		return View{Icon: IconDaemonDown, Name: "Daemon down", Since: a.daemonSince, Cause: "TidySafe does not answer on the Mac"}
	case a.anchorCritical || a.hasSeverity("critical"):
		return View{Icon: IconCritical, Name: "Critical"}
	case a.hasSeverity("warning"):
		return View{Icon: IconAttention, Name: "Attention"}
	case a.mac < 0:
		return View{Icon: IconConnected, Name: "Mac older than the app"}
	case a.mac > 0:
		return View{Icon: IconConnected, Name: "Mac newer than the app"}
	case !a.polled:
		return View{Icon: IconConnecting, Name: "Connecting"}
	}
	return View{Icon: IconConnected, Name: "Connected"}
}

// tooltipLocked is the state in one line, with what is to review.
func (a *App) tooltipLocked(v View) string {
	tip := "TidySafe — " + strings.ToLower(v.Name)
	if v.Icon == IconError {
		return tip + ": " + v.Cause
	}
	if a.sum == nil || !a.up {
		return tip
	}
	for _, it := range a.sum.Attention {
		if it.Kind == "review_open" && it.Count > 0 {
			tip += fmt.Sprintf(" · %d to review", it.Count)
		}
	}
	if a.sum.Mode == "dry_run" {
		tip += " · dry run"
	}
	return tip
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

// Truncate shortens s to at most n runes, ending with "…" when cut.
func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
