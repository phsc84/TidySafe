package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/tools/quality/measure"
)

// project writes a small module with one package.
func project(t *testing.T, code, test string) *repo {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{"go.mod": "module ex.org/m\n\ngo 1.27\n", "a/a.go": code, "a/a_test.go": test} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &repo{root: root, module: "ex.org/m", project: measure.Project{Critical: []string{"a"}}}
}

// From the source of a package to its result: which mutants a test notices,
// which it does not, and which no test reaches. These mutants only compute.
func TestMutants(t *testing.T) {
	r := project(t, `package a

type flag bool

func Max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func Loop(n int) (sum int) {
	for i := 0; i < n; i++ {
		sum += i
	}
	return sum
}

func Unused(n int) flag {
	return n < 3
}
`, `package a

import "testing"

func Test(t *testing.T) {
	if Max(1, 2) != 2 || Max(2, 1) != 2 || Loop(4) != 6 {
		t.Fatal("wrong")
	}
}
`)
	dir := t.TempDir()
	env := []string{"GOOS=" + runtime.GOOS, "GOARCH=" + runtime.GOARCH, "CGO_ENABLED=0"}
	p, err := r.build("a", env, dir, 60)
	if err != nil {
		t.Fatal(err)
	}
	m := trial{program: filepath.Join(dir, testBinary)}.all(p, 2)
	if m.Error != "" {
		t.Fatal(m.Error)
	}
	// a >= b gives the same result: no test can notice it.
	// n < 3 with <= does not compile here, as a flag is no bool.
	want := []string{"a.go:20 Unused: not (n < 3) (no test gets there)", "a.go:6 Max: a > b with >="}
	if m.Tried != 6 || m.Killed != 4 || !slices.Equal(m.Survived, want) {
		t.Errorf("got %+v", m)
	}
	if sum, err := sourceHash(filepath.Join(r.root, "a")); err != nil || sum != m.Source {
		t.Errorf("source %q, %v; the result says %q", sum, err, m.Source)
	}
}

func TestMutantsNeedPassingTests(t *testing.T) {
	r := project(t, "package a\n\nfunc F(a int) bool { return a > 1 }\n",
		"package a\n\nimport \"testing\"\n\nfunc TestBad(t *testing.T) { t.Error(F(1)) }\n")
	dir := t.TempDir()
	p, err := r.build("a", nil, dir, 60)
	if err != nil {
		t.Fatal(err)
	}
	if m := (trial{program: filepath.Join(dir, testBinary)}).all(p, 1); !strings.Contains(m.Error, "--- FAIL: TestBad") {
		t.Errorf("got %+v", m)
	}
}

// On a PC mutants must not run, whatever the environment claims.
func TestNoSandboxHere(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	if runtime.GOOS == "darwin" {
		t.Skip("depends on the sandbox the test itself runs in")
	}
	if sandboxed() == nil {
		t.Error("mutants would run on this computer")
	}
	if err := run([]string{"-dir", t.TempDir()}); err == nil || !strings.Contains(err.Error(), "sandbox") {
		t.Errorf("run: %v", err)
	}
}

func TestSourceHashIgnoresLineEndings(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(a, "x.go"), []byte("package x\n"), 0o600)   //nolint:errcheck
	os.WriteFile(filepath.Join(b, "x.go"), []byte("package x\r\n"), 0o600) //nolint:errcheck
	x, err1 := sourceHash(a)
	y, err2 := sourceHash(b)
	if x != y || err1 != nil || err2 != nil {
		t.Errorf("%s %v, %s %v", x, err1, y, err2)
	}
	if _, err := sourceHash(t.TempDir()); err == nil {
		t.Error("a folder without Go files has a hash")
	}
}
