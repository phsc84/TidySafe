package ingest

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
)

// While the user waits for an upload, it is taken after 2 seconds instead of stable_after (C236).
func TestHurry(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	r.round()
	r.clk.Advance(3 * time.Second)
	r.round()
	r.want("a.pdf", "")
	r.a.hurry = r.clk.Now().Add(hurryFor)
	r.round()
	r.want("_ingested/2027-01/a.pdf", "a.pdf")
	r.clk.Advance(hurryFor)
	if r.a.hurrying() || r.a.stableAfter() != time.Minute {
		t.Error("it goes on hurrying")
	}
}

// Between two rounds the agent waits at the daemon, and a look the user asks for comes at once.
func TestPause(t *testing.T) {
	r := newRig(t)
	r.a.p.Runtime.ScanInterval = config.Duration(10 * time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	look := true
	r.a.opts.Call = func(_ context.Context, cmd string, args any) (json.RawMessage, error) {
		if a, ok := args.(control.IngestWaitArgs); !ok || cmd != "ingest_wait" || a.MaxMS != control.MaxIngestWait.Milliseconds() {
			t.Errorf("%s %+v", cmd, args)
		}
		if look {
			return json.RawMessage(`{"look":true}`), nil
		}
		select {} // the daemon does not answer
	}
	start := time.Now()
	if !r.a.pause(ctx) || !r.a.hurrying() || time.Since(start) > 5*time.Second {
		t.Errorf("no look: %s", time.Since(start))
	}
	r.a.hurry, look = time.Time{}, false
	time.AfterFunc(200*time.Millisecond, cancel)
	if start = time.Now(); r.a.pause(ctx) || time.Since(start) > 5*time.Second {
		t.Errorf("the agent does not end: %s", time.Since(start))
	}

	// An older daemon does not know the command: the usual interval counts.
	r.a.p.Runtime.ScanInterval = config.Duration(300 * time.Millisecond)
	calls := 0
	r.a.opts.Call = func(context.Context, string, any) (json.RawMessage, error) {
		calls++
		return nil, control.Errorf(control.CodeBadRequest, "unknown command")
	}
	if start = time.Now(); !r.a.pause(context.Background()) || time.Since(start) < 250*time.Millisecond || calls != 1 || r.a.hurrying() {
		t.Errorf("%s, %d calls", time.Since(start), calls)
	}
}
