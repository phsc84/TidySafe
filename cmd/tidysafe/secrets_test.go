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

func stdinWith(t *testing.T, s string) *os.File {
	t.Helper()
	p := filepath.Join(t.TempDir(), "stdin")
	os.WriteFile(p, []byte(s), 0o600)
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestSecretsSet(t *testing.T) {
	policy, file := testPolicy(t)
	var out, errb bytes.Buffer
	if rc := cmdSecrets([]string{"set", "ui-password", "--policy", policy}, stdinWith(t, "correct horse battery\n"), &out, &errb); rc != exitOK {
		t.Fatalf("ui-password rc=%d: %s", rc, errb.String())
	}
	out.Reset()
	if rc := cmdSecrets([]string{"set", "api-token", "--policy", policy}, stdinWith(t, ""), &out, &errb); rc != exitOK {
		t.Fatalf("api-token rc=%d: %s", rc, errb.String())
	}
	token := strings.TrimSpace(out.String())
	f, err := secrets.Load(file, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	if !f.PasswordOK([]byte("correct horse battery")) || !f.TokenOK(token) || f.Check(true) != nil {
		t.Errorf("stored secrets do not match (token %q)", token)
	}
	// Weak password: error, nothing changed.
	if rc := cmdSecrets([]string{"set", "ui-password", "--policy", policy}, stdinWith(t, "short\n"), &out, &errb); rc != exitError {
		t.Errorf("weak password rc=%d", rc)
	}
}

func TestSecretsUsage(t *testing.T) {
	var out, errb bytes.Buffer
	for _, args := range [][]string{nil, {"set"}, {"get", "ui-password"}, {"set", "other"}, {"set", "api-token", "extra"}} {
		if rc := cmdSecrets(args, os.Stdin, &out, &errb); rc != exitUsage {
			t.Errorf("%v: rc=%d, want %d", args, rc, exitUsage)
		}
	}
	if rc := cmdSecrets([]string{"set", "api-token", "--policy", filepath.Join(t.TempDir(), "none.yaml")}, os.Stdin, &out, &errb); rc != exitError {
		t.Errorf("missing policy: rc=%d", rc)
	}
}
