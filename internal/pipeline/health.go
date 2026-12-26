package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/llm"
)

// Health components (§15.5 health.component).
const (
	compLLM     = "llm"
	compArchive = "archive"
	compDisk    = "disk"
	compEgress  = "egress"
	compLLMUser = "llm_user"
)

// egressOpenAfter: S16 raises egress_open only after this long, because the pf entry loads the anchor
// at boot and every 5 minutes (App. G, C96).
const egressOpenAfter = 10 * time.Minute

// ErrEgressOpen says that a packet of the daemon user got through where pf should drop it (S16).
var ErrEgressOpen = errors.New("egress firewall not active")

// ErrArchiveMissing says that archive_root is not there, e.g. its disk is unmounted (health code "missing", C101).
var ErrArchiveMissing = errors.New("archive root missing")

// Prober runs the health probes (§5.2). The default implementation talks to the configured
// LLM endpoint and checks the archive volume and the free disk space; tests inject fakes.
type Prober interface {
	LLM(ctx context.Context) (llm.ModelInfo, error)
	Archive() error                   // marker (S4) and one APFS volume for the roots (S3)
	DiskFreeMB() (uint64, error)      // smallest free space of state_dir and archive_root
	Egress(ctx context.Context) error // S16: nil when pf drops the daemon user's packets, else ErrEgressOpen
	LLMUser() error                   // S17: nil when the model server runs as LLMUser, else ErrLLMNotIsolated
}

type defaultProber struct{ policy func() *config.Policy }

// NewProber returns the production prober for cfg.
func NewProber(cfg *config.Policy) Prober {
	return defaultProber{policy: func() *config.Policy { return cfg }}
}

func (p defaultProber) LLM(ctx context.Context) (llm.ModelInfo, error) {
	l := p.policy().Classification.LLM
	prov, err := llm.New(llm.Config{Provider: l.Provider, Endpoint: l.Endpoint, Model: l.Model,
		ModelDigest: l.ModelDigest, DisableThinking: l.DisableThinking, Timeout: 10 * time.Second})
	if err != nil {
		return llm.ModelInfo{}, err
	}
	return prov.Info(ctx)
}

func (p defaultProber) Archive() error {
	ps := p.policy().Paths
	if _, err := os.Lstat(ps.ArchiveRoot); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %v", ErrArchiveMissing, err)
	}
	if err := fsx.CheckMarker(ps.ArchiveRoot, ps.ArchiveRootID); err != nil {
		return err
	}
	return fsx.CheckSameAPFS(ps.Inbox, ps.Review, ps.Duplicates, ps.ArchiveRoot)
}

func (p defaultProber) DiskFreeMB() (uint64, error) {
	var min uint64
	paths := p.policy().Paths
	for i, path := range []string{paths.StateDir, paths.ArchiveRoot} {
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

// egressProbeAddr has no listener: without pf the kernel refuses the connection at once, with the
// anchor of App. G pf drops the packet and the dial times out (S16, C93).
const egressProbeAddr = "127.0.0.1:1"

func (p defaultProber) Egress(ctx context.Context) error {
	d := net.Dialer{Timeout: 2 * time.Second}
	c, err := d.DialContext(ctx, "tcp", egressProbeAddr)
	if c != nil {
		c.Close()
	}
	return egressResult(err)
}

// egressResult reads the dial of S16: an accepted or refused connection means the packet got
// through; a timeout, or any other error of the filter, means it was dropped.
func egressResult(dialErr error) error {
	switch {
	case dialErr == nil:
		return fmt.Errorf("%w: %s accepted the connection", ErrEgressOpen, egressProbeAddr)
	case errors.Is(dialErr, syscall.ECONNREFUSED):
		return fmt.Errorf("%w: %s refused the connection instead of dropping it", ErrEgressOpen, egressProbeAddr)
	default:
		return nil
	}
}

// LLMUser is the hidden user of the model server (App. K, D34).
const LLMUser = "tidysafe-llm"

// ErrLLMNotIsolated says that the model server runs as another user, so it can reach more than it must (S17).
var ErrLLMNotIsolated = errors.New("the model server does not run as " + LLMUser)

func (p defaultProber) LLMUser() error {
	u, err := url.Parse(p.policy().Classification.LLM.Endpoint)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return fmt.Errorf("the LLM endpoint names no port: %w", err)
	}
	uid, listening, err := listenerUID(port)
	if err != nil {
		return err
	}
	return llmUserResult(uid, listening, func(name string) (string, error) {
		u, err := user.Lookup(name)
		if err != nil {
			return "", err
		}
		return u.Uid, nil
	})
}

// llmUserResult judges who listens on the port of the LLM endpoint. Nobody there is S11's finding.
func llmUserResult(uid int, listening bool, lookup func(string) (string, error)) error {
	if !listening {
		return nil
	}
	want, err := lookup(LLMUser)
	if err != nil {
		return fmt.Errorf("%w: there is no such user", ErrLLMNotIsolated)
	}
	if want != strconv.Itoa(uid) {
		return fmt.Errorf("%w but as uid %d", ErrLLMNotIsolated, uid)
	}
	return nil
}

// probeResult is one round of probes, taken outside the worker and applied inside it.
type probeResult struct {
	llmInfo    llm.ModelInfo
	llmErr     error
	archiveErr error
	freeMB     uint64
	diskErr    error
	egressErr  error
	llmUserErr error
}

func runProbes(ctx context.Context, p Prober) probeResult {
	var r probeResult
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	r.llmInfo, r.llmErr = p.LLM(pctx)
	cancel()
	r.archiveErr = p.Archive()
	r.freeMB, r.diskErr = p.DiskFreeMB()
	ectx, cancel := context.WithTimeout(ctx, 5*time.Second)
	r.egressErr = p.Egress(ectx)
	cancel()
	r.llmUserErr = p.LLMUser()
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
	case errors.Is(err, llm.ErrDigest):
		return "digest_mismatch"
	case errors.Is(err, llm.ErrCloudModel):
		return "cloud_model"
	case errors.Is(err, llm.ErrUnavailable):
		return "unreachable"
	case errors.Is(err, ErrEgressOpen):
		return "open"
	case errors.Is(err, ErrLLMNotIsolated):
		return "other_user"
	case errors.Is(err, ErrArchiveMissing):
		return "missing"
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
	if llmOK && r.llmInfo.Digest != "" && r.llmInfo.Digest != d.modelDigest {
		// Another model under the same name, or its first answer since the start: a new fingerprint
		// (§8.5), and the journal says since when.
		d.modelDigest = r.llmInfo.Digest
		if err := d.logConfigLoaded("model_change"); err != nil {
			d.log.Error("fingerprint not updated", "error", err.Error())
		}
	}
	d.diskFreeMB = r.freeMB
	freeOK := r.diskErr == nil && r.freeMB >= uint64(d.cfg.Policy.Runtime.MinFreeDiskMB)
	diskDetail := healthCode(r.diskErr)
	if r.diskErr == nil && !freeOK {
		diskDetail = "low"
	}
	d.updateComponent(compLLM, llmOK, healthCode(r.llmErr), now, "llm_unavailable", a.LLMUnavailableAfter.D(), true)
	d.updateComponent(compArchive, r.archiveErr == nil, healthCode(r.archiveErr), now, "archive_unavailable", a.ArchiveUnavailableAfter.D(), true)
	// disk_low only for space measured low: unreadable free space (a missing volume) is the archive's
	// attention item, not a full disk (C101)
	d.updateComponent(compDisk, freeOK, diskDetail, now, "disk_low", 0, r.diskErr == nil)
	d.updateComponent(compEgress, r.egressErr == nil, healthCode(r.egressErr), now, "egress_open", egressOpenAfter, true)
	// The installer restarts the model server: the same patience as for the firewall.
	d.updateComponent(compLLMUser, r.llmUserErr == nil, healthCode(r.llmUserErr), now, "llm_not_isolated", egressOpenAfter, true)
}

// updateComponent logs a change of comp and raises kind once comp has been down for after; raise false
// keeps a new attention item from being raised (an item already raised stays until comp is ok).
func (d *Daemon) updateComponent(comp string, ok bool, detail string, now time.Time, kind string, after time.Duration, raise bool) {
	st := d.health[comp]
	if !st.known { // since the start; the item may be from before it (C176)
		had := d.attentionDetail(kind)
		st.attention = had != "" && had != detailManyMissing
	}
	if !st.known || st.ok != ok {
		d.appendEvent("", event.Health{Component: comp, OK: ok, Detail: detail})
		if !ok {
			st.downSince = now
		}
	}
	st.known, st.ok, st.detail = true, ok, detail
	switch {
	case ok && st.attention:
		d.setAttention(kind, false, "warning", "")
		st.attention = false
	case !ok && raise && !st.attention && now.Sub(st.downSince) >= after:
		d.setAttention(kind, true, "warning", detail)
		st.attention = true
	}
	d.health[comp] = st
}

func (d *Daemon) setAttention(kind string, active bool, severity, detail string) {
	d.appendEvent("", event.AttentionChanged{Kind: kind, Active: active, Severity: severity, Detail: detail})
}
