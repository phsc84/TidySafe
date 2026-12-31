package pipeline

import (
	"context"
	"testing"
	"time"
)

// While a long document of the archive is read, the ingest agent gets its answers, a health result
// interrupts nothing, and an upload that has arrived breaks the reading off (C234).
func TestReadingLetsUploadsPass(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	e.fill(3)
	d.do(d.tick)
	e.archive("Ablage/lang.pdf", letterOn("03.11.2026"))
	d.do(func() {
		tool := d.run.extractor.Opts.Tools.Pdfinfo
		defer func() { d.run.extractor.Opts.Tools.Pdfinfo = tool }()
		d.run.extractor.Opts.Tools.Pdfinfo = "/usr/bin/yes" // never ends
		d.run.sync.next = time.Time{}
		answered := make(chan time.Duration, 1)
		start := time.Now()
		time.AfterFunc(300*time.Millisecond, func() {
			d.probes <- job{fn: func() (any, error) { return nil, nil }, reply: make(chan jobResult, 1)}
			asked := time.Now()
			d.submitTo(context.Background(), d.quick, func() (any, error) { return nil, nil })
			answered <- time.Since(asked)
		})
		time.AfterFunc(1500*time.Millisecond, func() { d.again <- struct{}{} })
		d.syncTick()
		if took := time.Since(start); took < 1400*time.Millisecond || took > 10*time.Second {
			t.Errorf("the reading was broken off after %s, want about 1.5 s", took)
		}
		select {
		case waited := <-answered:
			if waited > time.Second {
				t.Errorf("the agent waited %s", waited)
			}
		default:
			t.Error("the agent got no answer while the document was read")
		}
		if !d.run.sync.pending {
			t.Error("the document is forgotten")
		}
	})
}

func TestBesidePanics(t *testing.T) {
	d := &Daemon{quick: make(chan job)}
	defer func() {
		if recover() != "lost" {
			t.Error("the panic does not reach the worker")
		}
	}()
	d.beside(func() { panic("lost") })
}
