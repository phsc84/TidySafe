package pipeline

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
)

// TestHealthMissingDisk: an unmounted archive disk is reported as the archive missing, after its
// threshold, and never as a full disk (C101, found by the go-live check 4).
func TestHealthMissingDisk(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	e.prober.set(func(p *fakeProber) {
		p.archiveErr = fmt.Errorf("%w: lstat: no such file or directory", ErrArchiveMissing)
		p.freeMB, p.diskErr = 0, errors.New("fsx: lstat: no such file or directory")
	})
	d.probe()
	if k := attentionKinds(statusOf(t, d)); k != "" {
		t.Errorf("attention right after the unmount: %q, want none (archive only after its threshold)", k)
	}
	e.clk.Advance(25 * time.Hour) // past any attention.archive_unavailable_after
	d.probe()
	if k := attentionKinds(statusOf(t, d)); k != "archive_unavailable" {
		t.Errorf("attention while the disk is missing: %q, want archive_unavailable only", k)
	}
	e.prober.set(func(p *fakeProber) { p.archiveErr, p.diskErr, p.freeMB = nil, nil, 100000 })
	d.probe()
	if k := attentionKinds(statusOf(t, d)); k != "" {
		t.Errorf("attention after the disk is back: %q", k)
	}
	d.stop()
	if e.count("health", dataIs("detail", "missing")) != 1 || e.count("health", dataIs("detail", "error")) != 1 {
		t.Error("the missing disk is not logged as archive missing and disk error")
	}
	if e.count("attention_changed", dataIs("kind", "disk_low")) != 0 {
		t.Error("a missing disk raised disk_low")
	}
}

// TestArchiveProbeMissingRoot: the real probe tells a missing archive root from a wrong marker.
func TestArchiveProbeMissingRoot(t *testing.T) {
	policy := &config.Policy{Paths: config.Paths{ArchiveRoot: filepath.Join(t.TempDir(), "gone")}}
	p := NewProber(policy)
	err := p.Archive()
	if !errors.Is(err, ErrArchiveMissing) || healthCode(err) != "missing" {
		t.Errorf("missing root: %v (code %q), want ErrArchiveMissing/missing", err, healthCode(err))
	}
	policy.Paths.ArchiveRoot = t.TempDir() // there, but without a marker
	if err := p.Archive(); errors.Is(err, ErrArchiveMissing) || healthCode(err) != "marker_mismatch" {
		t.Errorf("root without marker: %v (code %q), want marker_mismatch", err, healthCode(err))
	}
}
