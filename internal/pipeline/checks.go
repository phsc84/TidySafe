package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/rules"
	"github.com/phsc84/tidysafe/internal/rulesrepo"
	"github.com/phsc84/tidysafe/internal/secrets"
)

// Check statuses.
const (
	CheckOK   = "ok"
	CheckFail = "fail"
	CheckWarn = "warn"
	CheckSkip = "skip"
)

// What a failing check means for the daemon (§6.7).
const (
	OnRefuse    = "refuse start"
	OnHalted    = "halted"
	OnAttention = "attention"
	OnWarning   = "doctor warning"
)

// CheckResult is the outcome of one startup check.
type CheckResult struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	OnFail string `json:"on_fail"`
}

// CheckEnv is what the checks need. UID is the effective uid of the process; the checks are
// meaningful for the daemon user (doctor runs as `sudo -u tidysafe tidysafe doctor`).
type CheckEnv struct {
	PolicyPath string
	Loaded     *config.Loaded
	UID        int
	Prober     Prober // S11; nil skips it
	// Doctor: read-only S7 instead of the daemon's locked tail check; S5 may probe in state_dir
	// itself when state_dir/tmp does not exist yet.
	Doctor bool
}

// RulesFile is the rules file inside rules_repo (§7.2).
const RulesFile = "rules.yaml"

// ProbeDir is the S5 probe directory below archive_root (§6.2, App. J.1 step 3).
const ProbeDir = ".tidysafe-probe"

// daemonUserChecks need the daemon user's private state or are about that user (C91).
var daemonUserChecks = map[string]bool{"S5": true, "S6": true, "S7": true, "S8": true, "S9": true, "S10": true, "S16": true}

// RunChecks runs S2–S13, S16 and S17 (S1 is loading the policy, done by the caller) in order.
// The daemon refuses to start if any check with OnFail "refuse start" fails (§6.7).
func RunChecks(env CheckEnv) []CheckResult {
	p := env.Loaded.Policy
	var out []CheckResult
	check := func(id, title, onFail string, fn func() (string, error)) {
		r := CheckResult{ID: id, Title: title, OnFail: onFail, Status: CheckOK}
		detail, err := fn()
		switch {
		case errors.Is(err, errSkip):
			r.Status, r.Detail = CheckSkip, detail
		case err != nil:
			r.Status, r.Detail = CheckFail, err.Error()
			if onFail == OnAttention || onFail == OnWarning {
				r.Status = CheckWarn
			}
		default:
			r.Detail = detail
		}
		out = append(out, r)
	}
	root := env.UID == 0
	asDaemon := "run as the daemon user: sudo -u tidysafe tidysafe doctor"
	// Doctor run by the admin user (C91): the state directory is private to the daemon user and
	// S5–S10 are about that user, so they are not checked. The daemon itself never skips them.
	admin := env.Doctor && slices.Contains(p.Control.AllowedUIDs, env.UID)
	notAsAdmin := fmt.Sprintf("not checked as uid %d: run doctor as the daemon user", env.UID)
	add := func(id, title, onFail string, fn func() (string, error)) {
		if admin && daemonUserChecks[id] {
			fn = func() (string, error) { return notAsAdmin, errSkip }
		}
		check(id, title, onFail, fn)
	}

	out = append(out, CheckResult{ID: "S1", Title: "policy loads strictly and validates", Status: CheckOK, OnFail: OnRefuse,
		Detail: "policy_sha256 " + env.Loaded.SHA256[:12]})

	roots := []string{p.Paths.Inbox, p.Paths.Review, p.Paths.Duplicates, p.Paths.ArchiveRoot, p.Paths.StateDir, p.Paths.RulesRepo}
	add("S2", "paths absolute, canonical, non-overlapping, no symlinks", OnRefuse, func() (string, error) {
		for _, r := range roots {
			if err := fsx.CheckCanonical(r); err != nil {
				return "", err
			}
		}
		return "", nil
	})
	add("S3", "inbox, review, duplicates, archive on one APFS volume", OnRefuse, func() (string, error) {
		return "", fsx.CheckSameAPFS(p.Paths.Inbox, p.Paths.Review, p.Paths.Duplicates, p.Paths.ArchiveRoot)
	})
	add("S4", "archive marker matches paths.archive_root_id, archive folders exist", OnRefuse, func() (string, error) {
		for _, f := range p.Paths.ArchiveFolders {
			if fi, err := os.Lstat(filepath.Join(p.Paths.ArchiveRoot, f)); err != nil || !fi.IsDir() {
				return "", fmt.Errorf("paths.archive_folders: %q is not a folder in %s", f, p.Paths.ArchiveRoot)
			}
		}
		if err := archiveWritable(p); err != nil {
			return "", err
		}
		return "", fsx.CheckMarker(p.Paths.ArchiveRoot, p.Paths.ArchiveRootID)
	})
	add("S5", "no-replace rename probe (EEXIST on collision)", OnRefuse, func() (string, error) {
		tmp := filepath.Join(p.Paths.StateDir, "tmp")
		if _, err := os.Stat(tmp); errors.Is(err, fs.ErrNotExist) {
			tmp = p.Paths.StateDir // state_dir/tmp is created at the first start; same volume
		}
		archiveProbe := filepath.Join(p.Paths.ArchiveRoot, ProbeDir)
		if _, err := os.Stat(archiveProbe); err != nil {
			return "", fmt.Errorf("%s missing: run the installer again (docs/INSTALL-MAC.md, B2)", archiveProbe)
		}
		for _, dir := range []string{tmp, archiveProbe} {
			if err := executor.Probe(dir); err != nil {
				return "", fmt.Errorf("%s: %w", dir, err)
			}
		}
		return "", nil
	})
	add("S6", "policy, its directory and the kill-switch directory not writable by the daemon user", OnRefuse, func() (string, error) {
		if root {
			return asDaemon, errSkip
		}
		for _, path := range []string{env.PolicyPath, filepath.Dir(env.PolicyPath), filepath.Dir(p.Runtime.KillSwitchFile)} {
			if err := notWritable(path); err != nil {
				return "", err
			}
		}
		return "", nil
	})
	add("S7", "journal chain tail verifies and matches the index", OnHalted, func() (string, error) {
		if !env.Doctor {
			return "checked when the journal is opened (§15.4)", nil
		}
		dir := filepath.Join(p.Paths.StateDir, "audit")
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			return "no journal yet (created at the first start)", nil
		}
		iseq, jseq, err := index.CheckReadOnly(filepath.Join(p.Paths.StateDir, "tidysafe.db"), dir)
		if errors.Is(err, index.ErrNoIndex) {
			return "no index yet (built at the next start)", nil
		}
		if err != nil {
			return "", fmt.Errorf("%w (fix: tidysafe reindex)", err)
		}
		return fmt.Sprintf("journal seq %d, index seq %d", jseq, iseq), nil
	})
	add("S8", "tools exist, are executable and not writable by the daemon user", OnRefuse, func() (string, error) {
		if root {
			return asDaemon, errSkip
		}
		t := p.Paths.Tools
		for _, tool := range []string{t.Pdfinfo, t.Pdftotext, t.Pdftoppm, t.Tesseract, t.Git, t.Sips} {
			if err := toolOK(tool); err != nil {
				return "", err
			}
		}
		return "", nil
	})
	add("S9", "secrets.yaml mode and owner; UI password set; API token if ui.api.enabled", OnRefuse, func() (string, error) {
		if root {
			return asDaemon, errSkip
		}
		f, err := secrets.Load(p.Secrets.File, env.UID)
		if err != nil {
			return "", err
		}
		return "", f.Check(p.UI.API.Enabled)
	})
	add("S10", "rules repo is a git repo without remotes; no state in a repo with a remote", OnRefuse, func() (string, error) {
		if err := rulesrepo.CheckRulesRepo(p.Paths.RulesRepo); err != nil {
			return "", err
		}
		for _, path := range []string{p.Paths.StateDir, p.Paths.RulesRepo, filepath.Dir(env.PolicyPath)} {
			if err := rulesrepo.CheckNotInRepoWithRemote(path); err != nil {
				return "", err
			}
		}
		return "", nil
	})
	add("S11", "LLM endpoint reachable, model present, digest pin matches", OnAttention, func() (string, error) {
		if env.Prober == nil {
			return "checked by the health probe", nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		info, err := env.Prober.LLM(ctx)
		if err != nil {
			return "", err
		}
		if pin := p.Classification.LLM.ModelDigest; pin != "" && info.Digest != "" && info.Digest != pin {
			return "", fmt.Errorf("model digest %s does not match the pin %s", info.Digest, pin)
		}
		return fmt.Sprintf("%s via %s, digest %s", info.Model, info.Provider, shortDigest(info.Digest)), nil
	})
	add("S12", "rules file valid", OnRefuse, func() (string, error) {
		n, err := checkRulesFile(filepath.Join(p.Paths.RulesRepo, RulesFile), p)
		return fmt.Sprintf("%d rules", n), err
	})
	add("S13", "ui.bind is 127.0.0.1 with a fixed port", OnRefuse, func() (string, error) {
		host, port, err := net.SplitHostPort(p.UI.Bind)
		if n, perr := strconv.Atoi(port); err != nil || host != "127.0.0.1" || perr != nil || n <= 0 {
			return "", fmt.Errorf("ui.bind %q", p.UI.Bind)
		}
		return "", nil
	})
	add("S16", "egress firewall drops the daemon user's packets (pf)", OnAttention, func() (string, error) {
		if env.Prober == nil {
			return "checked by the health probe", nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := env.Prober.Egress(ctx); err != nil {
			return "", fmt.Errorf("%w (fix: run the installer, INSTALL-MAC B2)", err)
		}
		return "a connection to " + egressProbeAddr + " was dropped", nil
	})
	add("S17", "the model server runs as "+LLMUser, OnAttention, func() (string, error) {
		if env.Prober == nil {
			return "checked by the health probe", nil
		}
		if err := env.Prober.LLMUser(); err != nil {
			return "", fmt.Errorf("%w (fix: run the installer, INSTALL-MAC B2)", err)
		}
		return "", nil
	})
	return out
}

// archiveWritable: outside dry_run the daemon files documents, so it needs write access to the
// archive folders. The installation gives it only then (§22.5, C51).
func archiveWritable(p *config.Policy) error {
	if p.Runtime.Mode == config.ModeDryRun {
		return nil
	}
	folders := []string{p.Paths.ArchiveRoot}
	if len(p.Paths.ArchiveFolders) > 0 {
		folders = nil
		for _, f := range p.Paths.ArchiveFolders {
			folders = append(folders, filepath.Join(p.Paths.ArchiveRoot, f))
		}
	}
	for _, f := range folders {
		if err := writable(f); err != nil {
			return fmt.Errorf("mode %s needs write access to the archive; run the installer (docs/INSTALL-MAC.md, B2): %w", p.Runtime.Mode, err)
		}
	}
	return nil
}

// Refusing returns the failed checks that refuse the start.
func Refusing(rs []CheckResult) []CheckResult {
	var out []CheckResult
	for _, r := range rs {
		if r.Status == CheckFail && r.OnFail == OnRefuse {
			out = append(out, r)
		}
	}
	return out
}

var errSkip = errors.New("skip")

func shortDigest(d string) string {
	if len(d) > 12 {
		return d[:12]
	}
	if d == "" {
		return "unknown"
	}
	return d
}

func toolOK(path string) error {
	fi, err := os.Stat(path) // follows symlinks: Homebrew tools are links into the Cellar
	if err != nil {
		return fmt.Errorf("tool %s: %w", path, err)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("tool %s is not a regular file", path)
	}
	if err := executable(path); err != nil {
		return fmt.Errorf("tool %s is not executable: %w", path, err)
	}
	return notWritable(path)
}

// checkRulesFile is S12: a regular file that the rule engine accepts against the policy's
// categories (§7.2, §7.3 1–2). It returns the number of rules.
func checkRulesFile(path string, p *config.Policy) (int, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return 0, fmt.Errorf("rules file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return 0, fmt.Errorf("rules file %s is not a regular file", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("rules file: %w", err)
	}
	cats := map[string]bool{}
	for id := range p.Categories {
		cats[id] = true
	}
	c, err := rules.Parse(b, cats)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", path, err)
	}
	return len(c.File.Rules), nil
}

// CheckError lists the checks that refused the start.
type CheckError struct{ Failed []CheckResult }

func (e *CheckError) Error() string {
	var b strings.Builder
	b.WriteString("pipeline: startup checks failed (run tidysafe doctor):")
	for _, r := range e.Failed {
		fmt.Fprintf(&b, "\n  %s %s: %s", r.ID, r.Title, r.Detail)
	}
	return b.String()
}
