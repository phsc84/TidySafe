package ingest

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/fsx"
)

func (r *rig) lastBeat() control.IngestHeartbeatArgs {
	r.t.Helper()
	if len(r.beats) == 0 {
		r.t.Fatal("no heartbeat")
	}
	return r.beats[len(r.beats)-1]
}

// TestUploadsLeft: what the agent never takes over is counted after an hour, and the log names it (C223).
func TestUploadsLeft(t *testing.T) {
	r := newRig(t)
	r.upload("notes.docx", "x")
	r.upload("half.pdf", "%PDF-1.4 still loading")
	r.upload("locked.pdf", pdf)
	os.Chmod(filepath.Join(r.source, "locked.pdf"), 0)
	r.upload("cloud.pdf", pdf)
	r.lstat = func(p string, i fsx.Info) (fsx.Info, error) {
		i.Dataless = filepath.Base(p) == "cloud.pdf" // has an attention item of its own
		return i, nil
	}
	os.Mkdir(filepath.Join(r.source, "folder"), 0o755)
	r.upload("folder/in.pdf", pdf)
	r.upload("x.tmp", "x")
	r.upload("good.pdf", pdf+"good") // makes _ingested
	r.settle()
	r.clk.Advance(50 * time.Minute)
	r.round()
	if hb := r.lastBeat(); hb.Left != 0 || hb.Blocked {
		t.Errorf("within the hour: %+v", hb)
	}
	for range 3 {
		r.clk.Advance(6 * time.Minute)
		r.round()
	}
	if hb := r.lastBeat(); hb.Left != 4 || hb.NotDownloaded != 1 {
		t.Errorf("after an hour: %+v", hb)
	}
	for _, c := range []string{`{"src_name":"notes.docx","reason":"unsupported"}`, `{"src_name":"half.pdf","reason":"not_stable"}`,
		`{"src_name":"locked.pdf","reason":"not_stable"}`, `{"src_name":"folder","reason":"unsupported"}`} {
		if r.count("ingest_deferred "+c) != 1 {
			t.Errorf("missing or repeated: %s in %v", c, r.calls)
		}
	}
	// The user takes them out, or puts them right.
	os.Remove(filepath.Join(r.source, "notes.docx"))
	os.RemoveAll(filepath.Join(r.source, "folder"))
	r.upload("half.pdf", pdf+"complete")
	os.Chmod(filepath.Join(r.source, "locked.pdf"), 0o644)
	r.round()
	r.clk.Advance(6 * time.Minute)
	r.round()
	if hb := r.lastBeat(); hb.Left != 0 {
		t.Errorf("put right: %+v, %s", hb, tree(r.source))
	}
}

// TestQueuedIsNotLeft: more files than one scan takes only wait for their turn, also after a long halt.
func TestQueuedIsNotLeft(t *testing.T) {
	r := newRig(t)
	r.a.p.Ingest.MaxFilesPerScan = 1
	r.upload("a.pdf", pdf+"a")
	r.upload("b.pdf", pdf+"b")
	r.round()
	r.fail["ingest_intent"], r.fail["ingest_hello"] = control.Errorf(control.CodeHalted, "x"), control.Errorf(control.CodeHalted, "x")
	r.clk.Advance(2 * time.Hour)
	r.round()
	if hb := r.lastBeat(); hb.Left != 0 {
		t.Errorf("halted: %+v", hb)
	}
	r.fail = map[string]error{}
	r.clk.Advance(6 * time.Minute)
	r.round()
	if hb := r.lastBeat(); hb.Left != 0 || hb.Pending != 1 || r.count("ingest_deferred") != 0 {
		t.Errorf("one of two taken: %+v, %v", hb, r.calls)
	}
}

// TestBlockedAgent: an agent that is there, but cannot work, says so (C223).
func TestBlockedAgent(t *testing.T) {
	r := newRig(t)
	r.round()
	if r.lastBeat().Blocked {
		t.Error("blocked from the start")
	}
	for name, dir := range map[string]string{"upload folder": r.source, "inbox": r.inbox} {
		os.Rename(dir, dir+"2")
		r.clk.Advance(6 * time.Minute)
		r.round()
		if !r.lastBeat().Blocked {
			t.Errorf("%s gone: not blocked", name)
		}
		os.Rename(dir+"2", dir)
		r.clk.Advance(6 * time.Minute)
		r.round()
		if r.lastBeat().Blocked {
			t.Errorf("%s back: still blocked", name)
		}
	}
	r = newRig(t)
	r.inbox += "-of-the-daemon"
	r.round()
	if !r.lastBeat().Blocked {
		t.Error("other folders than the daemon: not blocked")
	}
}

// TestQueuedThenRefused: a file that waited for its turn and then no longer fits the settings is left (C223).
func TestQueuedThenRefused(t *testing.T) {
	r := newRig(t)
	r.a.p.Ingest.MaxFilesPerScan = 1
	r.upload("a.pdf", pdf+"a")
	r.upload("b.pdf", pdf+"b")
	r.settle()
	r.a.p.Runtime.MaxFileSizeMB = 0
	for range 2 {
		r.clk.Advance(61 * time.Minute)
		r.round()
	}
	if hb := r.lastBeat(); hb.Left != 1 {
		t.Errorf("too large by new settings: %+v, %v", hb, r.calls)
	}
}
