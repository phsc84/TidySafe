package pipeline

import (
	"context"
	"errors"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
)

// TestEgressResult: how S16 reads the dial to 127.0.0.1:1 (§6.7, C93).
func TestEgressResult(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	timeout := &net.OpError{Op: "dial", Net: "tcp", Err: context.DeadlineExceeded}
	filtered := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)}
	tests := []struct {
		name string
		err  error
		open bool
	}{
		{"accepted", nil, true},
		{"refused: no filter", refused, true},
		{"timeout: dropped by pf", timeout, false},
		{"other error of the filter", filtered, false},
	}
	for _, tc := range tests {
		got := egressResult(tc.err)
		if open := errors.Is(got, ErrEgressOpen); open != tc.open {
			t.Errorf("%s: %v, want open=%v", tc.name, got, tc.open)
		}
	}
}

// TestEgressProbeWithoutFilter: the test user has no pf anchor, so the real probe sees the
// connection refused and reports the firewall as not active.
func TestEgressProbeWithoutFilter(t *testing.T) {
	requireUnix(t)
	if err := NewProber(nil).Egress(context.Background()); !errors.Is(err, ErrEgressOpen) {
		t.Fatalf("Egress = %v, want ErrEgressOpen", err)
	}
}

func statusOf(t *testing.T, d *running) map[string]any {
	t.Helper()
	m, err := d.cmd(t, "status")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestHealthEgress: egress_open only after 10 minutes, so that a restart raises none (C96), and it
// clears when pf drops again.
func TestHealthEgress(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	e.prober.set(func(p *fakeProber) { p.egressErr = ErrEgressOpen })
	d.probe()
	if k := attentionKinds(statusOf(t, d)); k != "" {
		t.Errorf("attention right after the failure: %q", k)
	}
	e.clk.Advance(11 * time.Minute)
	d.probe()
	if k := attentionKinds(statusOf(t, d)); k != "egress_open" {
		t.Errorf("attention after 11 min: %q, want egress_open", k)
	}
	e.prober.set(func(p *fakeProber) { p.egressErr = nil })
	d.probe()
	if k := attentionKinds(statusOf(t, d)); k != "" {
		t.Errorf("attention after recovery: %q", k)
	}
	d.stop()
	if e.count("health", dataIs("detail", "open")) != 1 {
		t.Error("egress down not logged with code open")
	}
}

// What needed attention before a restart, and is right again after it, needs none (C176).
func TestAttentionEndsAfterARestart(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	e.prober.set(func(p *fakeProber) { p.egressErr = ErrEgressOpen })
	d.probe()
	e.clk.Advance(11 * time.Minute)
	d.probe()

	e.writePolicy("version: nonsense\n")
	d.do(func() { d.reload("test") })
	if k := attentionKinds(statusOf(t, d)); k != "config_rejected,egress_open" {
		t.Fatalf("attention: %q", k)
	}
	d.stop()

	e.writePolicy(e.src)
	e.prober.set(func(p *fakeProber) { p.egressErr = nil })
	d = e.start()
	d.probe()
	if k := attentionKinds(statusOf(t, d)); k != "" {
		t.Errorf("attention after the restart: %q", k)
	}
	d.stop()
}
