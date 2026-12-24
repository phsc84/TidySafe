package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/secrets"
)

func requireUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the daemon needs unix file locking and paths (SPEC D7); run on the Mac")
	}
}

// fakeProber returns configurable probe results.
type fakeProber struct {
	mu         sync.Mutex
	llmErr     error
	archiveErr error
	freeMB     uint64
	diskErr    error
	egressErr  error
	llmUserErr error
}

func (f *fakeProber) LLM(context.Context) (llm.ModelInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return llm.ModelInfo{Provider: "ollama", Model: "m", Digest: "d1"}, f.llmErr
}
func (f *fakeProber) Archive() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.archiveErr
}
func (f *fakeProber) DiskFreeMB() (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.freeMB, f.diskErr
}
func (f *fakeProber) Egress(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.egressErr
}
func (f *fakeProber) LLMUser() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.llmUserErr
}
func (f *fakeProber) set(fn func(*fakeProber)) { f.mu.Lock(); fn(f); f.mu.Unlock() }

// env is a temp installation: roots, policy, kill-switch path.
type env struct {
	t      *testing.T
	root   string
	policy string
	kill   string
	src    string // policy text
	clk    *clock.Fake
	prober *fakeProber
	last   *running // started last
}

func newEnv(t *testing.T) *env {
	t.Helper()
	requireUnix(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"inbox", "review", "duplicates", "archive", "state", "rules", "etc"} {
		os.MkdirAll(filepath.Join(root, d), 0o750)
	}
	src := strings.ReplaceAll(string(configs.PolicyExample), "/opt/homebrew/bin/", "ROOT/tools/") // S8: four tools
	for old, new := range map[string]string{
		"/Volumes/Data/tidysafe/inbox":                   "ROOT/inbox",
		"/Volumes/Data/tidysafe/review":                  "ROOT/review",
		"/Volumes/Data/tidysafe/duplicates":              "ROOT/duplicates",
		"archive_root: /Volumes/Data/Archive":            "archive_root: ROOT/archive",
		"state_dir: /Users/tidysafe/state":               "state_dir: ROOT/state",
		"rules_repo: /Users/tidysafe/rules":              "rules_repo: ROOT/rules",
		"kill_switch_file: /usr/local/etc/tidysafe/STOP": "kill_switch_file: ROOT/etc/STOP",
		"file: /Users/tidysafe/state/secrets.yaml":       "file: ROOT/state/secrets.yaml",
		"allowed_uids: [501]":                            fmt.Sprintf("allowed_uids: [%d]", os.Getuid()),
		"  enabled: true\n  source:":                     "  enabled: false\n  source:",
		"  llm:\n    enabled: true":                      "  llm:\n    enabled: false",
		"/usr/bin/git":                                   "ROOT/tools/git",
		"/usr/bin/sips":                                  "ROOT/tools/sips",
	} {
		if !strings.Contains(src, old) {
			t.Fatalf("example policy lacks %q", old)
		}
		src = strings.Replace(src, old, new, 1)
	}
	src = strings.ReplaceAll(src, "ROOT", root)
	e := &env{t: t, root: root, policy: filepath.Join(root, "etc", "policy.yaml"), kill: filepath.Join(root, "etc", "STOP"),
		src: src, clk: clock.NewFake(time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)), prober: &fakeProber{freeMB: 100000}}
	e.install()
	e.writePolicy(src)
	return e
}

// install completes the temp installation so that the startup checks S2–S13 pass (§6.7, J.1).
func (e *env) install() {
	t, root := e.t, e.root
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(filepath.Join(root, "tools"), 0o755)
	for _, tool := range []string{"pdfinfo", "pdftotext", "pdftoppm", "tesseract", "git", "sips"} { // S8
		p := filepath.Join(root, "tools", tool)
		must(os.WriteFile(p, []byte("#!/bin/sh\n"), 0o555))
		must(os.Chmod(p, 0o555))
	}
	must(os.WriteFile(filepath.Join(root, "archive", ".tidysafe-root"), []byte(testArchiveID+"\n"), 0o640)) // S4
	must(os.Mkdir(filepath.Join(root, "archive", ProbeDir), 0o750))                                         // S5
	must(os.MkdirAll(filepath.Join(root, "rules", ".git"), 0o750))                                          // S10
	must(os.WriteFile(filepath.Join(root, "rules", ".git", "config"), []byte("[core]\n\tbare = false\n"), 0o640))
	must(os.WriteFile(filepath.Join(root, "rules", RulesFile), configs.RulesExample, 0o640)) // S12
	sf := filepath.Join(root, "state", "secrets.yaml")                                       // S9
	_, err := secrets.NewPCToken(sf, os.Getuid(), "PC", time.Now(), nil)
	must(err)
	t.Cleanup(func() { os.Chmod(filepath.Join(root, "etc"), 0o755) }) // so TempDir can be removed
}

const testArchiveID = "00000000-0000-4000-8000-000000000000"

// asAdmin runs fn with the policy directory writable, as the admin user would (S6: the daemon
// user must not be able to write it).
func (e *env) asAdmin(fn func()) {
	etc := filepath.Join(e.root, "etc")
	os.Chmod(etc, 0o755)
	os.Chmod(e.policy, 0o644)
	fn()
	os.Chmod(e.policy, 0o444)
	os.Chmod(etc, 0o555)
}

func (e *env) setKillSwitch(present bool) {
	e.asAdmin(func() {
		if present {
			os.WriteFile(e.kill, []byte("stop"), 0o640)
		} else {
			os.Remove(e.kill)
		}
	})
}

func (e *env) writePolicy(src string) {
	e.t.Helper()
	var err error
	e.asAdmin(func() { err = os.WriteFile(e.policy, []byte(src), 0o640) })
	if err != nil {
		e.t.Fatal(err)
	}
	// Make the change visible to the mtime/size check even within one second.
	future := time.Now().Add(time.Duration(len(src)) * time.Millisecond)
	os.Chtimes(e.policy, future, future)
}

// testLog shows the warnings and errors of the daemon with a test that fails.
type testLog struct{ t *testing.T }

func (l testLog) Write(b []byte) (int, error) {
	l.t.Log(strings.TrimSpace(string(b)))
	return len(b), nil
}

// running is a started daemon whose Run loop is active.
type running struct {
	*Daemon
	cancel context.CancelFunc
	done   chan struct{}
}

func (e *env) start(opts ...func(*Options)) *running {
	e.t.Helper()
	loaded, err := config.Load(e.policy)
	if err != nil {
		e.t.Fatal(err)
	}
	o := Options{PolicyPath: e.policy, Loaded: loaded, Version: "v-test", Clock: e.clk, Prober: e.prober,
		Logger:         slog.New(slog.NewTextHandler(testLog{e.t}, &slog.HandlerOptions{Level: slog.LevelWarn})),
		HealthInterval: time.Hour, NoSocket: true, NoHealthLoop: true}
	for _, f := range opts {
		f(&o)
	}
	d, err := Start(o)
	if err != nil {
		e.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{Daemon: d, cancel: cancel, done: make(chan struct{})}
	e.last = r
	go func() { d.Run(ctx, func() string { return "SIGTERM" }); close(r.done) }()
	e.t.Cleanup(r.stop)
	r.probe() // the first health round, as the health goroutine does at start
	return r
}

// probe applies one health round in the worker (deterministic replacement for healthLoop).
func (r *running) probe() {
	r.do(func() { r.applyHealth(runProbes(context.Background(), r.prober)) })
}

func (r *running) stop() {
	select {
	case <-r.done:
		return
	default:
	}
	r.cancel()
	<-r.done
}

func (r *running) do(fn func()) {
	if _, err := r.Do(context.Background(), func() (any, error) { fn(); return nil, nil }); err != nil {
		panic(err)
	}
}

func (r *running) cmd(t *testing.T, name string) (map[string]any, error) {
	t.Helper()
	v, err := r.Handle(context.Background(), control.Command{Name: name, Peer: control.Peer{UID: 501}})
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(v)
	var m map[string]any
	json.Unmarshal(b, &m)
	return m, nil
}

// put journals an event with data as an old or another version could have written it.
func (d *Daemon) put(name, fileID string, data map[string]any) {
	d.appendAs(journal.Event{Event: name, Actor: journal.ActorDaemon, FileID: fileID, Data: data})
}

// events reads the journal (replay, read-only).
func (e *env) events() []journal.Record {
	e.t.Helper()
	var out []journal.Record
	if err := journal.Replay(filepath.Join(e.root, "state", "audit"), 0, func(r journal.Record) error { out = append(out, r); return nil }); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) count(event string, match func(journal.Record) bool) int {
	n := 0
	for _, r := range e.events() {
		if r.Event == event && (match == nil || match(r)) {
			n++
		}
	}
	return n
}

func dataIs(key string, want any) func(journal.Record) bool {
	return func(r journal.Record) bool { return fmt.Sprint(r.Data[key]) == fmt.Sprint(want) }
}

func code(err error) string {
	var pe *control.Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func attentionKinds(st map[string]any) string {
	var kinds []string
	for _, a := range st["attention"].([]any) {
		kinds = append(kinds, a.(map[string]any)["kind"].(string))
	}
	return strings.Join(kinds, ",")
}

func TestStartStatusStop(t *testing.T) {
	e := newEnv(t)
	os.MkdirAll(filepath.Join(e.root, "state", "tmp", "old"), 0o700)
	os.WriteFile(filepath.Join(e.root, "state", "tmp", "old", "x"), nil, 0o600)
	d := e.start()
	st, err := d.cmd(t, "status")
	if err != nil {
		t.Fatal(err)
	}
	if st["mode"] != "dry_run" || st["halted"] != nil || st["kill_switch"] != false || len(st["fingerprint"].(string)) != 64 || st["index_ok"] != true {
		t.Errorf("status = %v", st)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.root, "state", "tmp")); len(entries) != 0 {
		t.Error("state/tmp not cleaned at start (§8.1)")
	}
	if fi, err := os.Stat(filepath.Join(e.root, "state", "sender.key")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("sender.key: %v", err)
	}
	if _, err := d.cmd(t, "explode"); code(err) != control.CodeNotImplemented {
		t.Errorf("unknown command: %v, want not_implemented", err)
	}
	d.stop()
	if e.count("daemon_started", nil) != 1 || e.count("config_loaded", dataIs("trigger", "start")) != 1 ||
		e.count("daemon_stopped", dataIs("signal", "SIGTERM")) != 1 || e.count("health", dataIs("ok", true)) != 5 { // llm, archive, disk, egress, llm_user
		t.Errorf("events: %v", eventNames(e.events()))
	}
	// The digest learned at start is part of the fingerprint (§8.5).
	if e.count("config_loaded", dataIs("model_digest", "d1")) != 1 {
		t.Error("model digest from the first probe missing in config_loaded")
	}
}

func eventNames(recs []journal.Record) []string {
	var out []string
	for _, r := range recs {
		out = append(out, r.Event)
	}
	return out
}

func TestHaltPersistsAcrossRestart(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	d.do(func() { d.halt(HaltCircuitBreaker, "5 errors"); d.halt(HaltIndexFailure, "ignored while halted") })
	d.stop()
	if e.count("halted", nil) != 1 {
		t.Errorf("halted logged %d times", e.count("halted", nil))
	}
	b, err := os.ReadFile(filepath.Join(e.root, "state", HaltFile))
	if err != nil || !strings.Contains(string(b), `"reason":"circuit_breaker"`) {
		t.Fatalf("halt.json: %s %v", b, err)
	}

	d = e.start() // I9: the halted state survives a restart
	st, _ := d.cmd(t, "status")
	if h, _ := st["halted"].(map[string]any); h["reason"] != "circuit_breaker" || !strings.Contains(attentionKinds(st), "halted") {
		t.Fatalf("after restart: %v", st)
	}
	if _, err := d.cmd(t, "resume"); err != nil {
		t.Fatal(err)
	}
	st, _ = d.cmd(t, "status")
	if st["halted"] != nil || strings.Contains(attentionKinds(st), "halted") {
		t.Errorf("after resume: %v", st)
	}
	if _, err := os.Stat(filepath.Join(e.root, "state", HaltFile)); !errors.Is(err, os.ErrNotExist) {
		t.Error("halt.json still present")
	}
	d.stop()
	if e.count("resumed", func(r journal.Record) bool { return r.Actor == "user" && r.ActorID != nil && *r.ActorID == "uid:501" }) != 1 {
		t.Error("resumed not logged as user uid:501 (I13)")
	}
}

func TestKillSwitch(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	d.do(func() { d.halt(HaltCircuitBreaker, "") })
	e.setKillSwitch(true)
	d.do(d.tick)
	d.do(d.tick)
	if _, err := d.cmd(t, "resume"); code(err) != control.CodeKillSwitch {
		t.Errorf("resume with kill switch: %v", err)
	}
	if st, _ := d.cmd(t, "status"); st["kill_switch"] != true || !strings.Contains(attentionKinds(st), "kill_switch") {
		t.Errorf("status: %v", st)
	}
	e.setKillSwitch(false)
	d.do(d.tick)
	if _, err := d.cmd(t, "resume"); err != nil {
		t.Errorf("resume after removal: %v", err)
	}
	if _, err := os.Stat(e.kill); !errors.Is(err, os.ErrNotExist) {
		t.Error("the daemon must not create the kill switch (I10)")
	}
	d.stop()
	if on, off := e.count("kill_switch", dataIs("present", true)), e.count("kill_switch", dataIs("present", false)); on != 1 || off != 1 {
		t.Errorf("kill_switch events: on %d, off %d (once per change)", on, off)
	}
}

func TestIndexFailureHaltsAndRecovers(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	d.do(func() { d.apply = func(journal.Record) error { return errors.New("disk I/O error") } })
	if _, err := d.cmd(t, "reload"); err != nil {
		t.Fatal(err)
	}
	st, _ := d.cmd(t, "status")
	if h, _ := st["halted"].(map[string]any); h["reason"] != HaltIndexFailure || st["index_ok"] != false {
		t.Fatalf("status: %v", st)
	}
	d.do(func() { d.apply = d.ix.Apply })
	if _, err := d.cmd(t, "resume"); err != nil { // the journal is complete: catch-up repairs the index
		t.Fatalf("resume: %v", err)
	}
	st, _ = d.cmd(t, "status")
	if st["halted"] != nil || st["index_ok"] != true || st["last_seq"] != float64(len(e.events())) {
		t.Errorf("after resume: %v (journal has %d records)", st, len(e.events()))
	}
}

// failingJournal simulates a journal that cannot be written (disk full, I/O error).
type failingJournal struct{ journalWriter }

func (failingJournal) Append(journal.Event) (journal.Record, error) {
	return journal.Record{}, errors.New("no space left on device")
}

func TestJournalFailureHalts(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	d.do(func() { d.j = failingJournal{d.j} })
	d.cmd(t, "reload")
	b, err := os.ReadFile(filepath.Join(e.root, "state", HaltFile))
	if err != nil || !strings.Contains(string(b), HaltJournalFailure) || !strings.Contains(string(b), `"seq":0`) {
		t.Fatalf("halt.json: %s %v", b, err)
	}
	if _, err := d.cmd(t, "resume"); code(err) != control.CodeConflict {
		t.Errorf("resume after journal failure: %v, want conflict", err)
	}
	d.do(func() { d.j = d.j.(failingJournal).journalWriter })
}

func TestChainMismatchAndReindex(t *testing.T) {
	e := newEnv(t)
	e.start().stop()
	// Make the index run ahead of the journal: a record the journal does not have.
	ix, err := index.Open(filepath.Join(e.root, "state", "tidysafe.db"))
	if err != nil {
		t.Fatal(err)
	}
	seq, hash, _ := ix.Tail()
	rec, _ := journal.NewRecord(journal.Event{Event: "run_started", Actor: "daemon"}, seq+1, time.Now(), hash)
	if err := ix.Apply(rec); err != nil {
		t.Fatal(err)
	}
	ix.Close()

	d := e.start()
	st, _ := d.cmd(t, "status")
	if h, _ := st["halted"].(map[string]any); h["reason"] != HaltChainMismatch || h["detail"] != index.MismatchIndexAhead || st["index_ok"] != false {
		t.Fatalf("status: %v", st)
	}
	if _, err := d.cmd(t, "resume"); code(err) != control.CodeConflict {
		t.Errorf("resume before reindex: %v, want conflict", err)
	}
	if _, err := d.cmd(t, "reindex"); err != nil {
		t.Fatal(err)
	}
	st, _ = d.cmd(t, "status")
	if st["index_ok"] != true || strings.Contains(attentionKinds(st), "chain_mismatch") || st["halted"] == nil {
		t.Errorf("after reindex (still halted until resume): %v", st)
	}
	if _, err := d.cmd(t, "resume"); err != nil {
		t.Errorf("resume after reindex: %v", err)
	}
	backups, _ := filepath.Glob(filepath.Join(e.root, "state", "tidysafe.db.bak-*"))
	if len(backups) == 0 {
		t.Error("old index not kept")
	}
}

func TestReload(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	e.writePolicy(strings.Replace(e.src, "  mode: dry_run ", "  mode: supervised ", 1))
	if _, err := d.cmd(t, "reload"); err != nil {
		t.Fatal(err)
	}
	if st, _ := d.cmd(t, "status"); st["mode"] != "supervised" {
		t.Errorf("mode = %v", st["mode"])
	}
	e.writePolicy("version: 3\nbroken: [")
	if _, err := d.cmd(t, "reload"); code(err) != control.CodeBadRequest {
		t.Errorf("invalid policy: %v", err)
	}
	st, _ := d.cmd(t, "status")
	if st["mode"] != "supervised" || !strings.Contains(attentionKinds(st), "config_rejected") {
		t.Errorf("old policy must stay active: %v", st)
	}
	e.writePolicy(strings.Replace(e.src, e.root+"/review", e.root+"/review2", 1))
	if _, err := d.cmd(t, "reload"); code(err) != control.CodeBadRequest {
		t.Errorf("changed paths: %v, want rejected (restart required)", err)
	}
	e.writePolicy(e.src) // dry_run again, valid; picked up by the file check of the tick
	d.do(d.tick)
	st, _ = d.cmd(t, "status")
	if st["mode"] != "dry_run" || strings.Contains(attentionKinds(st), "config_rejected") {
		t.Errorf("after fix: %v", st)
	}
	d.stop()
	if e.count("mode_changed", nil) != 2 || e.count("config_rejected", nil) != 2 || e.count("config_loaded", dataIs("trigger", "file_change")) != 1 {
		t.Errorf("events: %v", eventNames(e.events()))
	}
}

func TestHealthThresholds(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	probe := d.probe
	e.prober.set(func(p *fakeProber) { p.llmErr = llm.ErrUnavailable; p.freeMB = 10 })
	probe()
	st, _ := d.cmd(t, "status")
	if k := attentionKinds(st); k != "disk_low" {
		t.Errorf("attention right after the failure: %q (disk_low at once, llm only after 1h)", k)
	}
	e.clk.Advance(61 * time.Minute)
	probe()
	st, _ = d.cmd(t, "status")
	if k := attentionKinds(st); k != "disk_low,llm_unavailable" {
		t.Errorf("attention after 1h: %q", k)
	}
	e.prober.set(func(p *fakeProber) { p.llmErr = nil; p.freeMB = 100000 })
	probe()
	probe()
	st, _ = d.cmd(t, "status")
	if k := attentionKinds(st); k != "" {
		t.Errorf("attention after recovery: %q", k)
	}
	d.stop()
	if n := e.count("health", dataIs("component", "llm")); n != 3 { // ok at start, down, up
		t.Errorf("llm health events = %d (only on change)", n)
	}
	if e.count("health", func(r journal.Record) bool { return r.Data["detail"] == "unreachable" }) != 1 {
		t.Error("llm down not logged with code unreachable")
	}
}

func TestSocketEndToEnd(t *testing.T) {
	e := newEnv(t)
	if runtime.GOOS != "darwin" {
		t.Skip("peer credentials need macOS")
	}
	dir, _ := os.MkdirTemp("/tmp", "tsp")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "c.sock")
	e.src = strings.Replace(e.src, "socket: /usr/local/var/tidysafe/control.sock", "socket: "+sock, 1)
	e.writePolicy(e.src)
	e.start(func(o *Options) { o.NoSocket = false })
	res, err := control.Call(context.Background(), sock, "status", nil)
	if err != nil {
		t.Fatal(err)
	}
	var st StatusResult
	if err := json.Unmarshal(res, &st); err != nil || st.Mode != "dry_run" || st.LastSeq == 0 {
		t.Errorf("status over the socket: %+v %v", st, err)
	}
}

// TestHealthLoopRuns covers the production health goroutine (the other tests drive probes
// themselves for determinism).
func TestHealthLoopRuns(t *testing.T) {
	e := newEnv(t)
	e.prober.set(func(p *fakeProber) { p.freeMB = 10 })
	d := e.start(func(o *Options) { o.NoHealthLoop = false; o.HealthInterval = 20 * time.Millisecond })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st, _ := d.cmd(t, "status"); strings.Contains(attentionKinds(st), "disk_low") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the health goroutine never raised disk_low")
}
