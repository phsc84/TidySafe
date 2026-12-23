package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

func runCLI(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	rc := run(args, &out, &errb)
	return rc, out.String(), errb.String()
}

const fid = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestUsageErrors(t *testing.T) {
	tests := []struct {
		args []string
		want string // substring of stderr; exit code is always 2 (§17.3 usage)
	}{
		{[]string{"run"}, "usage: tidysafe run --once"},
		{[]string{"run", "--twice"}, "usage: tidysafe run"},
		{[]string{"undo", "1", "--policy", "/p.yaml"}, "usage: tidysafe undo"},
		{[]string{"undo"}, "usage: tidysafe undo"},
		{[]string{"undo", "0"}, "one seq or file_id"},
		{[]string{"undo", "1", "2"}, "usage: tidysafe undo"},
		{[]string{"retry"}, "usage: tidysafe retry"},
		{[]string{"retry", "1045"}, "one file_id"},
		{[]string{"retry", fid, "x"}, "usage: tidysafe retry"},
		{[]string{"index-archive", "x"}, "usage: tidysafe index-archive"},
		{[]string{"index-archive", "--limit", "-1"}, "must not be negative"},
		{[]string{"eval"}, "--testset is required"},
		{[]string{"eval", "--testset", "/x", "--thinking", "maybe"}, "on or off"},
		{[]string{"ingest", "x"}, "usage: tidysafe ingest"},
		{[]string{"rules"}, "usage: tidysafe rules check"},
		{[]string{"policy"}, "usage: tidysafe policy"},
		{[]string{"policy", "value"}, "usage: tidysafe policy"},
		{[]string{"policy", "get", "x"}, "usage: tidysafe policy"},
		{[]string{"policy", "edit"}, "usage: tidysafe policy"},
		{[]string{"internal-exec"}, "usage: tidysafe internal-exec"},
		{[]string{"explode"}, `unknown command "explode"`},
		{[]string{}, "usage: tidysafe COMMAND"},
		{[]string{"status", "extra"}, "usage: tidysafe status"},
		{[]string{"stop", "--now"}, "usage: tidysafe stop"},
	}
	for _, tc := range tests {
		rc, _, stderr := runCLI(tc.args...)
		if rc != exitUsage || !strings.Contains(stderr, tc.want) {
			t.Errorf("%v: exit %d, stderr %q; want exit 2 and %q", tc.args, rc, stderr, tc.want)
		}
	}
	if rc, out, _ := runCLI("help"); rc != exitOK || !strings.Contains(out, "reindex") {
		t.Errorf("help: %d %q", rc, out)
	}
}

func TestExitFor(t *testing.T) {
	tests := map[string]struct {
		err  error
		want int
	}{
		"nil":             {nil, exitOK},
		"unreachable":     {fmt.Errorf("%w: dial", control.ErrUnreachable), exitUnreachable},
		"forbidden":       {control.Errorf(control.CodeForbidden, ""), exitForbidden},
		"halted":          {control.Errorf(control.CodeHalted, ""), exitRefused},
		"kill switch":     {control.Errorf(control.CodeKillSwitch, ""), exitRefused},
		"conflict":        {control.Errorf(control.CodeConflict, ""), exitRefused},
		"bad request":     {control.Errorf(control.CodeBadRequest, ""), exitUsage},
		"not implemented": {control.Errorf(control.CodeNotImplemented, ""), exitUsage},
		"timeout":         {control.Errorf(control.CodeTimeout, ""), exitError},
		"other":           {errors.New("x"), exitError},
	}
	for name, tc := range tests {
		if got := exitFor(tc.err); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}

// cliPolicy writes a policy whose kill switch and socket live in temp dirs (unix paths).
func cliPolicy(t *testing.T) (policy, kill, sock string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("policy paths are unix paths (SPEC D7); run on the Mac")
	}
	dir := t.TempDir()
	sockDir, err := os.MkdirTemp("/tmp", "tscli") // sun_path is limited to 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockDir) })
	kill, sock = filepath.Join(dir, "STOP"), filepath.Join(sockDir, "c.sock")
	src := string(configs.PolicyExample)
	for old, new := range map[string]string{
		"kill_switch_file: /usr/local/etc/tidysafe/STOP": "kill_switch_file: " + kill,
		"socket: /usr/local/var/tidysafe/control.sock":   "socket: " + sock,
		fmt.Sprintf("allowed_uids: [%d]", 501):           fmt.Sprintf("allowed_uids: [%d]", os.Getuid()),
	} {
		src = strings.Replace(src, old, new, 1)
	}
	policy = filepath.Join(dir, "policy.yaml")
	if err := os.WriteFile(policy, []byte(src), 0o640); err != nil {
		t.Fatal(err)
	}
	return policy, kill, sock
}

func TestStopResumeWithoutDaemon(t *testing.T) {
	policy, kill, _ := cliPolicy(t)
	clk := clock.NewFake(time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC))
	var out, errb bytes.Buffer
	if rc := cmdStop([]string{"--policy", policy}, &out, &errb, clk); rc != exitOK {
		t.Fatalf("stop: %d %s", rc, errb.String())
	}
	fi, err := os.Stat(kill)
	if err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("kill switch: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(kill); !strings.HasPrefix(string(b), "stopped 2026-12-08T09:00:00Z by uid:") {
		t.Errorf("content %q", b)
	}
	if rc := cmdStop([]string{"--policy", policy}, &out, &errb, clk); rc != exitOK || !strings.Contains(out.String(), "already set") {
		t.Errorf("second stop: %d %q", rc, out.String())
	}
	rc, stdout, stderr := runCLI("resume", "--policy", policy)
	if rc != exitUnreachable || !strings.Contains(stdout, "kill switch removed") || !strings.Contains(stderr, "not reachable") {
		t.Errorf("resume without daemon: %d %q %q", rc, stdout, stderr)
	}
	if _, err := os.Stat(kill); !errors.Is(err, os.ErrNotExist) {
		t.Error("resume did not remove the kill switch")
	}
	if rc, _, _ := runCLI("status", "--policy", policy); rc != exitUnreachable {
		t.Errorf("status without daemon: %d, want 3", rc)
	}
}

// fakeDaemon answers on the policy's socket with canned results (darwin: peer credentials).
func fakeDaemon(t *testing.T, sock string, allowed int, h control.Handler) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("peer credentials need macOS")
	}
	srv, err := control.Listen(sock, []int{allowed}, h)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	t.Cleanup(func() { srv.Close() })
}

func TestSocketCommands(t *testing.T) {
	policy, _, sock := cliPolicy(t)
	fakeDaemon(t, sock, os.Getuid(), func(_ context.Context, c control.Command) (any, error) {
		switch c.Name {
		case "status":
			return pipeline.StatusResult{Mode: "supervised", Halted: &pipeline.HaltState{Reason: "circuit_breaker", Since: "2026-12-08T08:00:00.000Z"},
				Counts: map[string]int{"review": 2}, Attention: []pipeline.AttentionItem{{Kind: "halted", Severity: "critical", Since: "x"}},
				LastSeq: 42, Fingerprint: strings.Repeat("f", 64), IndexOK: true}, nil
		case "resume":
			return nil, control.Errorf(control.CodeConflict, "journal and index disagree; run tidysafe reindex first")
		case "reindex":
			return map[string]any{"last_seq": 42}, nil
		case "run_once":
			if a := c.Args.(*control.RunOnceArgs); a.DryRun {
				return pipeline.RunResult{}, nil // nothing to do
			}
			return pipeline.RunResult{RunID: "01RUN", Counts: pipeline.RunCounts{Filed: 2, Review: 1}}, nil
		}
		return nil, control.Errorf(control.CodeNotImplemented, "")
	})
	rc, out, _ := runCLI("status", "--policy", policy)
	for _, want := range []string{"HALTED since 2026-12-08T08:00:00.000Z (circuit_breaker)", "mode:         supervised", "files:        review 2", "critical halted", "seq 42"} {
		if !strings.Contains(out, want) {
			t.Errorf("status output lacks %q:\n%s", want, out)
		}
	}
	if rc != exitOK {
		t.Errorf("status exit %d", rc)
	}
	if rc, out, _ := runCLI("status", "--json", "--policy", policy); rc != exitOK || !strings.Contains(out, `"mode":"supervised"`) {
		t.Errorf("status --json: %d %s", rc, out)
	}
	if rc, _, stderr := runCLI("resume", "--policy", policy); rc != exitRefused || !strings.Contains(stderr, "reindex first") {
		t.Errorf("resume refused: %d %q, want 6", rc, stderr)
	}
	if rc, out, _ := runCLI("reindex", "--policy", policy); rc != exitOK || !strings.Contains(out, "up to seq 42") {
		t.Errorf("reindex: %d %q", rc, out)
	}
	if rc, out, _ := runCLI("run", "--once", "--policy", policy); rc != exitOK || !strings.Contains(out, "filed 2, review 1") {
		t.Errorf("run --once: %d %q", rc, out)
	}
	if rc, out, _ := runCLI("run", "--once", "--dry-run", "--policy", policy); rc != exitOK || !strings.Contains(out, "nothing to do") {
		t.Errorf("run --once --dry-run: %d %q", rc, out)
	}
}

// index-archive asks for slices until the archive is done, and adds them up.
func TestIndexArchiveCommand(t *testing.T) {
	policy, _, sock := cliPolicy(t)
	var calls []control.IndexArchiveArgs
	timedOut := false
	fakeDaemon(t, sock, os.Getuid(), func(_ context.Context, c control.Command) (any, error) {
		a := *c.Args.(*control.IndexArchiveArgs)
		calls = append(calls, a)
		switch {
		case a.After == "":
			return pipeline.IndexArchiveResult{Hashed: 2, Added: 2, Imported: 1, Skipped: 1, Moved: 2, Removed: 1, Next: "m.pdf"}, nil
		case !timedOut:
			timedOut = true
			return nil, control.Errorf(control.CodeTimeout, "")
		case a.Limit == 1:
			return pipeline.IndexArchiveResult{Hashed: 1, Added: 1, Next: "n.pdf"}, nil
		}
		return pipeline.IndexArchiveResult{Hashed: 3, Added: 3, DuplicatesFound: 1, Imported: 1, Rekeyed: 4}, nil
	})
	rc, out, stderr := runCLI("index-archive", "--rekey", "--policy", policy)
	if rc != exitOK || !strings.Contains(out, "5 files hashed, 5 added to the index (1 of them copies), 2 imported as references, 1 skipped, 0 errors") ||
		!strings.Contains(out, "2 files moved or renamed, 1 deleted or replaced") ||
		!strings.Contains(out, "4 files changed") || len(calls) != 3 || calls[2].After != "m.pdf" || !calls[2].Rekey {
		t.Errorf("index-archive: %d %q %q %+v", rc, out, stderr, calls)
	}
	if rc, out, _ := runCLI("index-archive", "--limit", "3", "--policy", policy); rc != exitOK || !strings.Contains(out, "3 files hashed") ||
		!strings.Contains(out, "stopped at --limit") {
		t.Errorf("--limit: %d %q", rc, out)
	}
}

func TestSocketForbidden(t *testing.T) {
	policy, _, sock := cliPolicy(t)
	fakeDaemon(t, sock, os.Getuid()+1, func(context.Context, control.Command) (any, error) { return nil, nil })
	if rc, _, _ := runCLI("status", "--policy", policy); rc != exitForbidden {
		t.Errorf("status as a uid not allowed: exit %d, want 4", rc)
	}
}

func TestFlagAfterArgument(t *testing.T) {
	if _, _, stderr := runCLI("undo", "1045", "--policy", "/p.yaml"); !strings.Contains(stderr, "usage: tidysafe undo") {
		t.Errorf("flag after the argument: %q", stderr)
	}
}

func TestRulesCheck(t *testing.T) {
	dir := t.TempDir()
	policy := filepath.Join(dir, "policy.yaml")
	os.WriteFile(policy, configs.PolicyExample, 0o640)
	good := filepath.Join(dir, "rules.yaml")
	os.WriteFile(good, configs.RulesExample, 0o640)
	rc, out, stderr := runCLI("rules", "check", "--policy", policy, good)
	if rc != exitOK || !strings.Contains(out, "OK:") || !strings.Contains(out, "rules (") {
		t.Errorf("valid rules: %d %q %q", rc, out, stderr)
	}
	bad := filepath.Join(dir, "bad.yaml")
	os.WriteFile(bad, []byte(strings.Replace(string(configs.RulesExample), "category: rechnung", "category: nope", 1)), 0o640)
	rc, _, stderr = runCLI("rules", "check", "--policy", policy, bad)
	if rc != exitError || !strings.Contains(stderr, `"nope" is not a category`) {
		t.Errorf("invalid rules: %d %q", rc, stderr)
	}
	if rc, _, _ := runCLI("rules", "check", "--policy", policy, filepath.Join(dir, "missing.yaml")); rc != exitError {
		t.Errorf("missing file: exit %d", rc)
	}
}

func TestIngestCommand(t *testing.T) {
	if rc, _, stderr := runCLI("ingest", "--policy", filepath.Join(t.TempDir(), "missing.yaml")); rc != exitError || stderr == "" {
		t.Errorf("missing policy: %d %q", rc, stderr)
	}
	if runtime.GOOS != "darwin" {
		return // signals and policy paths need the Mac (SPEC D7)
	}
	policy, _, _ := installation(t, "127.0.0.1:8484") // ingest is disabled there: the agent waits
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	done := make(chan int, 1)
	go func() { done <- cmdIngest([]string{"--policy", policy}, w); w.Close() }()
	log := bufio.NewScanner(r)
	for log.Scan() && !strings.Contains(log.Text(), "ingest is disabled") {
	}
	if self, err := os.FindProcess(os.Getpid()); err != nil || self.Signal(syscall.SIGTERM) != nil {
		t.Fatal("SIGTERM not sent")
	}
	select {
	case rc := <-done:
		if rc != exitOK {
			t.Errorf("SIGTERM: exit %d", rc)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the agent does not stop")
	}
}

// Doctor's last line: a refused status is no error for the daemon user (C88).
func TestDoctorDaemonLine(t *testing.T) {
	forbidden := fmt.Errorf("call: %w", control.Errorf(control.CodeForbidden, "uid 450 is not in control.allowed_uids"))
	if got := daemonLine(forbidden, 450); got != "daemon: status only for the admin user (uid 450 may not ask)" {
		t.Errorf("forbidden: %q", got)
	}
	if got := daemonLine(control.ErrUnreachable, 501); !strings.HasPrefix(got, "daemon: not running") {
		t.Errorf("unreachable: %q", got)
	}
}
