package journal

import (
	"runtime"
	"testing"
)

// requireUnix skips file-based journal tests on Windows: the journal relies on
// flock and POSIX rename semantics, and TidySafe runs on macOS only (SPEC D7).
// The pure JCS tests still run everywhere.
func requireUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("requires a unix system (SPEC D7); run on the Mac")
	}
}
