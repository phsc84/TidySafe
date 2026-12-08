package extract

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"time"
)

// Limits of the tool runner (§9.1).
const (
	MaxToolOutput = 2 << 20 // stdout and stderr each
	MaxStderrLog  = 4 << 10 // stderr kept for the operational log
	DefaultNoFile = 64
)

var (
	// ErrTimeout: the tool did not finish in time; its process group was killed.
	ErrTimeout = errors.New("extract: tool timed out")
	// ErrUnsupported: the tool runner needs unix process groups and rlimits (macOS, D7).
	ErrUnsupported = errors.New("extract: tool runner is only supported on macOS")
)

// Runner runs external tools through `tidysafe internal-exec` (§9.1): rlimits are set in the
// child before it execs the tool; the environment is fixed; the process group is killed on
// timeout; output is capped.
type Runner struct {
	Self           string        // absolute path of the tidysafe binary
	Timeout        time.Duration // extraction.timeout
	CPUSeconds     int           // RLIMIT_CPU
	FileSizeBytes  int64         // RLIMIT_FSIZE
	NoFile         int           // RLIMIT_NOFILE; 0 means 64
	TessdataPrefix string        // optional TESSDATA_PREFIX
	MaxOutput      int           // 0 means MaxToolOutput (tests lower it)
}

// Result of one tool run.
type Result struct {
	Stdout, Stderr  []byte
	StdoutTruncated bool
	StderrTruncated bool
	ExitCode        int // -1 when killed by a signal
	Duration        time.Duration
}

// StderrForLog returns stderr truncated for the operational log (§9.1).
func (r Result) StderrForLog() string {
	if len(r.Stderr) > MaxStderrLog {
		return string(r.Stderr[:MaxStderrLog]) + "…"
	}
	return string(r.Stderr)
}

// Env is the fixed environment of every tool (§9.1).
func (r *Runner) Env() []string {
	env := []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "OMP_THREAD_LIMIT=1"}
	if r.TessdataPrefix != "" {
		env = append(env, "TESSDATA_PREFIX="+r.TessdataPrefix)
	}
	return env
}

// argv builds `tidysafe internal-exec --cpu N --fsize B --nofile N -- tool args...`.
func (r *Runner) argv(tool string, args []string) ([]string, error) {
	if !filepath.IsAbs(r.Self) || !filepath.IsAbs(tool) {
		return nil, fmt.Errorf("extract: runner and tool paths must be absolute (%q, %q)", r.Self, tool)
	}
	nofile := r.NoFile
	if nofile == 0 {
		nofile = DefaultNoFile
	}
	a := []string{r.Self, "internal-exec",
		"--cpu", strconv.Itoa(r.CPUSeconds),
		"--fsize", strconv.FormatInt(r.FileSizeBytes, 10),
		"--nofile", strconv.Itoa(nofile),
		"--", tool}
	return append(a, args...), nil
}

// Run runs tool with args in dir (the per-file tmp directory). A non-zero exit is not an error
// (Result.ExitCode); a timeout returns ErrTimeout with the partial output.
func (r *Runner) Run(ctx context.Context, dir, tool string, args ...string) (Result, error) {
	argv, err := r.argv(tool, args)
	if err != nil {
		return Result{}, err
	}
	max := r.MaxOutput
	if max <= 0 {
		max = MaxToolOutput
	}
	return runProcess(ctx, dir, argv, r.Env(), r.Timeout, max)
}
