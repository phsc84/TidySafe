package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// Exit codes of §17.3 beyond ok/error/usage/verify.
const (
	exitUnreachable = 3
	exitForbidden   = 4
	exitRefused     = 6
)

// cliTimeout bounds one socket call (the daemon answers "timeout" after 60 s itself).
const cliTimeout = 70 * time.Second

// exitFor maps a control error to the exit codes of §17.3.
func exitFor(err error) int {
	var pe *control.Error
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, control.ErrUnreachable):
		return exitUnreachable
	case errors.As(err, &pe):
		switch pe.Code {
		case control.CodeForbidden:
			return exitForbidden
		case control.CodeHalted, control.CodeKillSwitch, control.CodeConflict:
			return exitRefused
		case control.CodeBadRequest, control.CodeNotImplemented:
			return exitUsage
		}
	}
	return exitError
}

// loadPolicy loads the policy for a CLI command and reports errors on stderr.
func loadPolicy(path string, stderr io.Writer, cmd string) (*config.Policy, int) {
	l, err := config.Load(path)
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe %s: %v\n", cmd, err)
		return nil, exitError
	}
	return l.Policy, exitOK
}

// call sends one command to the daemon and reports errors on stderr.
func call(p *config.Policy, cmd string, args any, stderr io.Writer) (json.RawMessage, int) {
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	res, err := control.Call(ctx, p.Control.Socket, cmd, args)
	if err != nil {
		if errors.Is(err, control.ErrUnreachable) {
			fmt.Fprintf(stderr, "tidysafe %s: the daemon is not reachable on %s\n", cmd, p.Control.Socket)
		} else {
			fmt.Fprintf(stderr, "tidysafe %s: %v\n", cmd, err)
		}
		return nil, exitFor(err)
	}
	return res, exitOK
}

func newFlags(name string, stderr io.Writer) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs, fs.String("policy", defaultPolicy, "policy file")
}

// cmdStatus: `tidysafe status [--json]` (§17.2).
func cmdStatus(args []string, stdout, stderr io.Writer) int {
	fl, policy := newFlags("status", stderr)
	asJSON := fl.Bool("json", false, "print the raw JSON answer")
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: tidysafe status [--json] [--policy PATH]")
		return exitUsage
	}
	p, rc := loadPolicy(*policy, stderr, "status")
	if rc != exitOK {
		return rc
	}
	res, rc := call(p, "status", nil, stderr)
	if rc != exitOK {
		return rc
	}
	if *asJSON {
		fmt.Fprintln(stdout, string(res))
		return exitOK
	}
	var st pipeline.StatusResult
	if err := json.Unmarshal(res, &st); err != nil {
		fmt.Fprintf(stderr, "tidysafe status: %v\n", err)
		return exitError
	}
	printStatus(stdout, st)
	return exitOK
}

func printStatus(w io.Writer, st pipeline.StatusResult) {
	state := "running"
	if st.Halted != nil {
		state = fmt.Sprintf("HALTED since %s (%s", st.Halted.Since, st.Halted.Reason)
		if st.Halted.Detail != "" {
			state += ": " + st.Halted.Detail
		}
		state += ") — fix the cause, then: tidysafe resume"
	}
	fmt.Fprintf(w, "state:        %s\n", state)
	fmt.Fprintf(w, "mode:         %s\n", st.Mode)
	if st.KillSwitch {
		fmt.Fprintln(w, "kill switch:  SET — no file moves until: tidysafe resume")
	}
	if !st.IndexOK {
		fmt.Fprintln(w, "index:        not trusted — run: tidysafe reindex")
	}
	var counts []string
	for _, k := range []string{"inbox", "review", "archived", "duplicate", "blocked", "gone"} {
		if n := st.Counts[k]; n > 0 {
			counts = append(counts, fmt.Sprintf("%s %d", k, n))
		}
	}
	if len(counts) > 0 {
		fmt.Fprintf(w, "files:        %s\n", strings.Join(counts, ", "))
	}
	if in := st.Ingest; in != nil {
		switch {
		case !in.Running:
			fmt.Fprintln(w, "uploads:      ingest agent not running")
		case !in.SourceOK:
			fmt.Fprintln(w, "uploads:      ingest agent running, but it cannot read the upload folder")
		case in.Blocked:
			fmt.Fprintln(w, "uploads:      ingest agent running, but it cannot take over uploads; see its log")
		default:
			fmt.Fprintf(w, "uploads:      ingest agent running, %d waiting, %d not downloaded, %d not taken over\n", in.Pending, in.NotDownloaded, in.Left)
		}
	}
	fmt.Fprintf(w, "journal:      seq %d, %d unseen notable events\n", st.LastSeq, st.UnseenNotable)
	fmt.Fprintf(w, "fingerprint:  %.12s\n", st.Fingerprint)
	if len(st.Attention) == 0 {
		fmt.Fprintln(w, "attention:    none")
		return
	}
	fmt.Fprintln(w, "attention:")
	for _, a := range st.Attention {
		line := fmt.Sprintf("  %-8s %s (since %s)", a.Severity, a.Kind, a.Since)
		if a.Detail != "" {
			line += " — " + a.Detail
		}
		fmt.Fprintln(w, line)
	}
}

// cmdStop: `tidysafe stop` creates the kill-switch file (O_EXCL, 0640, timestamp and user)
// without needing the daemon (§17.2, I10).
func cmdStop(args []string, stdout, stderr io.Writer, clk clock.Clock) int {
	fl, policy := newFlags("stop", stderr)
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: tidysafe stop [--policy PATH]")
		return exitUsage
	}
	p, rc := loadPolicy(*policy, stderr, "stop")
	if rc != exitOK {
		return rc
	}
	path := p.Runtime.KillSwitchFile
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if errors.Is(err, fs.ErrExist) {
		fmt.Fprintf(stdout, "kill switch already set (%s)\n", path)
		return exitOK
	}
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe stop: %v\n", err)
		return exitError
	}
	fmt.Fprintf(f, "stopped %s by uid:%d\n", clk.Now().UTC().Format(time.RFC3339), os.Getuid())
	if err := f.Sync(); err != nil {
		f.Close()
		fmt.Fprintf(stderr, "tidysafe stop: %v\n", err)
		return exitError
	}
	f.Close()
	fmt.Fprintf(stdout, "kill switch set (%s): no file moves until tidysafe resume\n", path)
	return exitOK
}

// cmdResume: `tidysafe resume` removes the kill-switch file, then sends resume (§17.2, §12.6).
func cmdResume(args []string, stdout, stderr io.Writer) int {
	fl, policy := newFlags("resume", stderr)
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: tidysafe resume [--policy PATH]")
		return exitUsage
	}
	p, rc := loadPolicy(*policy, stderr, "resume")
	if rc != exitOK {
		return rc
	}
	path := p.Runtime.KillSwitchFile
	switch fi, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		fmt.Fprintf(stderr, "tidysafe resume: %v\n", err)
		return exitError
	case !fi.Mode().IsRegular():
		fmt.Fprintf(stderr, "tidysafe resume: %s is not a regular file; remove it by hand\n", path)
		return exitError
	default:
		if err := os.Remove(path); err != nil {
			fmt.Fprintf(stderr, "tidysafe resume: %v\n", err)
			return exitError
		}
		fmt.Fprintf(stdout, "kill switch removed (%s)\n", path)
	}
	if _, rc := call(p, "resume", nil, stderr); rc != exitOK {
		return rc
	}
	fmt.Fprintln(stdout, "resumed")
	return exitOK
}

// cmdReindex: `tidysafe reindex` rebuilds the index from the journal (§16.3).
func cmdReindex(args []string, stdout, stderr io.Writer) int {
	fl, policy := newFlags("reindex", stderr)
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: tidysafe reindex [--policy PATH]")
		return exitUsage
	}
	p, rc := loadPolicy(*policy, stderr, "reindex")
	if rc != exitOK {
		return rc
	}
	res, rc := call(p, "reindex", nil, stderr)
	if rc != exitOK {
		return rc
	}
	var r struct {
		LastSeq int64 `json:"last_seq"`
	}
	json.Unmarshal(res, &r)
	fmt.Fprintf(stdout, "index rebuilt from the journal up to seq %d (the old index is kept as tidysafe.db.bak-<time>)\n", r.LastSeq)
	return exitOK
}

// cmdRunOnce: `tidysafe run --once [--dry-run]` asks the daemon for one scan now (§17.2).
func cmdRunOnce(args []string, stdout, stderr io.Writer) int {
	fl, policy := newFlags("run", stderr)
	once := fl.Bool("once", false, "run one scan now")
	dry := fl.Bool("dry-run", false, "decide and journal, but move nothing")
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 || !*once {
		fmt.Fprintln(stderr, "usage: tidysafe run --once [--dry-run] [--policy PATH]")
		return exitUsage
	}
	p, rc := loadPolicy(*policy, stderr, "run")
	if rc != exitOK {
		return rc
	}
	res, rc := call(p, "run_once", map[string]any{"dry_run": *dry}, stderr)
	if rc != exitOK {
		return rc
	}
	var r pipeline.RunResult
	if err := json.Unmarshal(res, &r); err != nil {
		fmt.Fprintf(stderr, "tidysafe run: %v\n", err)
		return exitError
	}
	if r.RunID == "" {
		fmt.Fprintln(stdout, "nothing to do (no new or changed files, or the daemon is halted or stopped)")
		return exitOK
	}
	c := r.Counts
	fmt.Fprintf(stdout, "run %s: filed %d, review %d, duplicate %d, deferred %d, skipped %d, errors %d\n",
		r.RunID, c.Filed, c.Review, c.Duplicate, c.Deferred, c.Skipped, c.Errors)
	return exitOK
}

// cmdRetry: `tidysafe retry [--policy PATH] <file_id>` unblocks a file blocked after repeated
// errors (§12.6, §17.2); the daemon processes it at the next scan.
func cmdRetry(args []string, stdout, stderr io.Writer) int {
	const use = "usage: tidysafe retry [--policy PATH] <file_id>"
	fl, policy := newFlags("retry", stderr)
	if err := fl.Parse(args); err != nil || fl.NArg() != 1 {
		fmt.Fprintln(stderr, use)
		return exitUsage
	}
	if !fileIDOnlyRE.MatchString(fl.Arg(0)) {
		fmt.Fprintln(stderr, "tidysafe retry: one file_id (64 hex characters) is required")
		fmt.Fprintln(stderr, use)
		return exitUsage
	}
	p, rc := loadPolicy(*policy, stderr, "retry")
	if rc != exitOK {
		return rc
	}
	res, rc := call(p, "retry", control.RetryArgs{FileID: fl.Arg(0)}, stderr)
	if rc != exitOK {
		return rc
	}
	var r pipeline.RetryResult
	json.Unmarshal(res, &r)
	fmt.Fprintf(stdout, "unblocked: %s is processed again at the next scan\n", r.Name)
	return exitOK
}

// cmdUndo: `tidysafe undo [--policy PATH] <seq|file_id>` moves an archived file back to review
// and opens a review item with its current values (§12.1, §14.1, §17.2).
func cmdUndo(args []string, stdout, stderr io.Writer) int {
	const use = "usage: tidysafe undo [--policy PATH] <seq|file_id>"
	fl, policy := newFlags("undo", stderr)
	if err := fl.Parse(args); err != nil || fl.NArg() != 1 {
		fmt.Fprintln(stderr, use)
		return exitUsage
	}
	if !seqOrFileIDRE.MatchString(fl.Arg(0)) {
		fmt.Fprintln(stderr, "tidysafe undo: one seq or file_id is required")
		fmt.Fprintln(stderr, use)
		return exitUsage
	}
	p, rc := loadPolicy(*policy, stderr, "undo")
	if rc != exitOK {
		return rc
	}
	res, rc := call(p, "undo", control.UndoArgs{Target: fl.Arg(0)}, stderr)
	if rc != exitOK {
		return rc
	}
	var r pipeline.UndoResult
	json.Unmarshal(res, &r)
	fmt.Fprintf(stdout, "moved back to review: %s\n", r.ReviewID)
	return exitOK
}
