package pipeline

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/llm"
)

// Health components (§15.5 health.component).
const (
	compLLM     = "llm"
	compArchive = "archive"
	compDisk    = "disk"
)

// Prober runs the health probes (§5.2). The default implementation talks to the configured
// LLM endpoint and checks the archive volume and the free disk space; tests inject fakes.
type Prober interface {
	LLM(ctx context.Context) (llm.ModelInfo, error)
	Archive() error              // marker (S4) and one APFS volume for the roots (S3)
	DiskFreeMB() (uint64, error) // smallest free space of state_dir and archive_root
}

type defaultProber struct{ cfg *config.Policy }

// NewProber returns the production prober for cfg.
func NewProber(cfg *config.Policy) Prober { return defaultProber{cfg: cfg} }

func (p defaultProber) LLM(ctx context.Context) (llm.ModelInfo, error) {
	l := p.cfg.Classification.LLM
	prov, err := llm.New(llm.Config{Provider: l.Provider, Endpoint: l.Endpoint, Model: l.Model,
		ModelDigest: l.ModelDigest, DisableThinking: l.DisableThinking, Timeout: 10 * time.Second})
	if err != nil {
		return llm.ModelInfo{}, err
	}
	return prov.Info(ctx)
}

func (p defaultProber) Archive() error {
	ps := p.cfg.Paths
	if err := fsx.CheckMarker(ps.ArchiveRoot, ps.ArchiveRootID); err != nil {
		return err
	}
	return fsx.CheckSameAPFS(ps.Inbox, ps.Review, ps.Duplicates, ps.ArchiveRoot)
}

func (p defaultProber) DiskFreeMB() (uint64, error) {
	var min uint64
	for i, path := range []string{p.cfg.Paths.StateDir, p.cfg.Paths.ArchiveRoot} {
		v, err := fsx.VolumeOf(path)
		if err != nil {
			return 0, err
		}
		if i == 0 || v.FreeMB < min {
			min = v.FreeMB
		}
	}
	return min, nil
}

// probeResult is one round of probes, taken outside the worker and applied inside it.
type probeResult struct {
	llmInfo    llm.ModelInfo
	llmErr     error
	archiveErr error
	freeMB     uint64
	diskErr    error
}

func runProbes(ctx context.Context, p Prober) probeResult {
	var r probeResult
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	r.llmInfo, r.llmErr = p.LLM(pctx)
	cancel()
	r.archiveErr = p.Archive()
	r.freeMB, r.diskErr = p.DiskFreeMB()
	return r
}

// componentState tracks one component between probes.
type componentState struct {
	known     bool
	ok        bool
	detail    string
	downSince time.Time
	attention bool // attention item raised
}

// healthCode reduces an error to a short code for the journal (no paths, no content).
func healthCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, llm.ErrUnavailable):
		return "unreachable"
	case errors.Is(err, fsx.ErrMarker):
		return "marker_mismatch"
	case errors.Is(err, fsx.ErrVolume):
		return "volume_mismatch"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return "error"
	}
}

// applyHealth runs in the worker: it logs health on every change and raises or clears the
// attention items of §19.3 after their thresholds.
func (d *Daemon) applyHealth(r probeResult) {
	now := d.clk.Now()
	a := d.cfg.Policy.Attention
	llmOK := r.llmErr == nil
	if llmOK && d.cfg.Policy.Classification.LLM.ModelDigest != "" && r.llmInfo.Digest != "" &&
		r.llmInfo.Digest != d.cfg.Policy.Classification.LLM.ModelDigest {
		llmOK, r.llmErr = false, fmt.Errorf("digest pin mismatch") // S11
	}
	if llmOK && r.llmInfo.Digest != "" {
		d.modelDigest = r.llmInfo.Digest
	}
	d.diskFreeMB = r.freeMB
	freeOK := r.diskErr == nil && r.freeMB >= uint64(d.cfg.Policy.Runtime.MinFreeDiskMB)
	diskDetail := healthCode(r.diskErr)
	if r.diskErr == nil && !freeOK {
		diskDetail = "low"
	}
	d.updateComponent(compLLM, llmOK, healthCode(r.llmErr), now, "llm_unavailable", a.LLMUnavailableAfter.D())
	d.updateComponent(compArchive, r.archiveErr == nil, healthCode(r.archiveErr), now, "archive_unavailable", a.ArchiveUnavailableAfter.D())
	d.updateComponent(compDisk, freeOK, diskDetail, now, "disk_low", 0)
}

func (d *Daemon) updateComponent(comp string, ok bool, detail string, now time.Time, kind string, after time.Duration) {
	st := d.health[comp]
	if !st.known || st.ok != ok {
		d.appendEvent("health", "", map[string]any{"component": comp, "ok": ok, "detail": detail})
		if !ok {
			st.downSince = now
		}
	}
	st.known, st.ok, st.detail = true, ok, detail
	switch {
	case ok && st.attention:
		d.setAttention(kind, false, "warning", "")
		st.attention = false
	case !ok && !st.attention && now.Sub(st.downSince) >= after:
		d.setAttention(kind, true, "warning", detail)
		st.attention = true
	}
	d.health[comp] = st
}

func (d *Daemon) setAttention(kind string, active bool, severity, detail string) {
	d.appendEvent("attention_changed", "", map[string]any{"kind": kind, "active": active, "severity": severity, "detail": detail})
}
