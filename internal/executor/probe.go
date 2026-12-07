// Package executor is the only component that moves documents (SPEC §12). In M0 it provides
// the startup probe; moves, recovery and the rate limit follow in M1/M2.
package executor

import "github.com/phsc84/tidysafe/internal/fsx/mutate"

// Probe runs startup check S5 in dir (§6.7). The executor owns it because only the executor,
// rulesrepo, journal and ingest may use fsx/mutate (§5.1).
func Probe(dir string) error { return mutate.Probe(dir) }
