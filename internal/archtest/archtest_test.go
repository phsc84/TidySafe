package archtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const testModule = "example.org/m"

// testOnly stands for a test-only module of §4.5 (none is listed at present).
const testOnly = "example.org/testonly"

// writeTree creates a module in a temp dir: go.mod plus files (slash path -> content).
func writeTree(t *testing.T, gomod string, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if gomod == "" {
		gomod = "module " + testModule + "\n\ngo 1.27\n"
	}
	files["go.mod"] = gomod
	for p, c := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func src(pkg string, imports ...string) string {
	var b strings.Builder
	b.WriteString("package " + pkg + "\n\nimport (\n")
	for _, i := range imports {
		b.WriteString("\t_ \"" + i + "\"\n")
	}
	b.WriteString(")\n")
	return b.String()
}

func TestRules(t *testing.T) {
	in := testModule + "/internal/"
	const kit = "github.com/phsc84/safekit/"
	tests := []struct {
		name  string
		files map[string]string
		gomod string
		want  []string // rule ids, in sorted order; empty = clean
	}{
		{"dropped scan error", map[string]string{"internal/api/x.go": "package api\n\nfunc f(r interface{ Scan(...any) error }) {\n\tvar n int\n\tr.Scan(&n)\n\t_ = r.Scan(&n)\n}\n"}, "", []string{"scan-error", "scan-error"}},
		{"returned scan error", map[string]string{"internal/api/x.go": "package api\n\nfunc f(r interface{ Scan(...any) error }) error {\n\tvar n int\n\treturn r.Scan(&n)\n}\n"}, "", nil},
		{"worker reads past query.go", map[string]string{"internal/pipeline/x.go": "package pipeline\n\nfunc (d *Daemon) f() { d.ix.DB().QueryRow(``); d.ix.DB().Query(``) }\n",
			"internal/pipeline/query.go": "package pipeline\n\nfunc (d *Daemon) g() { d.ix.DB().QueryRow(``) }\n"}, "", []string{"worker-read", "worker-read"}},
		{"mutate allowed in executor", map[string]string{"internal/executor/e.go": src("executor", in+"fsx/mutate")}, "", nil},
		{"mutate allowed in other tests", map[string]string{"internal/api/x_test.go": src("api", in+"fsx/mutate")}, "", nil},
		{"mutate forbidden in api", map[string]string{"internal/api/u.go": src("api", in+"fsx/mutate")}, "", []string{"mutate-importer"}},
		{"mutate forbidden in cmd", map[string]string{"cmd/x/main.go": src("main", in+"fsx/mutate")}, "", []string{"mutate-importer"}},
		{"exec allowed in extract", map[string]string{"internal/extract/x.go": src("extract", "os/exec")}, "", nil},
		{"tools may run programs", map[string]string{"tools/x/main.go": src("main", "os/exec", testModule+"/tools/x/y")}, "", nil},
		{"tools and programs stay apart", map[string]string{"tools/x/main.go": src("main", in+"journal"), "internal/api/x.go": src("api", testModule+"/tools/x")}, "", []string{"tools-apart", "tools-apart"}},
		{"exec forbidden in pcsetup", map[string]string{"internal/pcsetup/x.go": src("pcsetup", "os/exec")}, "", []string{"exec-importer"}},
		{"exec forbidden in llm", map[string]string{"internal/llm/x.go": src("llm", "os/exec")}, "", []string{"exec-importer"}},
		{"http forbidden in index", map[string]string{"internal/index/x.go": src("index", "net/http")}, "", []string{"http-importer"}},
		{"httptest allowed in tests", map[string]string{"internal/index/x_test.go": src("index", "net/http/httptest")}, "", nil},
		{"smtp forbidden even in tests", map[string]string{"internal/api/x_test.go": src("api", "net/smtp")}, "", []string{"no-mail"}},
		{"cgo forbidden", map[string]string{"internal/fsx/c.go": "package fsx\n\nimport \"C\"\n"}, "", []string{"no-cgo"}},
		{"api must not import executor", map[string]string{"internal/api/u.go": src("api", in+"executor")}, "", []string{"api-control-executor"}},
		{"control must not import executor", map[string]string{"internal/control/c.go": src("control", in+"executor")}, "", []string{"api-control-executor"}},
		{"ingest allowed imports", map[string]string{"internal/ingest/i.go": src("ingest", in+"config", in+"fsx", in+"fsx/mutate", in+"control", in+"clock", "os")}, "", nil},
		{"ingest must not import journal", map[string]string{"internal/ingest/i.go": src("ingest", in+"journal")}, "", []string{"ingest-imports"}},
		{"ingest must not import extract", map[string]string{"internal/ingest/i.go": src("ingest", in+"extract")}, "", []string{"ingest-imports"}},
		{"ingest must not dial", map[string]string{"internal/ingest/i.go": src("ingest", "net")}, "", []string{"ingest-network"}},
		{"pure must not use os", map[string]string{"internal/naming/n.go": src("naming", "os")}, "", []string{"pure-imports"}},
		{"pure must not use filepath", map[string]string{"internal/rules/r.go": src("rules", "path/filepath")}, "", []string{"pure-imports"}},
		{"pure must not use clock pkg", map[string]string{"internal/dates/d.go": src("dates", in+"clock")}, "", []string{"pure-imports"}},
		{"pure may use path and time types", map[string]string{"internal/decide/d.go": "package decide\n\nimport (\n\t\"path\"\n\t\"time\"\n)\n\nvar _ = path.Join\nvar _ time.Time\n"}, "", nil},
		{"pure must not call time.Now", map[string]string{"internal/grounding/g.go": "package grounding\n\nimport \"time\"\n\nfunc f() time.Time { return time.Now() }\n"}, "", []string{"pure-clock"}},
		{"pure time alias still caught", map[string]string{"internal/dates/g.go": "package dates\n\nimport tm \"time\"\n\nvar _ = tm.Since\n"}, "", []string{"pure-clock"}},
		{"pure tests may use os and time.Now", map[string]string{"internal/rules/r_test.go": "package rules\n\nimport (\n\t\"os\"\n\t\"time\"\n)\n\nvar _ = os.Getenv\nvar _ = time.Now\n"}, "", nil},
		{"api may serve http", map[string]string{"internal/api/s.go": "package api\n\nimport \"net/http\"\n\nvar _ = http.ListenAndServe\nvar _ http.Handler\n"}, "", nil},
		{"api must not be an http client", map[string]string{"internal/api/s.go": "package api\n\nimport \"net/http\"\n\nvar _ = http.Get\n"}, "", []string{"http-client"}},
		{"llm may be an http client", map[string]string{"internal/llm/c.go": "package llm\n\nimport \"net/http\"\n\nvar _ = http.DefaultClient\n"}, "", nil},
		{"test-only module in prod", map[string]string{"internal/extract/x.go": src("extract", testOnly)}, "", []string{"test-only-module"}},
		{"test-only module in testutil", map[string]string{"internal/testutil/docgen/g.go": src("docgen", testOnly)}, "", nil},
		{"module not allowed", map[string]string{}, "module " + testModule + "\n\ngo 1.27\n\nrequire (\n\tgithub.com/evil/thing v1.0.0\n\tgolang.org/x/sys v0.1.0\n\tgithub.com/some/indirect v1.0.0 // indirect\n)\n", []string{"module-not-allowed"}},
		{"single-line require", map[string]string{}, "module " + testModule + "\n\ngo 1.27\n\nrequire github.com/evil/thing v1.0.0\n", []string{"module-not-allowed"}},
		{"hidden and bin dirs skipped", map[string]string{".git/x.go": src("x", "net/smtp"), "bin/x.go": src("x", "net/smtp")}, "", nil},
		{"pc app allowed imports", map[string]string{"internal/pcapp/a.go": src("pcapp", in+"clock", in+"version", "golang.org/x/crypto/ssh", "net/http"),
			"internal/pcapp/win/w.go": src("win", in+"pcapp", "golang.org/x/sys/windows/registry", testModule+"/deploy/pc/icons"),
			"internal/pcsetup/s.go":   src("pcsetup", in+"pcapp", "golang.org/x/crypto/ssh/knownhosts"),
			"cmd/tidysafe-pc/main.go": src("main", in+"pcapp/win", in+"pcsetup")}, "", nil},
		{"pc app must not import daemon packages", map[string]string{"internal/pcapp/a.go": src("pcapp", in+"journal"), "cmd/tidysafe-pc/m.go": src("main", in+"config")}, "", []string{"pc-imports", "pc-imports"}},
		{"pc app must not import sqlite or other modules", map[string]string{"internal/pcsetup/s.go": src("pcsetup", "modernc.org/sqlite", "golang.org/x/text/unicode/norm", testModule+"/configs")}, "", []string{"pc-imports", "pc-imports", "pc-imports"}},
		{"daemon must not import the pc app or ssh", map[string]string{"internal/api/u.go": src("api", in+"pcapp"), "internal/secrets/s.go": src("secrets", "golang.org/x/crypto/ssh"), "cmd/tidysafe/m.go": src("main", in+"pcsetup")}, "", []string{"daemon-imports-pc", "daemon-imports-pc", "daemon-imports-pc"}},
		{"pcapp may be an http client", map[string]string{"internal/pcapp/c.go": "package pcapp\n\nimport \"net/http\"\n\nvar _ = http.Client{}\n"}, "", nil},
		{"pcapp must not run programs", map[string]string{"internal/pcapp/x.go": src("pcapp", "os/exec"), "internal/pcapp/win/tray_windows.go": src("win", "os/exec")}, "", []string{"exec-importer", "exec-importer"}},
		{"windows of the pc app", map[string]string{"internal/pcgui/g.go": src("pcgui", in+"pcsetup", in+"pcgui/view", kit+"widget", kit+"win32"),
			"internal/pcgui/g_test.go": src("pcgui", kit+"guitest")}, "", nil},
		{"the flows know no window, the pages no flow", map[string]string{"internal/pcsetup/s.go": src("pcsetup", in+"pcgui"), "internal/pcgui/view/v.go": src("view", in+"pcsetup")},
			"", []string{"pc-layers", "pc-layers"}},
		{"only the windows use the toolkit", map[string]string{"internal/api/a.go": src("api", kit+"win32"), "internal/pcgui/view/v.go": src("view", kit+"widget"), "internal/pcgui/g.go": src("pcgui", kit+"guitest")},
			"", []string{"toolkit", "pc-imports", "toolkit", "toolkit"}},
		{"the pc app runs no program and opens no port", map[string]string{"internal/pcapp/win/launch_windows.go": src("win", "os/exec"),
			"internal/pcapp/p.go": "package pcapp\n\nimport \"net\"\n\nvar _ = net.Listen\nvar _ net.ListenConfig\nvar _ = net.Dial\n"}, "", []string{"pc-listen", "pc-listen", "exec-importer"}},
		{"no templates on the Mac", map[string]string{"internal/api/p.go": src("api", "html/template")}, "", []string{"no-templates"}},
		{"no ssh session in the pc app", map[string]string{"internal/pcapp/t.go": "package pcapp\n\nimport \"golang.org/x/crypto/ssh\"\n\nfunc f(c *ssh.Client) { c.NewSession() }\n",
			"internal/pcsetup/t.go": "package pcsetup\n\nimport \"golang.org/x/crypto/ssh\"\n\nfunc f(c ssh.Conn) { c.OpenChannel(\"session\", nil) }\n"}, "", []string{"pc-ssh-session", "pc-ssh-session"}},
		{"only the admin login opens sessions", map[string]string{"internal/pcsetup/mac.go": "package pcsetup\n\nimport \"golang.org/x/crypto/ssh\"\n\nfunc f(c *ssh.Client) { c.NewSession() }\n",
			"internal/pcapp/mac.go": "package pcapp\n\nimport \"golang.org/x/crypto/ssh\"\n\nfunc f(c *ssh.Client) { c.NewSession() }\n"}, "", []string{"pc-ssh-session"}}}
	// §4.5 lists no test-only module at present; register one for these cases.
	AllowedModules[testOnly], testOnlyModules[testOnly] = true, true
	t.Cleanup(func() { delete(AllowedModules, testOnly); delete(testOnlyModules, testOnly) })
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := writeTree(t, tc.gomod, tc.files)
			vs, err := Check(root)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, v := range vs {
				got = append(got, v.Rule)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("rules = %v, want %v\n%v", got, tc.want, vs)
			}
		})
	}
}

func TestCheckErrors(t *testing.T) {
	if _, err := Check(t.TempDir()); err == nil {
		t.Error("missing go.mod: expected error")
	}
	root := writeTree(t, "go 1.27\n", map[string]string{})
	if _, err := Check(root); err == nil {
		t.Error("go.mod without module line: expected error")
	}
	root = writeTree(t, "", map[string]string{"internal/x/x.go": "package x\n\nfunc {"})
	if _, err := Check(root); err == nil {
		t.Error("syntax error: expected error")
	}
}

// TestRepository applies the rules to this repository.
func TestRepository(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller information")
	}
	root := filepath.Join(filepath.Dir(file), "..", "..")
	vs, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		t.Error(v)
	}
}

// TestAllowedModulesInUse: §4.5 permits no module that go.mod does not require.
func TestAllowedModulesInUse(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	_, direct, err := readGoMod(filepath.Join(filepath.Dir(file), "..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	used := set(direct...)
	for m := range AllowedModules {
		if !used[m] {
			t.Errorf("%s is permitted (§4.5) but not in go.mod", m)
		}
	}
}

// TestPackagesOfSpec: the table of §4.2 names every package below internal, and no other.
func TestPackagesOfSpec(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..")
	spec, err := os.ReadFile(filepath.Join(root, "docs", "SPEC-core.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, table, _ := strings.Cut(string(spec), "**Package responsibilities**")
	table, _, _ = strings.Cut(table, "\n### ")
	named := map[string]bool{}
	for line := range strings.Lines(table) {
		if cell, ok := strings.CutPrefix(line, "| `"); ok {
			name, _, _ := strings.Cut(cell, "`")
			named[name] = true
			if fi, err := os.Stat(filepath.Join(root, "internal", filepath.FromSlash(name))); err != nil || !fi.IsDir() {
				t.Errorf("§4.2 names internal/%s, which does not exist", name)
			}
		}
	}
	dirs, err := os.ReadDir(filepath.Join(root, "internal"))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		if d.IsDir() && !named[d.Name()] {
			t.Errorf("internal/%s is missing in §4.2", d.Name())
		}
	}
}

// TestLibcMatchesSQLite: modernc.org/sqlite works only with the libc version of its own go.mod (§4.5).
func TestLibcMatchesSQLite(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..")
	list := func(format, module string) string {
		cmd := exec.Command("go", "list", "-m", "-f", format, module)
		cmd.Dir = root
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list -m %s: %v", module, err)
		}
		return strings.TrimSpace(string(out))
	}
	gomod, err := os.ReadFile(list("{{.GoMod}}", "modernc.org/sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	want := ""
	for line := range strings.Lines(string(gomod)) {
		f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "require "))
		if len(f) >= 2 && f[0] == "modernc.org/libc" {
			want = f[1]
		}
	}
	if got := list("{{.Version}}", "modernc.org/libc"); want == "" || got != want {
		t.Errorf("modernc.org/libc is %s, modernc.org/sqlite needs exactly %q: go get modernc.org/libc@%s", got, want, want)
	}
}

// TestPCBinaryDeps: the PC binary links no SQLite and no daemon package (§5.1, I17).
func TestPCBinaryDeps(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..")
	cmd := exec.Command("go", "list", "-deps", "./cmd/tidysafe-pc")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	const mod = "github.com/phsc84/tidysafe/"
	allowed := []string{mod + "cmd/tidysafe-pc", mod + "internal/pcapp", mod + "internal/pcsetup", mod + "internal/pcgui", mod + "internal/clock", mod + "internal/version", mod + "internal/wire", mod + "deploy/pc/icons"}
	for _, p := range strings.Fields(string(out)) {
		switch {
		case strings.HasPrefix(p, "modernc.org/"):
			t.Errorf("the PC binary links %s", p)
		case strings.HasPrefix(p, mod) && !hasAnyPrefix(p, allowed):
			t.Errorf("the PC binary links the daemon package %s", p)
		}
	}
}
