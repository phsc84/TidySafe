package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/ingest"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// withIngest enables ingest with an upload folder of the test. The policy file cannot name it:
// ingest.source must be in iCloud Drive (§22.4.2).
func (e *env) withIngest(t *testing.T) func(*Options) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "tsi") // sun_path is limited to 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	os.MkdirAll(filepath.Join(e.root, "upload"), 0o755)
	return func(o *Options) {
		p := o.Loaded.Policy
		p.Ingest.Enabled, p.Ingest.Source = true, filepath.Join(e.root, "upload")
		p.Control.Socket = filepath.Join(dir, "c.sock")
		o.NoSocket = false
	}
}

func (e *env) agent(d *running) *ingest.Agent {
	var p *config.Policy
	d.do(func() { p = d.cfg.Policy })
	return ingest.New(ingest.Options{PolicyPath: e.policy, Loaded: &config.Loaded{Policy: p}, Version: "v-test", Clock: e.clk, Trash: filepath.Join(e.root, "mactrash")})
}

func (e *env) upload(name string, data []byte) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.root, "upload", name), data, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func requireMac(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the ingest agent runs on macOS only (SPEC D7)")
	}
}

// An upload goes through agent, socket, inbox and dry run; the same document again is known.
func TestIngestToDecision(t *testing.T) {
	requireMac(t)
	e := newEnv(t)
	d := e.startProcessing(t, e.withIngest(t))
	a := e.agent(d)
	ctx := context.Background()
	doc := docgen.TextPDF(invoiceText)
	e.upload("rechnung.pdf", doc)
	a.Round(ctx)
	e.clk.Advance(61 * time.Second)
	a.Round(ctx)
	if got := strings.Join(e.files("inbox"), " "); got != "rechnung.pdf" {
		t.Fatalf("inbox: %s", got)
	}
	d.waitDecided(t, 1)

	e.upload("nochmal.pdf", doc)
	a.Round(ctx)
	e.clk.Advance(61 * time.Second)
	a.Round(ctx)
	if got := strings.Join(e.files("inbox"), " "); got != "rechnung.pdf" {
		t.Errorf("a known document was copied: %s", got)
	}
	if got := strings.Join(e.files("upload"), " "); got != "_ingested/2026-12/nochmal.pdf _ingested/2026-12/rechnung.pdf" {
		t.Errorf("upload folder: %s", got)
	}
	st, _ := d.cmd(t, "status")
	if in, _ := st["ingest"].(map[string]any); in["running"] != true || in["source_ok"] != true {
		t.Errorf("status: %v", st["ingest"])
	}
	if n := d.queryInt(t, `SELECT SUM(value) FROM stats_daily WHERE key IN ('ingested', 'duplicate_skipped')`); n != 2 {
		t.Errorf("stats: %d", n)
	}

	// The document is gone from where the index has it: it is copied again, not skipped.
	os.Remove(filepath.Join(e.root, "inbox", "rechnung.pdf"))
	e.upload("drittes.pdf", doc)
	a.Round(ctx)
	e.clk.Advance(61 * time.Second)
	a.Round(ctx)
	if got := strings.Join(e.files("inbox"), " "); got != "drittes.pdf" {
		t.Errorf("inbox: %q", got)
	}

	d.stop()
	if e.count("ingest_started", nil) != 1 || e.count("ingest_intent", dataIs("known", true)) != 1 || e.count("ingest_intent", dataIs("known", false)) != 2 {
		t.Errorf("events: %v", eventNames(e.events()))
	}
	fileID, _ := executor.FileSHA256(filepath.Join(e.root, "inbox", "drittes.pdf"))
	for _, r := range e.events() {
		if strings.HasPrefix(r.Event, "ingest_") && (r.Actor != journal.ActorIngest || r.ActorID == nil || !strings.HasPrefix(*r.ActorID, "uid:")) {
			t.Errorf("%s: actor %s %v (I13)", r.Event, r.Actor, r.ActorID)
		}
		if r.Event == "ingest_result" && (r.FileID == nil || *r.FileID != fileID) {
			t.Errorf("ingest_result without file_id")
		}
	}
}

// waitDecided waits until n decisions are journaled, without a tick, a command or time going by.
func (r *running) waitDecided(t *testing.T, n int) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		got := 0
		r.do(func() { got = one[int](r.Daemon, `SELECT COUNT(*) FROM events WHERE event = 'decision'`) })
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d decisions, want %d", got, n)
		}
	}
}

// What the agent has brought is read at once; a file that is not the one it has announced waits (C226).
func TestDeliveredIsReadAtOnce(t *testing.T) {
	requireMac(t)
	e := newEnv(t)
	d := e.startProcessing(t, e.withIngest(t))
	if _, err := d.ingestCmd("ingest_hello", &control.IngestHelloArgs{SourceOK: true}); err != nil {
		t.Fatal(err)
	}
	bring := func(name string, data []byte, size int64) {
		t.Helper()
		sum, _ := executor.FileSHA256(writeTemp(t, data))
		v, err := d.ingestCmd("ingest_intent", &control.IngestIntentArgs{SrcName: name, DstName: name, Size: size, FileID: sum})
		if err != nil {
			t.Fatal(err)
		}
		e.inbox(name, data)
		if _, err := d.ingestCmd("ingest_result", &control.IngestResultArgs{IntentSeq: v.(control.IngestIntentResult).IntentSeq,
			Status: control.IngestOK, DstName: name, DonePath: "_ingested/2026-12/" + name}); err != nil {
			t.Fatal(err)
		}
	}
	other := docgen.TextPDF(invoiceText + "\nZwei")
	bring("other.pdf", other, int64(len(other))+1)
	doc := docgen.TextPDF(invoiceText)
	bring("rechnung.pdf", doc, int64(len(doc)))
	d.waitDecided(t, 1)
	d.stop()
	if e.count("file_detected", dataIs("original_name", "rechnung.pdf")) != 1 || e.count("file_detected", dataIs("original_name", "other.pdf")) != 0 {
		t.Errorf("events: %v", eventNames(e.events()))
	}
}

func (r *running) ingestCmd(name string, args any) (any, error) {
	return r.Handle(context.Background(), control.Command{Name: name, Args: args, Peer: control.Peer{UID: 501}})
}

func TestIngestCommands(t *testing.T) {
	e := newEnv(t)
	e.withIngest(t)
	on := func(o *Options) {
		o.Loaded.Policy.Ingest.Enabled, o.Loaded.Policy.Ingest.Source = true, filepath.Join(e.root, "upload")
	}
	fid := strings.Repeat("a", 64)
	intent := &control.IngestIntentArgs{SrcName: "a.pdf", DstName: "a.pdf", Size: 3, FileID: fid}
	hello := &control.IngestHelloArgs{Version: "v", SourceOK: true}

	d := e.start(on)
	if _, err := d.ingestCmd("ingest_intent", intent); code(err) != control.CodeConflict {
		t.Errorf("intent before hello: %v", err)
	}
	if v, err := d.ingestCmd("ingest_heartbeat", &control.IngestHeartbeatArgs{}); err != nil || !v.(control.IngestHeartbeatResult).Hello {
		t.Errorf("heartbeat before hello: %v %v", v, err)
	}
	if _, err := d.ingestCmd("ingest_hello", hello); err != nil {
		t.Fatal(err)
	}
	v, err := d.ingestCmd("ingest_intent", intent)
	if err != nil {
		t.Fatal(err)
	}
	seq := v.(control.IngestIntentResult).IntentSeq
	for range 2 {
		d.ingestCmd("ingest_deferred", &control.IngestDeferredArgs{SrcName: "b.pdf", Reason: "not_downloaded"})
	}
	d.stop()

	d = e.start(on) // the open intent survives both restarts (§22.4.3)
	v, err = d.ingestCmd("ingest_hello", hello)
	if err != nil {
		t.Fatal(err)
	}
	open := v.(control.IngestHelloResult).Open
	if len(open) != 1 || open[0] != (control.IngestOpen{IntentSeq: seq, SrcName: "a.pdf", DstName: "a.pdf", Size: 3, FileID: fid}) {
		t.Errorf("open intents: %+v", open)
	}

	// Halted and kill switch: nothing new, but the result of what has happened is recorded.
	d.do(func() { d.halt(HaltCircuitBreaker, "") })
	for _, c := range []struct {
		name string
		args any
	}{{"ingest_hello", hello}, {"ingest_intent", intent}} {
		if _, err := d.ingestCmd(c.name, c.args); code(err) != control.CodeHalted {
			t.Errorf("%s while halted: %v", c.name, err)
		}
	}
	if _, err := d.ingestCmd("ingest_result", &control.IngestResultArgs{IntentSeq: seq, Status: "failed", Error: "copy"}); err != nil {
		t.Errorf("result while halted: %v", err)
	}
	if _, err := d.cmd(t, "resume"); err != nil {
		t.Fatal(err)
	}
	e.setKillSwitch(true)
	if _, err := d.ingestCmd("ingest_intent", intent); code(err) != control.CodeKillSwitch {
		t.Errorf("intent with kill switch: %v", err)
	}
	e.setKillSwitch(false)
	if _, err := d.ingestCmd("ingest_result", &control.IngestResultArgs{IntentSeq: seq, Status: "ok"}); code(err) != control.CodeConflict {
		t.Errorf("second result: %v", err)
	}
	if _, err := d.ingestCmd("ingest_result", &control.IngestResultArgs{IntentSeq: 1, Status: "ok"}); code(err) != control.CodeNotFound {
		t.Errorf("result for another event: %v", err)
	}
	d.stop()
	if e.count("ingest_deferred", nil) != 1 || e.count("ingest_intent", nil) != 1 || e.count("ingest_result", nil) != 1 {
		t.Errorf("events: %v", eventNames(e.events()))
	}

	d = e.start() // ingest disabled
	if _, err := d.ingestCmd("ingest_hello", hello); code(err) != control.CodeConflict {
		t.Errorf("hello while disabled: %v", err)
	}
}

func TestIngestStale(t *testing.T) {
	e := newEnv(t)
	d := e.start(func(o *Options) {
		o.Loaded.Policy.Ingest.Enabled, o.Loaded.Policy.Ingest.Source = true, filepath.Join(e.root, "upload")
	})
	stale := func() bool {
		st, err := d.cmd(t, "status")
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(attentionKinds(st), "ingest_stale")
	}
	hello := func() {
		if _, err := d.ingestCmd("ingest_hello", &control.IngestHelloArgs{SourceOK: true}); err != nil {
			t.Fatal(err)
		}
	}
	e.clk.Advance(14 * time.Minute)
	d.do(d.ingestTick)
	if stale() {
		t.Error("stale before stale_after")
	}
	e.clk.Advance(2 * time.Minute) // the agent never came: attention, but nothing has stopped
	d.do(d.ingestTick)
	d.do(d.ingestTick)
	if !stale() {
		t.Error("ingest_stale missing")
	}
	hello()
	if stale() {
		t.Error("ingest_stale stays after hello")
	}
	e.clk.Advance(16 * time.Minute)
	d.do(d.ingestTick)
	if !stale() {
		t.Error("ingest_stale missing after the agent stopped")
	}
	v, err := d.ingestCmd("ingest_heartbeat", &control.IngestHeartbeatArgs{})
	if err != nil || !v.(control.IngestHeartbeatResult).Hello || stale() {
		t.Errorf("heartbeat after the pause: %v %v", v, err)
	}
	d.stop()
	if e.count("ingest_stopped", dataIs("reason", "stale")) != 1 || e.count("attention_changed", dataIs("kind", "ingest_stale")) != 4 {
		t.Errorf("events: %v", eventNames(e.events()))
	}
}

// Commands of the agent are answered between two files of a scan.
func TestIngestDuringScan(t *testing.T) {
	requireMac(t)
	e := newEnv(t)
	d := e.start(func(o *Options) {
		o.Loaded.Policy.Ingest.Enabled, o.Loaded.Policy.Ingest.Source = true, filepath.Join(e.root, "upload")
	})
	e.inbox("a.pdf", []byte("x"))
	done := make(chan error, 1)
	d.do(func() {
		go func() {
			_, err := d.ingestCmd("ingest_heartbeat", &control.IngestHeartbeatArgs{Pending: 7})
			done <- err
		}()
		for len(d.quick) == 0 {
			time.Sleep(time.Millisecond)
		}
		d.runScan("timer", false)
		if d.ingest.pending != 7 {
			t.Error("the command waited for the end of the scan")
		}
	})
	if err := <-done; err != nil {
		t.Error(err)
	}
}
