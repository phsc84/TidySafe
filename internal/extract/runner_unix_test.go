//go:build unix

package extract

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRunnerTimeoutKillsGroup(t *testing.T) {
	requireUnix(t)
	r := testRunner(t)
	r.Timeout = 300 * time.Millisecond
	start := time.Now()
	// The shell starts a background child and prints its pid; the whole group must die.
	res, err := r.Run(context.Background(), t.TempDir(), "/bin/sh", "-c", "sleep 30 & echo $!; wait")
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if time.Since(start) > 4*time.Second {
		t.Errorf("timeout took %s", time.Since(start))
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(string(res.Stdout)))
	if perr != nil {
		t.Fatalf("child pid not printed: %q", res.Stdout)
	}
	time.Sleep(100 * time.Millisecond)
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("child %d still alive after the timeout: %v", pid, err)
	}
}
