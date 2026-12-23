package pipeline

import (
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// What the interface reads while the worker works (§5.2).
func TestViewAndRead(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	v := d.View()
	if v.Policy.Runtime.Mode != "dry_run" || v.Halted != nil || v.KillSwitch || !v.IndexOK || !v.Started.Equal(e.clk.Now()) ||
		!v.Health["llm"].OK || v.DiskFreeMB != 100000 {
		t.Errorf("view at start: %+v", v)
	}
	// Deferred files of the last scan, until they are handled.
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	d.runOnce(t)
	if n := d.View().Waiting; n != 1 {
		t.Errorf("waiting = %d, want 1", n)
	}
	if r := d.settle(t, e); r.Counts.Filed != 1 || d.View().Waiting != 0 {
		t.Errorf("after the scan: %+v, %d waiting", r.Counts, d.View().Waiting)
	}

	// Readers run while the worker is busy and while the index is rebuilt; nobody sees a
	// half-built index.
	events := func() (n int, err error) {
		err = d.Read(func(db *sql.DB) error { return db.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&n) })
		return n, err
	}
	d.do(func() {
		if n, err := events(); err != nil || n == 0 {
			t.Errorf("read while the worker is busy: %d, %v", n, err)
		}
		if d.Read(func(db *sql.DB) error { _, err := db.Exec(`DELETE FROM events`); return err }) == nil {
			t.Error("the UI's index connection can write")
		}
	})
	before, _ := events()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				if n, err := events(); !(err == nil && n >= before) && !errors.Is(err, ErrNoIndex) {
					t.Errorf("during reindex: %d events, %v", n, err)
					return
				}
			}
		})
	}
	for range 3 {
		if _, err := d.cmd(t, "reindex"); err != nil {
			t.Errorf("reindex: %v", err)
		}
		e.clk.Advance(2e9) // another backup name
	}
	close(stop)
	wg.Wait()
	if n, err := events(); err != nil || n < before {
		t.Errorf("after reindex: %d, %v", n, err)
	}

	// Halted and resumed are visible with the command's answer; the kill switch at once.
	d.do(func() { d.halt(HaltCircuitBreaker, "test") })
	if h := d.View().Halted; h == nil || h.Reason != HaltCircuitBreaker || h.Seq == 0 {
		t.Errorf("halted: %+v", h)
	}
	if _, err := d.cmd(t, "resume"); err != nil || d.View().Halted != nil {
		t.Errorf("resumed: %v", err)
	}
	e.setKillSwitch(true)
	if !d.View().KillSwitch {
		t.Error("kill switch not seen")
	}
	e.setKillSwitch(false)

	// ui.bind is read at start only (§7.4).
	e.writePolicy(strings.Replace(e.src, "bind: 127.0.0.1:8484", "bind: 127.0.0.1:8485", 1))
	if _, err := d.cmd(t, "reload"); code(err) != control.CodeBadRequest {
		t.Errorf("reload with another ui.bind: %v", err)
	}
	d.stop()
	if _, err := events(); !errors.Is(err, ErrNoIndex) {
		t.Errorf("after the stop: %v", err)
	}
}
