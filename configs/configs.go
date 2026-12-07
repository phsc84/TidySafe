// Package configs embeds the example configuration files (SPEC App. C, D), so tests and the
// CLI can use them without the source tree (test binaries run on the Mac, D28).
package configs

import _ "embed"

// PolicyExample is configs/policy.example.yaml (App. C).
//
//go:embed policy.example.yaml
var PolicyExample []byte

// RulesExample is configs/rules.example.yaml (App. D).
//
//go:embed rules.example.yaml
var RulesExample []byte
