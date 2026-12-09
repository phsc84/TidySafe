//go:build !faultinject

package executor

func runCrashChild(string) int { return 2 }
