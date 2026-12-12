package pipeline

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A refused rules.yaml is journaled once, not at every scan; the old rules stay in force and the
// corrected file is loaded (§7.4).
func TestRefusedRulesOnce(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	p := filepath.Join(e.root, "rules", RulesFile)
	good, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	write := func(b []byte, age time.Duration) {
		t.Helper()
		if err := os.WriteFile(p, b, 0o640); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		os.Chtimes(p, at, at)
	}
	n, fp := len(d.View().Rules), d.View().Fingerprint
	if n == 0 || fp == "" || d.View().FingerprintOf.RulesSHA256 == "" {
		t.Fatalf("view: %d rules, fingerprint %q", n, fp)
	}
	write([]byte("version: 2\nrules: []\n"), 2*time.Hour)
	for range 3 {
		d.runOnce(t)
	}
	if got := len(eventsNamed(e.events(), "config_rejected")); got != 1 {
		t.Errorf("config_rejected %d times, want once", got)
	}
	if v := d.View(); len(v.Rules) != n || v.Fingerprint != fp {
		t.Error("the refused rules are in force")
	}
	write(append(good, "\n# changed\n"...), time.Hour)
	d.runOnce(t)
	if v := d.View(); len(v.Rules) != n || v.Fingerprint == fp {
		t.Error("the corrected rules were not loaded")
	}
}
