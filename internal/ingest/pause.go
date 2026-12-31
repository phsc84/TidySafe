package ingest

import (
	"context"
	"encoding/json"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
)

// Between two rounds (§22.4.3, C236). The daemon cannot call the agent, so the agent waits at the daemon: the
// answer comes when the time is up, or at once if the user asks for a look.

const (
	hurryFor    = 20 * time.Second // after the user has asked: iCloud may still be bringing the file
	hurryEvery  = time.Second
	hurryStable = 2 * time.Second // instead of runtime.stable_after
)

// pause waits for the next round. false: the agent ends.
func (a *Agent) pause(ctx context.Context) bool {
	if a.hurrying() {
		return sleep(ctx, hurryEvery)
	}
	end := time.Now().Add(a.p.Runtime.ScanInterval.D())
	for ctx.Err() == nil {
		left := time.Until(end)
		if left < time.Millisecond {
			return true
		}
		part := min(left, control.MaxIngestWait)
		start := time.Now()
		if a.asked(ctx, part) {
			a.hurry = a.clk.Now().Add(hurryFor)
			return true
		}
		if time.Since(start) < part/2 { // no daemon, or an older one: it did not wait
			return sleep(ctx, time.Until(end))
		}
	}
	return false
}

// asked waits at the daemon for up to max. An error is no answer; the next round finds out more.
func (a *Agent) asked(ctx context.Context, max time.Duration) bool {
	cctx, cancel := context.WithTimeout(ctx, max+5*time.Second)
	defer cancel()
	send, done := a.sender(), make(chan bool, 1)
	go func() {
		raw, err := send(cctx, "ingest_wait", control.IngestWaitArgs{MaxMS: max.Milliseconds()})
		var res control.IngestWaitResult
		done <- err == nil && json.Unmarshal(raw, &res) == nil && res.Look
	}()
	select {
	case look := <-done:
		return look
	case <-ctx.Done(): // the program ends, and the call with it
		return false
	}
}

func (a *Agent) hurrying() bool { return a.clk.Now().Before(a.hurry) }

// stableAfter is how long an upload has to be unchanged.
func (a *Agent) stableAfter() time.Duration {
	d := a.p.Runtime.StableAfter.D()
	if a.hurrying() {
		return min(d, hurryStable)
	}
	return d
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
