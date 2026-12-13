package main

import (
	"os"
	"testing"
)

// TestMain lets the test binary act as `tidysafe internal-exec` (§9.1). The daemon started by a
// test calls its own binary as tool runner; without this hook that call would run all tests
// again, which start a daemon again, without end.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "internal-exec" {
		os.Exit(cmdInternalExec(os.Args[2:], os.Stderr))
	}
	os.Exit(m.Run())
}
