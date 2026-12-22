package pipeline

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/index"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/llm"
)

func (e *env) checks(doctor bool) map[string]CheckResult {
	e.t.Helper()
	loaded, err := config.Load(e.policy)
	if err != nil {
		e.t.Fatal(err)
	}
	return e.checksFor(loaded, doctor)
}

func (e *env) checksFor(loaded *config.Loaded, doctor bool) map[string]CheckResult {
	// The test policy lists the test's uid in allowed_uids (for the control socket); doctor would
	// then take it for the admin user and skip S5–S10 (C91). Here it runs as the daemon user.
	defer func(uids []int) { loaded.Policy.Control.AllowedUIDs = uids }(loaded.Policy.Control.AllowedUIDs)
	loaded.Policy.Control.AllowedUIDs = []int{os.Getuid() + 1}
	out := map[string]CheckResult{}
	for _, r := range RunChecks(CheckEnv{PolicyPath: e.policy, Loaded: loaded, UID: os.Getuid(), Prober: e.prober, Doctor: doctor}) {
		out[r.ID] = r
	}
	return out
}

func failed(rs map[string]CheckResult) []string {
	var ids []string
	for _, id := range []string{"S1", "S2", "S3", "S4", "S5", "S6", "S7", "S8", "S9", "S10", "S11", "S12", "S13", "S16", "S17"} {
		if rs[id].Status == CheckFail || rs[id].Status == CheckWarn {
			ids = append(ids, id+"("+rs[id].Detail+")")
		}
	}
	return ids
}

func TestChecksPassOnCompleteInstall(t *testing.T) {
	e := newEnv(t)
	for _, doctor := range []bool{false, true} {
		rs := e.checks(doctor)
		if f := failed(rs); len(f) != 0 {
			t.Errorf("doctor=%v: failing checks on a complete installation: %v", doctor, f)
		}
		if len(rs) != 15 {
			t.Errorf("%d checks, want S1–S13, S16 and S17", len(rs))
		}
	}
}

// TestChecksAsAdminUser: doctor run by a uid in control.allowed_uids skips the checks about the
// daemon user instead of failing them; the daemon never skips them (C91).
func TestChecksAsAdminUser(t *testing.T) {
	e := newEnv(t)
	loaded, err := config.Load(e.policy)
	if err != nil {
		t.Fatal(err)
	}
	const admin = 501
	loaded.Policy.Control.AllowedUIDs = []int{admin}
	run := func(doctor bool) map[string]CheckResult {
		out := map[string]CheckResult{}
		for _, r := range RunChecks(CheckEnv{PolicyPath: e.policy, Loaded: loaded, UID: admin, Doctor: doctor}) {
			out[r.ID] = r
		}
		return out
	}
	rs := run(true)
	for _, id := range []string{"S5", "S6", "S7", "S8", "S9", "S10", "S16"} {
		if r := rs[id]; r.Status != CheckSkip || r.Detail != "not checked as uid 501: run doctor as the daemon user" {
			t.Errorf("doctor as admin: %s = %s %q, want skip", id, r.Status, r.Detail)
		}
	}
	for _, id := range []string{"S1", "S2", "S3", "S4", "S12", "S13"} {
		if rs[id].Status != CheckOK {
			t.Errorf("doctor as admin: %s = %s %q, want ok", id, rs[id].Status, rs[id].Detail)
		}
	}
	for id, r := range run(false) {
		if r.Status == CheckSkip && r.Detail == "not checked as uid 501: run doctor as the daemon user" {
			t.Errorf("daemon as a uid in allowed_uids skipped %s", id)
		}
	}
}

// TestEachCheckFails breaks one thing per check and expects exactly that check to fail (§6.7).
func TestEachCheckFails(t *testing.T) {
	tests := []struct {
		id     string
		doctor bool
		breakf func(e *env)
		status string
	}{
		{"S2", false, func(e *env) {
			os.Rename(filepath.Join(e.root, "review"), filepath.Join(e.root, "review-real"))
			os.Symlink(filepath.Join(e.root, "review-real"), filepath.Join(e.root, "review"))
		}, CheckFail},
		{"S3", false, func(e *env) { // /dev is devfs: another device and not APFS
			old := "duplicates: " + e.root + "/duplicates"
			if !strings.Contains(e.src, old) {
				t.Fatalf("policy lacks %q", old)
			}
			e.writePolicy(strings.Replace(e.src, old, "duplicates: /dev", 1))
		}, CheckFail},
		{"S4", false, func(e *env) {
			os.WriteFile(filepath.Join(e.root, "archive", ".tidysafe-root"), []byte("11111111-1111-4111-8111-111111111111"), 0o640)
		}, CheckFail},
		{"S5", false, func(e *env) { os.Remove(filepath.Join(e.root, "archive", ProbeDir)) }, CheckFail},
		{"S6", false, func(e *env) { os.Chmod(filepath.Join(e.root, "etc"), 0o755) }, CheckFail},
		{"S7", true, func(e *env) { // index ahead of the journal
			e.start().stop()
			ix, _ := index.Open(filepath.Join(e.root, "state", "tidysafe.db"))
			seq, hash, _ := ix.Tail()
			rec, _ := journal.NewRecord(journal.Event{Event: "run_started", Actor: "daemon"}, seq+1, time.Now(), hash)
			ix.Apply(rec)
			ix.Close()
		}, CheckFail},
		{"S8", false, func(e *env) { os.Chmod(filepath.Join(e.root, "tools", "tesseract"), 0o755) }, CheckFail},
		{"S9", false, func(e *env) { os.Chmod(filepath.Join(e.root, "state", "secrets.yaml"), 0o644) }, CheckFail},
		{"S10", false, func(e *env) {
			os.WriteFile(filepath.Join(e.root, "rules", ".git", "config"), []byte("[remote \"origin\"]\n\turl = https://example.org/r.git\n"), 0o640)
		}, CheckFail},
		{"S11", false, func(e *env) { e.prober.set(func(p *fakeProber) { p.llmErr = llm.ErrUnavailable }) }, CheckWarn},
		{"S16", false, func(e *env) { e.prober.set(func(p *fakeProber) { p.egressErr = ErrEgressOpen }) }, CheckWarn},
		{"S17", false, func(e *env) { e.prober.set(func(p *fakeProber) { p.llmUserErr = ErrLLMNotIsolated }) }, CheckWarn},
		{"S12", false, func(e *env) {
			os.WriteFile(filepath.Join(e.root, "rules", RulesFile), []byte("version: 2\nrules: []\n"), 0o640)
		}, CheckFail},
	}
	for _, tc := range tests {
		t.Run(tc.id, func(t *testing.T) {
			e := newEnv(t)
			tc.breakf(e)
			rs := e.checks(tc.doctor)
			if rs[tc.id].Status != tc.status {
				t.Errorf("%s = %s (%s), want %s", tc.id, rs[tc.id].Status, rs[tc.id].Detail, tc.status)
			}
			if f := failed(rs); len(f) != 1 {
				t.Errorf("exactly %s should fail, got %v", tc.id, f)
			}
		})
	}
}

func TestCheckS13AndMore(t *testing.T) {
	e := newEnv(t)
	loaded, _ := config.Load(e.policy)
	loaded.Policy.UI.Bind = "127.0.0.1:0" // validation forbids it; the check must catch it anyway
	if rs := e.checksFor(loaded, false); rs["S13"].Status != CheckFail {
		t.Errorf("S13 = %+v", rs["S13"])
	}
	// More failure paths of individual checks.
	os.Remove(filepath.Join(e.root, "tools", "sips"))
	os.Remove(filepath.Join(e.root, "rules", RulesFile))
	os.WriteFile(filepath.Join(e.root, "state", "secrets.yaml.new"), nil, 0o600)
	rs := e.checks(false)
	if rs["S8"].Status != CheckFail || rs["S12"].Status != CheckFail {
		t.Errorf("missing tool / rules file: S8 %s, S12 %s", rs["S8"].Status, rs["S12"].Status)
	}
	// A git repository with a remote above state_dir and rules_repo (S10, second half).
	e2 := newEnv(t)
	os.MkdirAll(filepath.Join(e2.root, ".git"), 0o750)
	os.WriteFile(filepath.Join(e2.root, ".git", "config"), []byte("[remote \"origin\"]\n"), 0o640)
	if rs := e2.checks(false); rs["S10"].Status != CheckFail {
		t.Errorf("state inside a repo with a remote: S10 %+v", rs["S10"])
	}
}

func TestStartRefusedByChecks(t *testing.T) {
	e := newEnv(t)
	os.WriteFile(filepath.Join(e.root, "archive", ".tidysafe-root"), []byte("wrong"), 0o640)
	os.Chmod(filepath.Join(e.root, "tools", "git"), 0o755)
	loaded, _ := config.Load(e.policy)
	_, err := Start(Options{PolicyPath: e.policy, Loaded: loaded, Clock: e.clk, Prober: e.prober, NoSocket: true, NoHealthLoop: true})
	var ce *CheckError
	if !errors.As(err, &ce) || len(ce.Failed) != 2 || ce.Failed[0].ID != "S4" || ce.Failed[1].ID != "S8" {
		t.Fatalf("err = %v, want refusal by S4 and S8", err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "state", "audit")); err == nil {
		if entries, _ := os.ReadDir(filepath.Join(e.root, "state", "audit")); len(entries) != 0 {
			t.Error("a refused start must not write the journal")
		}
	}
}
