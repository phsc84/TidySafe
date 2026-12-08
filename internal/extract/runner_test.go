package extract

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary act as `tidysafe internal-exec`, so the runner tests exercise the
// real rlimit-and-exec path without the CLI binary (the Mac has no source, D28).
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "internal-exec" {
		os.Exit(fakeInternalExec(os.Args[2:]))
	}
	os.Exit(m.Run())
}

func fakeInternalExec(args []string) int {
	var cpu, nofile int
	var fsize int64
	for len(args) >= 2 && args[0] != "--" {
		v, _ := strconv.ParseInt(args[1], 10, 64)
		switch args[0] {
		case "--cpu":
			cpu = int(v)
		case "--fsize":
			fsize = v
		case "--nofile":
			nofile = int(v)
		}
		args = args[2:]
	}
	if len(args) < 2 {
		return 2
	}
	err := ExecWithLimits(cpu, fsize, nofile, args[1], args[2:])
	fmt.Fprintln(os.Stderr, err)
	return 1
}

func requireUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the tool runner needs unix process groups and rlimits (SPEC D7); run on the Mac")
	}
}

func testRunner(t *testing.T) *Runner {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return &Runner{Self: self, Timeout: 5 * time.Second, CPUSeconds: 30, FileSizeBytes: 1 << 20}
}

func TestRunnerBasics(t *testing.T) {
	requireUnix(t)
	r := testRunner(t)
	dir := t.TempDir()
	ctx := context.Background()

	res, err := r.Run(ctx, dir, "/bin/echo", "hello")
	if err != nil || string(res.Stdout) != "hello\n" || res.ExitCode != 0 {
		t.Errorf("echo: %q %d %v", res.Stdout, res.ExitCode, err)
	}
	res, _ = r.Run(ctx, dir, "/usr/bin/env")
	env := string(res.Stdout)
	for _, want := range []string{"PATH=/usr/bin:/bin\n", "LANG=C.UTF-8\n", "OMP_THREAD_LIMIT=1\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %q:\n%s", want, env)
		}
	}
	if strings.Contains(env, "HOME=") {
		t.Errorf("the environment must be fixed, got HOME:\n%s", env)
	}
	res, _ = r.Run(ctx, dir, "/bin/pwd")
	if real, _ := filepath.EvalSymlinks(dir); strings.TrimSpace(string(res.Stdout)) != real && strings.TrimSpace(string(res.Stdout)) != dir {
		t.Errorf("cwd = %q, want %q", res.Stdout, dir)
	}
	res, err = r.Run(ctx, dir, "/usr/bin/false")
	if err != nil || res.ExitCode != 1 {
		t.Errorf("false: exit %d, %v (a non-zero exit is not an error)", res.ExitCode, err)
	}
	if _, err := r.Run(ctx, dir, "echo", "relative"); err == nil {
		t.Error("relative tool path accepted")
	}
	res, _ = r.Run(ctx, dir, "/bin/sh", "-c", "echo oops >&2; exit 3")
	if res.ExitCode != 3 || res.StderrForLog() != "oops\n" {
		t.Errorf("stderr: %q exit %d", res.Stderr, res.ExitCode)
	}
}

func TestRunnerOutputCap(t *testing.T) {
	requireUnix(t)
	r := testRunner(t)
	r.MaxOutput = 1000
	res, err := r.Run(context.Background(), t.TempDir(), "/bin/sh", "-c", "head -c 5000 /dev/zero; head -c 3000 /dev/zero >&2")
	if err != nil || len(res.Stdout) != 1000 || !res.StdoutTruncated || len(res.Stderr) != 1000 || !res.StderrTruncated {
		t.Errorf("caps: out %d (%v), err %d (%v), %v", len(res.Stdout), res.StdoutTruncated, len(res.Stderr), res.StderrTruncated, err)
	}
}

func TestRunnerRlimits(t *testing.T) {
	requireUnix(t)
	r := testRunner(t)
	dir := t.TempDir()
	r.FileSizeBytes = 1000
	res, err := r.Run(context.Background(), dir, "/bin/sh", "-c", "head -c 5000 /dev/zero > big")
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "big")); fi == nil || fi.Size() > 1000 || res.ExitCode == 0 {
		t.Errorf("RLIMIT_FSIZE not enforced: %v, exit %d", fi, res.ExitCode)
	}

	r = testRunner(t)
	r.CPUSeconds = 1
	r.Timeout = 20 * time.Second
	start := time.Now()
	res, err = r.Run(context.Background(), dir, "/bin/sh", "-c", "while :; do :; done")
	if err != nil || res.ExitCode == 0 || time.Since(start) > 10*time.Second {
		t.Errorf("RLIMIT_CPU not enforced: exit %d after %s, %v", res.ExitCode, time.Since(start), err)
	}

	r = testRunner(t)
	r.NoFile = 8
	res, _ = r.Run(context.Background(), dir, "/bin/sh", "-c", "ulimit -n")
	if strings.TrimSpace(string(res.Stdout)) != "8" {
		t.Errorf("RLIMIT_NOFILE = %q, want 8", res.Stdout)
	}
}
