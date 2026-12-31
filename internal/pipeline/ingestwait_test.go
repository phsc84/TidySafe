package pipeline

import (
	"context"
	"testing"

	"github.com/phsc84/tidysafe/internal/control"
)

// The agent waits at the daemon until the user asks for a look (C236).
func TestIngestWait(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t, func(o *Options) { o.Loaded.Policy.Ingest.Enabled = true })
	wait := func(ms int64) control.IngestWaitResult {
		v, err := d.Handle(context.Background(), control.Command{Name: "ingest_wait", Args: &control.IngestWaitArgs{MaxMS: ms}})
		if err != nil {
			t.Fatal(err)
		}
		return v.(control.IngestWaitResult)
	}
	if wait(1).Look {
		t.Error("nobody has asked")
	}
	if !d.LookForUploads() || !d.LookForUploads() { // twice before the agent comes
		t.Error("uploads are switched on")
	}
	if !wait(30000).Look || wait(1).Look {
		t.Error("two clicks are one look")
	}
	if _, err := d.Handle(context.Background(), control.Command{Name: "ingest_wait"}); err == nil {
		t.Error("without arguments")
	}
}
