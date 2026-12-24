//go:build faultinject

package pipeline

// maxSteps: with this tag the index fails at every step (scripts\mac-test.ps1 -Tags faultinject).
const maxSteps = 1 << 30
