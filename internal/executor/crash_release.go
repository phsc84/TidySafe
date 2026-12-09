//go:build !faultinject

package executor

// crashAt is a no-op outside fault-injection builds.
func crashAt(string) {}
