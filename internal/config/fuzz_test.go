package config

import (
	"testing"

	"github.com/phsc84/tidysafe/configs"
)

// Any text gives a policy that passes the checks, or an error; never a panic.
func FuzzPolicy(f *testing.F) {
	f.Add(string(configs.PolicyExample))
	f.Add("version: 1\nruntime: { mode: live }\n")
	f.Add("a: &a [*a]\n")
	f.Fuzz(func(t *testing.T, s string) {
		if l, err := Parse([]byte(s)); err == nil && (l.Policy == nil || l.Policy.Location == nil || l.SHA256 == "") {
			t.Errorf("incomplete policy from %q", s)
		}
		ParseLoose([]byte(s))
	})
}
