package pcapp

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/phsc84/tidysafe/internal/wire"
)

// The poller and what it tells the user (§20.7.4).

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
	case errors.Is(err, ErrMacOlder): // it answers, but not to this app
		a.mac, a.failedPolls, a.daemonDown, a.daemonShown = -1, 0, false, false
	case errors.Is(err, errBadRange):
		a.stateKnown = false // the journal is behind state.json (restored Mac): start again
	default:
		a.failedPolls++
		if errors.Is(err, ErrDaemonDown) || a.failedPolls >= failedPollsLimit {
			a.setDaemonDown()
		}
	}
	failure := ""
	if err != nil {
		failure = err.Error()
	}
	logIt := failure != a.pollFailure
	a.pollFailure = failure
	a.mu.Unlock()
	if logIt && err != nil {
		a.Log.Warn("poll failed", "error", failure)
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
	if a.toTellLocked(now) && now.Sub(a.state.LastSummaryBalloon) >= time.Duration(a.Cfg.NotifyMinIntervalSeconds)*time.Second {
		t, b := SummaryText(a.pending, s.Mode == "dry_run")
		out = append(out, note{kind: KindSummary, title: t, text: b, waiting: a.pending.Review > 0})
		a.pending, a.pendingSince, a.state.LastSummaryBalloon = wire.Counts{}, time.Time{}, now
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

// toTellLocked reports whether the pending counts are worth a notification: not for uploads that have no result
// yet, and for the first results not while others of the same batch are still being read (C225).
func (a *App) toTellLocked(now time.Time) bool {
	c := a.pending
	c.Ingested = 0
	if c == (wire.Counts{}) {
		a.pendingSince = time.Time{}
		return false
	}
	if a.pendingSince.IsZero() {
		a.pendingSince = now
	}
	done := c.FiledRule + c.FiledArchive + c.FiledLLM + c.Review + c.Duplicate + c.Errors
	return a.pending.Ingested <= done || now.Sub(a.pendingSince) >= moreWithin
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
