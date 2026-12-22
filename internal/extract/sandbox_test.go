package extract

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// A tool taken over by a malicious file reaches nothing but its work folder (§9.1, C124). Every case
// also runs without the sandbox, so a refusal is the sandbox's and not a mistake in the test.
func TestSandbox(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("sandbox-exec is part of macOS (SPEC D7); run on the Mac")
	}
	r, ctx := testRunner(t), context.Background()
	work, outside := t.TempDir(), t.TempDir()
	for _, p := range []string{filepath.Join(work, "in.txt"), filepath.Join(outside, "secrets.yaml")} {
		if err := os.WriteFile(p, []byte("content"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	for _, c := range []struct {
		name    string
		allowed bool
		argv    []string
	}{
		{"read the work folder", true, []string{"/bin/cat", "in.txt"}},
		{"write the work folder", true, []string{"/bin/cp", "in.txt", "out.txt"}},
		{"read elsewhere", false, []string{"/bin/cat", filepath.Join(outside, "secrets.yaml")}},
		{"list elsewhere", false, []string{"/bin/ls", outside}},
		{"write elsewhere", false, []string{"/bin/cp", "in.txt", filepath.Join(outside, "new.txt")}},
		{"delete elsewhere", false, []string{"/bin/rm", filepath.Join(outside, "secrets.yaml")}},
		{"start a program", false, []string{"/usr/bin/env", "/bin/echo"}},
		{"network", false, []string{"/usr/bin/nc", "-z", "-G", "2", "127.0.0.1", port}},
	} {
		res, err := r.RunSandboxed(ctx, work, c.argv[0], c.argv[1:]...)
		if err != nil || (res.ExitCode == 0) != c.allowed {
			t.Errorf("%s: exit %d, %v, stderr %q", c.name, res.ExitCode, err, res.Stderr)
		}
		if res, err := r.Run(ctx, work, c.argv[0], c.argv[1:]...); err != nil || res.ExitCode != 0 {
			t.Errorf("%s without the sandbox: exit %d, %v, stderr %q", c.name, res.ExitCode, err, res.Stderr)
		}
	}
}

// The tools give the same result with and without the sandbox.
func TestSandboxSameText(t *testing.T) {
	x := requireTools(t)
	dir := workDir(t, "src.pdf", docgen.TextPDF(invoice))
	for _, argv := range [][]string{{x.Opts.Tools.Pdfinfo, "src.pdf"}, {x.Opts.Tools.Pdftotext, "-enc", "UTF-8", "-layout", "src.pdf", "-"}} {
		with, err1 := x.Runner.RunSandboxed(context.Background(), dir, argv[0], argv[1:]...)
		without, err2 := x.Runner.Run(context.Background(), dir, argv[0], argv[1:]...)
		if err1 != nil || err2 != nil || len(with.Stdout) == 0 || string(with.Stdout) != string(without.Stdout) {
			t.Errorf("%s: %q, without %q (%v, %v)", argv[0], with.Stdout, without.Stdout, err1, err2)
		}
	}
}
