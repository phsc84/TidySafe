package pipeline

import (
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/scan"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Every setting that needs no installer counts from the reload on (§7.4, C178).
func TestSettingsCountAtOnce(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	var probes Prober
	d.do(func() {
		probes = defaultProber{policy: d.policyInForce}
		p := *d.cfg.Policy // as a policy of the user would have them
		p.Extraction.Timeout = config.Duration(7 * time.Second)
		p.Extraction.OCR.Languages, p.Extraction.OCR.MaxPages = []string{"fra"}, 3
		p.Extraction.TextHeadChars = 500
		p.Runtime.MinFreeDiskMB, p.Runtime.MaxMovesPerHour = 4321, 1
		p.Runtime.StableAfter = config.Duration(9 * time.Minute)
		p.Runtime.ScanInterval = config.Duration(10 * time.Millisecond)
		p.Classification.LLM.Endpoint = "http://127.0.0.1:1"

		texts, now := d.run.texts.forms, e.clk.Now()
		d.run.exec.Rate.Record(now)
		l := *d.cfg
		l.Policy, d.cfg = &p, &l
		d.applySettings()
		d.publish()

		x := d.run.extractor
		if x.Opts.Languages[0] != "fra" || x.Opts.MaxPages != 3 || x.Opts.TextHeadChars != 500 || x.Runner.Timeout != 7*time.Second || x.Runner.CPUSeconds != 7 || x.Runner.Self == "" {
			t.Errorf("reading: %+v %+v", x.Opts, x.Runner)
		}
		if d.run.texts.forms == texts {
			t.Error("the beginnings of the archived texts still have the old length")
		}
		if d.run.exec.MinFreeMB != 4321 || d.run.exec.Rate.Allow(now) {
			t.Errorf("limits: %d MB, another move allowed: %v", d.run.exec.MinFreeMB, d.run.exec.Rate.Allow(now))
		}
		f := scan.Entry{Name: "x"}
		d.run.tracker.Observe(f.Name, f.Info.Identity, now)
		if d.run.tracker.Observe(f.Name, f.Info.Identity, now.Add(8*time.Minute)) || !d.run.tracker.Observe(f.Name, f.Info.Identity, now.Add(9*time.Minute)) {
			t.Error("stable_after")
		}
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		if got := d.scanInterval(tick, time.Hour); got != 10*time.Millisecond {
			t.Errorf("interval %s", got)
		}
		select {
		case <-tick.C:
		case <-time.After(10 * time.Second):
			t.Error("the run loop keeps the old interval")
		}
	})
	if got := probes.(defaultProber).policy().Classification.LLM.Endpoint; got != "http://127.0.0.1:1" {
		t.Errorf("the health probe asks %s", got)
	}
}

// A reload hands the settings over.
func TestReloadAppliesSettings(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	e.setPolicy("max_moves_per_hour: 60", "max_moves_per_hour: 1")
	e.writePolicy(e.src)
	if _, err := d.cmd(t, "reload"); err != nil {
		t.Fatal(err)
	}
	d.do(func() {
		now := e.clk.Now()
		if d.run.exec.Rate.Record(now); d.run.exec.Rate.Allow(now) {
			t.Error("the new limit does not count")
		}
	})
}

// The hourly limit knows the moves from before a restart also when TidySafe starts halted (C182).
func TestRateLimitAfterAHaltedStart(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	e.setPolicy("max_moves_per_hour: 60", "max_moves_per_hour: 1")
	d := e.startProcessing(t)
	e.inbox("a.pdf", docgen.TextPDF(invoiceText))
	if r := d.settle(t, e); r.Counts.Filed != 1 {
		t.Fatalf("%+v", r.Counts)
	}
	d.do(func() { d.halt(HaltCircuitBreaker, "") })
	d.stop()
	d = e.startProcessing(t)
	if _, err := d.cmd(t, "resume"); err != nil {
		t.Fatal(err)
	}
	d.do(func() {
		if r := d.run.exec.Precheck(executor.OpFile, "live"); r != executor.ReasonRateLimited {
			t.Errorf("a second move: %q", r)
		}
	})
}

// The kill switch is removed while TidySafe is not running: the notice goes with it (C181).
func TestKillSwitchRemovedWhileStopped(t *testing.T) {
	e := newEnv(t)
	e.setKillSwitch(true)
	d := e.start()
	if k := attentionKinds(statusOf(t, d)); !strings.Contains(k, "kill_switch") {
		t.Fatalf("attention: %q", k)
	}
	d.stop()
	e.setKillSwitch(false)
	for range 2 {
		d = e.start()
		if k := attentionKinds(statusOf(t, d)); strings.Contains(k, "kill_switch") {
			t.Errorf("attention after the restart: %q", k)
		}
		d.stop()
	}
	if n := e.count("kill_switch", dataIs("present", false)); n != 1 {
		t.Errorf("%d events", n)
	}
}
