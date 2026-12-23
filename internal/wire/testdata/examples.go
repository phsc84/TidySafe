// Package testdata has one example answer of the API per page and state (SPEC-gui §18.3). The
// daemon's tests build them from a synthetic index and compare; the tests of the window show them.
// Everything in them is fictitious. To write them again: TIDYSAFE_EXAMPLES=1 go test ./internal/api -run TestExamples
package testdata

import "embed"

// Files has the examples: <name>.json.
//
//go:embed *.json
var Files embed.FS
