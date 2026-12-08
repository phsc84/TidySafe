//go:build unix

package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func runProcess(ctx context.Context, dir string, argv, env []string, timeout time.Duration, max int) (Result, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = nil
	out, errOut := &capped{max: max}, &capped{max: max}
	cmd.Stdout, cmd.Stderr = out, errOut
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// On timeout kill the whole process group, so children of the tool die too (§9.1).
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second

	start := time.Now()
	err := cmd.Run()
	res := Result{Stdout: out.buf.Bytes(), Stderr: errOut.buf.Bytes(),
		StdoutTruncated: out.truncated, StderrTruncated: errOut.truncated, Duration: time.Since(start)}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	if ctx.Err() == context.DeadlineExceeded {
		if cmd.Process != nil {
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // leftovers after the leader exited
		}
		return res, ErrTimeout
	}
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		return res, fmt.Errorf("extract: run %s: %w", argv[len(argv)-1], err)
	}
	return res, nil
}

// ExecWithLimits is the body of `tidysafe internal-exec` (§9.1): set RLIMIT_CPU, RLIMIT_FSIZE
// and RLIMIT_NOFILE, then replace the process with the tool. It returns only on error.
func ExecWithLimits(cpuSeconds int, fileSize int64, nofile int, tool string, args []string) error {
	if len(tool) == 0 || tool[0] != '/' {
		return fmt.Errorf("extract: tool path must be absolute: %q", tool)
	}
	limits := []struct {
		res int
		val uint64
	}{
		{unix.RLIMIT_CPU, uint64(cpuSeconds)},
		{unix.RLIMIT_FSIZE, uint64(fileSize)},
		{unix.RLIMIT_NOFILE, uint64(nofile)},
	}
	for _, l := range limits {
		if l.val == 0 {
			continue // 0 = keep the inherited limit
		}
		if err := unix.Setrlimit(l.res, &unix.Rlimit{Cur: l.val, Max: l.val}); err != nil {
			return fmt.Errorf("extract: setrlimit %d: %w", l.res, err)
		}
	}
	return syscall.Exec(tool, append([]string{tool}, args...), os.Environ())
}

// capped keeps the first max bytes and drops the rest.
type capped struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room < len(p) {
		c.truncated = true
		if room > 0 {
			c.buf.Write(p[:room])
		}
		return len(p), nil // keep draining the pipe
	}
	return c.buf.Write(p)
}
