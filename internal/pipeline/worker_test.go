package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/fsx"
)

// The worker itself (§5.2, §8.1): what a tick does, and requests that meet a busy, broken or stopped one.

// TestTickDoesEverything: one tick looks at every part, so nothing waits for a command of the user.
func TestTickDoesEverything(t *testing.T) {
	s := newShelf(t)
	orphan := s.textFile(strings.Repeat("ab", 32))
	must(t, os.WriteFile(orphan, []byte("x"), 0o600))
	s.do(func() {
		s.d().ingest.hello = true
		s.d().cfg.Policy.Ingest.Enabled = true
	})
	s.e.archive("Privat/Neu.txt", []byte("Notiz"))
	s.e.inbox("late.pdf", []byte("%PDF-1.4 broken"))
	s.e.clk.Advance((TrashDays + 1) * 24 * time.Hour)
	must(t, os.Chtimes(orphan, s.e.clk.Now().Add(-31*24*time.Hour), s.e.clk.Now().Add(-31*24*time.Hour)))
	events := len(s.e.events())
	s.do(s.tick)
	s.e.clk.Advance(purgePatience)
	s.do(s.tick)
	names := strings.Join(eventNames(s.e.events()[events:]), " ")
	for _, want := range []string{"run_started", "archive_sync_done", "attention_changed"} {
		if !strings.Contains(names, want) {
			t.Errorf("no %s: %s", want, names)
		}
	}
	if s.e.count("action_result", dataIs("op", executor.OpPurge)) != 1 {
		t.Error("the bin was not looked at")
	}
	if _, err := os.Stat(orphan); err == nil {
		t.Error("the cache was not looked at")
	}
	s.do(func() {
		if s.d().ingest.hello || !s.attentionActive(attnIngestStale) {
			t.Error("the silent ingest agent was not noticed")
		}
		if !s.attentionActive("review_open") {
			t.Error("the attention items were not looked at")
		}
	})
	if v := s.View(); v.Counts["review_open"] == 0 {
		t.Errorf("not published: %v", v.Counts)
	}

	s.do(func() { s.d().cfg.Policy.Ingest.Enabled = false; s.ingestTick() })
	s.do(func() {
		if s.attentionActive(attnIngestStale) {
			t.Error("switched off, and still reported as silent")
		}
	})
}

func (s *shelf) d() *Daemon { return s.running.Daemon }

// TestBusyWorker: a request that cannot be taken gets an answer at once, and one that is not waited for any
// more is still done.
func TestBusyWorker(t *testing.T) {
	d := newEnv(t).start()
	ctx := context.Background()
	hold, busy := make(chan struct{}), make(chan struct{})
	go d.Do(ctx, func() (any, error) { close(busy); <-hold; return nil, nil })
	<-busy
	gone, cancel := context.WithCancel(ctx)
	cancel()
	done := make(chan struct{})
	for d.queue != nil && len(d.queue) == 0 { // Do may see first that nobody waits
		if _, err := d.Do(gone, func() (any, error) { close(done); return nil, nil }); !errors.Is(err, context.Canceled) {
			t.Fatalf("not waited for: %v", err)
		}
	}
	for len(d.queue) < cap(d.queue) {
		d.queue <- job{fn: func() (any, error) { return nil, nil }, reply: make(chan jobResult, 1)}
	}
	if _, err := d.Do(ctx, func() (any, error) { return nil, nil }); codeOf(err) != control.CodeBusy {
		t.Errorf("with a full queue: %v", err)
	}
	close(hold)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("the request nobody waited for was forgotten")
	}
}

// TestPanicInWorker: a request that panics gets an answer, and the worker goes on; a step of its own halts it.
func TestPanicInWorker(t *testing.T) {
	d := newEnv(t).start()
	if _, err := d.Do(context.Background(), func() (any, error) { panic("test") }); codeOf(err) != control.CodeInternal {
		t.Errorf("%v", err)
	}
	if h := d.haltReason(); h != "" {
		t.Errorf("a request halted it: %s", h)
	}
	d.do(func() { d.guarded("scan", func() { panic("test") }) })
	if h := d.haltReason(); h != HaltInternalError {
		t.Errorf("halted: %q", h)
	}
}

func TestStopped(t *testing.T) {
	d := newEnv(t).start()
	select {
	case <-d.Stopped():
		t.Fatal("stopped at the start")
	default:
	}
	d.stop()
	select {
	case <-d.Stopped():
	case <-time.After(10 * time.Second):
		t.Fatal("nobody hears that it has stopped")
	}
	if err := d.Read(nil); !errors.Is(err, ErrNoIndex) {
		t.Errorf("reading afterwards: %v", err)
	}
}

func TestDefaults(t *testing.T) {
	var o Options
	o.Prober = &fakeProber{}
	o.fillDefaults()
	if _, ok := o.Clock.(clock.System); !ok || o.Logger == nil || o.HealthInterval != time.Minute || o.IndexSlice <= 0 || o.StopTimeout <= 0 {
		t.Errorf("%+v", o)
	}
	o = Options{Prober: o.Prober, HealthInterval: time.Second, IndexSlice: -1, StopTimeout: time.Hour}
	o.fillDefaults()
	if o.HealthInterval != time.Second || o.IndexSlice != -1 || o.StopTimeout != time.Hour {
		t.Errorf("changed: %+v", o)
	}
}

// TestHashesOfEarlierPasses: a hash is used only for the file it was made of, and forgotten with it.
func TestHashesOfEarlierPasses(t *testing.T) {
	d := newEnv(t).start()
	file := func(rel string, ino uint64) archiveFile {
		return archiveFile{rel: rel, info: fsx.Info{Identity: fsx.Identity{Ino: ino, Size: 3}}}
	}
	d.do(func() {
		d.run.sync.hashes = map[string]hashedFile{}
		for _, f := range []archiveFile{file("same", 1), file("changed", 2), file("gone", 3)} {
			d.run.sync.hashes[f.rel] = hashedFile{identity: f.info.Identity, fileID: f.rel}
		}
		got := d.cachedHashes(archiveWalk{files: []archiveFile{file("same", 1), file("changed", 9), file("new", 4)}})
		if len(got) != 1 || got["same"] != "same" || len(d.run.sync.hashes) != 1 || d.run.sync.hashes["same"].fileID != "same" {
			t.Errorf("used %v, kept %v", got, d.run.sync.hashes)
		}
	})
}

// TestCacheWithoutIndex: if the index cannot say which documents there are, no text is removed, and a text
// stays as long as something happened to its document lately.
func TestCacheWithoutIndex(t *testing.T) {
	s := newShelf(t)
	old := func() {
		for _, dir := range []string{"text", "preview"} {
			all, _ := filepath.Glob(filepath.Join(s.e.root, "state", "cache", dir, "*"))
			for _, p := range all {
				at := s.e.clk.Now().Add(-(CacheDays + 5) * 24 * time.Hour)
				must(t, os.Chtimes(p, at, at))
			}
		}
	}
	id := s.archived.fileID
	s.do(func() {
		s.put("archive_removed", id, map[string]any{"from": archiveLoc(s.relOf(id)), "was_reference": true})
	})
	has := func() bool { _, err := os.Stat(s.textFile(id)); return err == nil }
	look := func() {
		old()
		s.do(func() { s.run.cacheChecked = time.Time{}; s.cacheTick() })
	}
	if look(); !has() {
		t.Error("removed on the day the document left")
	}
	s.e.clk.Advance((CacheDays + 1) * 24 * time.Hour)
	s.do(func() { s.ix.DB().Exec(`ALTER TABLE files RENAME TO lost`) })
	if look(); !has() || s.haltReason() != HaltIndexFailure {
		t.Errorf("removed although the index could not be read (%s)", s.haltReason())
	}
	s.do(func() { s.ix.DB().Exec(`ALTER TABLE lost RENAME TO files`) })
	if _, err := s.cmd(t, "resume"); err != nil {
		t.Fatal(err)
	}
	if look(); has() {
		t.Error("kept for ever")
	}
}

// relOf is where the index has a document. Worker only.
func (s *shelf) relOf(id string) string {
	return one[string](s.d(), `SELECT rel_path FROM files WHERE file_id = ?`, id)
}
