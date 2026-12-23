package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/secrets"
)

// testPolicy writes the example policy with secrets.file in a temp dir. Policy paths are macOS
// paths, so this runs on unix (the Mac, D28).
func testPolicy(t *testing.T) (policy, secretsFile string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("policy paths are unix paths (SPEC D7); run on the Mac")
	}
	dir := t.TempDir()
	secretsFile = filepath.Join(dir, "secrets.yaml")
	src := strings.Replace(string(configs.PolicyExample),
		"  file: /Users/tidysafe/state/secrets.yaml", "  file: "+secretsFile, 1)
	policy = filepath.Join(dir, "policy.yaml")
	if err := os.WriteFile(policy, []byte(src), 0o640); err != nil {
		t.Fatal(err)
	}
	return policy, secretsFile
}

func TestSecrets(t *testing.T) {
	policy, file := testPolicy(t)
	run := func(want int, args ...string) string {
		t.Helper()
		var out, errb bytes.Buffer
		if rc := cmdSecrets(append(args, "--policy", policy), &out, &errb); rc != want {
			t.Fatalf("%v: rc=%d: %s", args, rc, errb.String())
		}
		return strings.TrimSpace(out.String())
	}
	a, b := run(exitOK, "set", "pc-token", "DESK"), run(exitOK, "set", "pc-token", "LAPTOP")
	f, err := secrets.Load(file, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := f.PC(a); n != "DESK" {
		t.Errorf("stored token does not match %q", a)
	}
	if l := run(exitOK, "list"); strings.Count(l, "\n") != 1 || !strings.Contains(l, "Z  DESK\n") || strings.Contains(l, f.PCTokens[0].SHA256) {
		t.Errorf("list: %s", l)
	}
	run(exitOK, "remove", "pc-token", "DESK")
	run(exitError, "remove", "pc-token", "DESK")
	run(exitError, "set", "pc-token", "a b")
	if f, err = secrets.Load(file, os.Getuid()); err != nil || len(f.PCTokens) != 1 {
		t.Fatalf("%+v %v", f, err)
	}
	if n, _ := f.PC(b); n != "LAPTOP" {
		t.Error("the other PC lost its token")
	}
}

func TestSecretsUsage(t *testing.T) {
	var out, errb bytes.Buffer
	for _, args := range [][]string{nil, {"set"}, {"set", "ui-password"}, {"set", "api-token"}, {"set", "pc-token"}, {"remove", "pc-token"}, {"list", "x"}, {"set", "pc-token", "a", "extra"}} {
		if rc := cmdSecrets(args, &out, &errb); rc != exitUsage {
			t.Errorf("%v: rc=%d, want %d", args, rc, exitUsage)
		}
	}
	if rc := cmdSecrets([]string{"set", "pc-token", "a", "--policy", filepath.Join(t.TempDir(), "none.yaml")}, &out, &errb); rc != exitError {
		t.Errorf("missing policy: rc=%d", rc)
	}
}
