package pipeline

import (
	"errors"
	"testing"
	"time"
)

// TestLLMUserResult: how S17 judges the user who listens on the port of the model server (C123).
func TestLLMUserResult(t *testing.T) {
	found := func(string) (string, error) { return "452", nil }
	missing := func(string) (string, error) { return "", errors.New("unknown user") }
	for _, c := range []struct {
		name      string
		uid       int
		listening bool
		lookup    func(string) (string, error)
		isolated  bool
	}{
		{"its own user", 452, true, found, true},
		{"the admin user", 501, true, found, false},
		{"no such user", 501, true, missing, false},
		{"nobody listens: S11 reports that", 0, false, missing, true},
	} {
		if err := llmUserResult(c.uid, c.listening, c.lookup); (err == nil) != c.isolated || err != nil && !errors.Is(err, ErrLLMNotIsolated) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// TestHealthLLMUser: llm_not_isolated after 10 minutes; it clears when the server runs as its own user.
func TestHealthLLMUser(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	e.prober.set(func(p *fakeProber) { p.llmUserErr = ErrLLMNotIsolated })
	d.probe()
	if k := attentionKinds(statusOf(t, d)); k != "" {
		t.Errorf("attention right after the failure: %q", k)
	}
	e.clk.Advance(11 * time.Minute)
	d.probe()
	if k := attentionKinds(statusOf(t, d)); k != "llm_not_isolated" {
		t.Errorf("attention after 11 min: %q, want llm_not_isolated", k)
	}
	e.prober.set(func(p *fakeProber) { p.llmUserErr = nil })
	d.probe()
	if k := attentionKinds(statusOf(t, d)); k != "" {
		t.Errorf("attention after recovery: %q", k)
	}
	d.stop()
	if e.count("health", dataIs("detail", "other_user")) != 1 {
		t.Error("not logged with code other_user")
	}
}
