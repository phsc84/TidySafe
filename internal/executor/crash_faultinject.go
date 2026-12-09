//go:build faultinject

package executor

import "os"

// crashAt exits with 99 at the named point when TIDYSAFE_CRASH_AT selects it (§23.1).
func crashAt(point string) {
	if os.Getenv("TIDYSAFE_CRASH_AT") == point {
		os.Exit(99)
	}
}
