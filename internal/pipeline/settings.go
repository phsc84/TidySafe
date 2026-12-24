package pipeline

import (
	"time"

	"github.com/phsc84/tidysafe/internal/config"
)

// Settings that a part of the daemon keeps for itself. A new policy counts at once (§7.4), so they are handed
// over again with every reload (C178); everything else reads d.cfg when it needs a setting.

func (d *Daemon) applySettings() {
	p, r := d.cfg.Policy, d.run
	if r == nil {
		return
	}
	old := r.extractor.Opts.TextHeadChars
	r.extractor.Opts = ExtractOptions(p)
	r.extractor.Runner = toolRunner(r.extractor.Runner.Self, p)
	if old != p.Extraction.TextHeadChars {
		r.texts = newArchiveTexts() // they hold the beginnings
	}
	r.exec.MinFreeMB = uint64(p.Runtime.MinFreeDiskMB)
	r.exec.Rate.SetMax(p.Runtime.MaxMovesPerHour)
	r.tracker.SetStableAfter(p.Runtime.StableAfter.D())
}

// scanInterval sets the tick of the run loop to the interval of the policy in force and returns that.
func (d *Daemon) scanInterval(tick *time.Ticker, last time.Duration) time.Duration {
	now := d.cfg.Policy.Runtime.ScanInterval.D()
	if now != last {
		tick.Reset(now)
	}
	return now
}

// policyInForce is the policy for a goroutine beside the worker.
func (d *Daemon) policyInForce() *config.Policy {
	if v := d.view.Load(); v != nil {
		return v.Policy
	}
	return d.opts.Loaded.Policy // before the first publish
}
