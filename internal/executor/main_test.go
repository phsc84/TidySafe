package executor

import (
	"os"
	"testing"
)

// TestMain lets the test binary act as the crashing child of the crash-point tests
// (crash_faultinject_test.go); in other builds runCrashChild does nothing.
func TestMain(m *testing.M) {
	if dir := os.Getenv("TIDYSAFE_CRASH_CHILD"); dir != "" {
		os.Exit(runCrashChild(dir))
	}
	os.Exit(m.Run())
}
