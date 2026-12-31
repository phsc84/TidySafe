package pcapp

import (
	"bytes"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/wire"
)

// next polls 10 s later, with what has happened since.
func (h *harness) next(c wire.Counts) []string {
	h.daemon.set(func(d *fakeDaemon) { d.tail++; d.summary.Counts = c })
	h.clk.Advance(10 * time.Second)
	h.poll()
	return h.shell.take()
}

// An upload alone is no news; the first results wait for the rest of the batch, but not for long (C225).
func TestAppUploadsWithoutResult(t *testing.T) {
	h := newHarness(t)
	h.up()
	if b := h.next(wire.Counts{Ingested: 1}); len(b) != 0 {
		t.Errorf("an upload without a result: %v", b)
	}
	if b := h.next(wire.Counts{Review: 1}); len(b) != 1 || b[0] != "TidySafe: 1 to review | 1 upload taken in" {
		t.Errorf("with its result: %v", b)
	}

	h.clk.Advance(10 * time.Minute)
	if b := h.next(wire.Counts{Ingested: 3, Review: 1}); len(b) != 0 {
		t.Errorf("two are still being read: %v", b)
	}
	if b := h.next(wire.Counts{FiledRule: 1, Duplicate: 1}); len(b) != 1 || !strings.HasPrefix(b[0], "TidySafe: 1 filed · 1 to review · 1 duplicate |") {
		t.Errorf("the whole batch: %v", b)
	}

	h.clk.Advance(10 * time.Minute)
	h.next(wire.Counts{Ingested: 2, Review: 1})
	for range 11 {
		if b := h.next(wire.Counts{}); len(b) != 0 {
			t.Fatalf("within 2 minutes: %v", b)
		}
	}
	if b := h.next(wire.Counts{}); len(b) != 1 {
		t.Errorf("after 2 minutes: %v", b)
	}
}

// While the token is refused, the Mac is asked every 2 minutes only.
func TestAppPollsSlowlyWhenRefused(t *testing.T) {
	h := newHarness(t)
	h.up()
	h.daemon.set(func(d *fakeDaemon) { d.status = 401 })
	h.clk.Advance(10 * time.Second)
	h.poll()
	h.clk.Advance(119 * time.Second)
	h.app.Tick(h.ctx)
	if len(h.pollsAfter(50*time.Millisecond)) != 2 {
		t.Error("asked too early")
	}
	h.clk.Advance(time.Second)
	h.app.Tick(h.ctx)
	waitFor(t, func() bool { return len(h.pollsAfter(0)) == 3 })
}

func (h *harness) pollsAfter(d time.Duration) []string {
	time.Sleep(d)
	h.daemon.mu.Lock()
	defer h.daemon.mu.Unlock()
	return append([]string(nil), h.daemon.afters...)
}

// The same failure is logged once, and a poll without news does not write state.json.
func TestAppPollFailureLoggedOnce(t *testing.T) {
	h := newHarness(t)
	h.up()
	var log bytes.Buffer
	h.app.Log = slog.New(slog.NewTextHandler(&log, nil))
	fail := func(status int) {
		h.daemon.set(func(d *fakeDaemon) { d.status = status })
		h.clk.Advance(10 * time.Second)
		h.poll()
	}
	for _, s := range []int{500, 500, 500, 0, 500} {
		fail(s)
	}
	if n := strings.Count(log.String(), "poll failed"); n != 2 {
		t.Errorf("%d times in the log:\n%s", n, log.String())
	}

	fail(0)
	os.Remove(h.app.Files.State())
	h.clk.Advance(10 * time.Second)
	h.poll()
	if _, err := os.Stat(h.app.Files.State()); err == nil {
		t.Error("written without a change")
	}
	h.next(wire.Counts{})
	if s, ok := LoadState(h.app.Files.State()); !ok || s.LastSeq != 101 {
		t.Errorf("not written after a change: %+v", s)
	}
}
