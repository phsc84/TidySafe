package pipeline

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
)

// TestUploadsNotTakenOver: the user is told of uploads that stay in the folder, and of an agent that is
// there but cannot work (C223).
func TestUploadsNotTakenOver(t *testing.T) {
	e := newEnv(t)
	on := func(o *Options) {
		o.Loaded.Policy.Ingest.Enabled, o.Loaded.Policy.Ingest.Source = true, filepath.Join(e.root, "upload")
	}
	d := e.start(on)
	beat := func(a control.IngestHeartbeatArgs) {
		t.Helper()
		if _, err := d.ingestCmd("ingest_heartbeat", &a); err != nil {
			t.Fatal(err)
		}
		d.do(d.ingestTick)
	}
	want := func(when, items string) {
		t.Helper()
		if got := d.attention(t); got != items {
			t.Errorf("%s: %q, want %q", when, got, items)
		}
	}
	beat(control.IngestHeartbeatArgs{Pending: 1})
	want("waiting", "")
	beat(control.IngestHeartbeatArgs{Left: 2, Blocked: true})
	want("left", "uploads_left:warning")
	if n := d.View().Counts["uploads_left"]; n != 2 {
		d.do(d.publish)
		if n = d.View().Counts["uploads_left"]; n != 2 {
			t.Errorf("count %d", n)
		}
	}
	for range 2 {
		e.clk.Advance(10 * time.Minute)
		beat(control.IngestHeartbeatArgs{Left: 2, Blocked: true})
	}
	want("blocked", "ingest_blocked:warning uploads_left:warning")
	d.stop()

	d = e.start(on) // the items stay until the agent says how it is
	d.do(d.ingestTick)
	want("after a start", "ingest_blocked:warning uploads_left:warning")
	beat(control.IngestHeartbeatArgs{Left: 2, Blocked: true})
	want("still so", "ingest_blocked:warning uploads_left:warning")
	beat(control.IngestHeartbeatArgs{})
	want("put right", "")
	beat(control.IngestHeartbeatArgs{Left: 1})
	want("again", "uploads_left:warning")
	d.do(func() { d.cfg.Policy.Ingest.Enabled = false })
	d.do(d.ingestTick)
	want("disabled", "")
	d.stop()
	if n := e.count("attention_changed", dataIs("kind", "uploads_left")); n != 4 {
		t.Errorf("uploads_left changed %d times", n)
	}
}
