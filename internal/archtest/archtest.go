// Package archtest enforces the dependency rules of SPEC §5.1, the allowed modules of §4.5 and
// "no cgo" (§4.4) by parsing the source tree with go/parser.
//
// It needs the source tree, so it runs on the PC (scripts\check.ps1) and is not part of the
// test binaries that scripts\mac-test.ps1 runs on the Mac (SPEC §23.6, D28).
package archtest

import (
	"bufio"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Violation is one broken rule in one file.
type Violation struct {
	File   string // slash path relative to the module root
	Rule   string // short rule id, e.g. "mutate-importer"
	Detail string
}

func (v Violation) String() string { return v.File + ": " + v.Rule + ": " + v.Detail }

// AllowedModules are the direct dependencies permitted by SPEC §4.5. Indirect requirements
// (pulled in by these modules) are not listed in go.mod as direct and are not checked.
var AllowedModules = map[string]bool{
	"golang.org/x/sys":         true,
	"golang.org/x/text":        true,
	"golang.org/x/crypto":      true,
	"go.yaml.in/yaml/v3":       true,
	"modernc.org/sqlite":       true,
	"github.com/oklog/ulid/v2": true,
}

// testOnlyModules may be imported from _test.go files and internal/testutil only. §4.5 lists
// none at present (docgen writes its own PDFs, C27); the rule stays for future ones.
var testOnlyModules = map[string]bool{}

// Package sets of SPEC §5.1, as paths below internal/.
var (
	mutateImporters = set("executor", "rulesrepo", "journal", "ingest")
	execImporters   = set("extract", "rulesrepo")
	httpPackages    = set("llm", "api", "pcapp") // api serves HTTP; llm and the PC app's pcapp are clients
	httpClients     = set("llm", "pcapp")
	pureInternal    = set("rules", "dates", "grounding", "decide", "naming", "version", "wire", "pcgui/view")
	ingestInternal  = set("config", "fsx", "fsx/mutate", "control", "clock")
	noExecutor      = set("api", "control")
)

// PC side (§5.1, I17): cmd/tidysafe-pc, pcapp (with pcapp/win), pcsetup and pcgui import only the
// standard library, x/sys/windows, x/crypto/ssh (+ knownhosts), clock, version, wire, each other and the
// embedded icons.
var (
	pcPackages = set("pcapp", "pcapp/win", "pcsetup", "pcgui", "pcgui/win32", "pcgui/widget", "pcgui/guitest", "pcgui/view")
	pcInternal = set("clock", "version", "wire", "pcapp", "pcapp/win", "pcsetup", "pcgui", "pcgui/win32", "pcgui/widget", "pcgui/view")
	// What the window toolkit and the flows may import of internal/: the flows know no window (C136).
	pcLayers = map[string]map[string]bool{
		"pcgui/win32":  set(),
		"pcgui/widget": set("pcgui/win32"),
		"pcgui/view":   set("wire"),
		"pcsetup":      set("clock", "version", "wire", "pcapp"),
		"pcapp":        set("clock", "version", "wire"),
	}
	pcModulePaths = []string{"golang.org/x/sys/windows", "golang.org/x/crypto/ssh"}
	// The program's own embedded files outside internal/ (App. I.4).
	pcOwnPaths = set("deploy/pc/icons")
	// SSH calls that would open anything but a direct-tcpip channel (I15, D30).
	sshSessionCalls = set("NewSession", "RequestPty", "OpenChannel", "RequestSubsystem")
	// Only the admin login of the maintenance runs opens session channels (§20.3.1, C111, I17).
	pcSessionFiles = set("internal/pcsetup/mac.go")
)

// Imports a pure package must not use (§5.1: no filesystem, network or clock access).
var pureForbiddenStd = []string{"os", "io/fs", "io/ioutil", "path/filepath", "net", "syscall", "unsafe", "golang.org/x/sys"}
var pureForbiddenInternal = set("clock", "fsx", "fsx/mutate", "journal", "index", "llm", "executor", "extract", "rulesrepo", "control", "pipeline", "api", "ingest", "secrets")

// Functions of package time that read the wall clock or start timers.
var clockFuncs = set("Now", "Since", "Until", "After", "AfterFunc", "Tick", "NewTicker", "NewTimer", "Sleep")

// Identifiers of net/http that make outbound requests (I11: only llm is an HTTP client).
var httpClientIdents = set("Get", "Post", "PostForm", "Head", "Client", "DefaultClient", "NewRequest",
	"NewRequestWithContext", "Transport", "DefaultTransport")

// Check parses every .go file below root (a module root with go.mod) and returns all violations,
// sorted by file and rule.
func Check(root string) ([]Violation, error) {
	module, direct, err := readGoMod(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}
	var vs []Violation
	for _, m := range direct {
		if !AllowedModules[m] {
			vs = append(vs, Violation{"go.mod", "module-not-allowed", m + " is not in SPEC §4.5"})
		}
	}

	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || name == "bin" || name == "testdata" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("archtest: %w", err)
		}
		vs = append(vs, checkFile(module, rel, f)...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(vs, func(i, j int) bool {
		if vs[i].File != vs[j].File {
			return vs[i].File < vs[j].File
		}
		return vs[i].Rule < vs[j].Rule
	})
	return vs, nil
}

func checkFile(module, rel string, f *ast.File) []Violation {
	var vs []Violation
	add := func(rule, format string, a ...any) {
		vs = append(vs, Violation{rel, rule, fmt.Sprintf(format, a...)})
	}
	isTest := strings.HasSuffix(rel, "_test.go")
	dir := rel[:max(strings.LastIndex(rel, "/"), 0)]
	pkg, isInternal := strings.CutPrefix(dir, "internal/") // "" for cmd/..., "fsx/mutate", ...
	if !isInternal {
		pkg = ""
	}
	internalPrefix := module + "/internal/"
	isPC := pcPackages[pkg] || dir == "cmd/tidysafe-pc"
	isTool := dir == "tools" || strings.HasPrefix(dir, "tools/")

	localNames := map[string]string{} // import path -> local name
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		local := p[strings.LastIndex(p, "/")+1:]
		if imp.Name != nil {
			local = imp.Name.Name
		}
		localNames[p] = local
		target, toInternal := strings.CutPrefix(p, internalPrefix)

		// Rules for every file, tests included.
		switch {
		case p == "C":
			add("no-cgo", "imports \"C\" (release builds use CGO_ENABLED=0, §4.4)")
		case p == "net/smtp" || p == "net/mail":
			add("no-mail", "imports %s (I11)", p)
		}
		if mod := moduleOf(p); testOnlyModules[mod] && !isTest && pkg != "testutil" && !strings.HasPrefix(pkg, "testutil/") {
			add("test-only-module", "%s may only be used in tests (§4.5)", mod)
		}
		if isTest {
			continue // the remaining rules concern production code
		}

		if toInternal && target == "fsx/mutate" && pkg != "fsx/mutate" && !mutateImporters[pkg] {
			add("mutate-importer", "only executor, rulesrepo, journal and ingest may import fsx/mutate (§5.1)")
		}
		if isTool && (toInternal || strings.HasPrefix(p, module+"/cmd/")) || !isTool && strings.HasPrefix(p, module+"/tools/") {
			add("tools-apart", "the tools for development and the programs do not import each other (§5.1)")
		}
		if p == "os/exec" && !execImporters[pkg] && !isTool {
			add("exec-importer", "only extract and rulesrepo may import os/exec; the PC app runs no program this way (§5.1)")
		}
		if p == "html/template" || p == "text/template" {
			add("no-templates", "%s: the interface has no web page (D36)", p)
		}
		if isPC {
			own, _ := strings.CutPrefix(p, module+"/")
			switch {
			case isTest && toInternal && target == "pcgui/guitest":
			case toInternal && pcInternal[target] && pcLayers[pkg] != nil && !pcLayers[pkg][target] && !isTest:
				add("pc-layers", "%s must not import internal/%s (§5.1, C136)", pkg, target)
			case toInternal && !pcInternal[target]:
				add("pc-imports", "the PC app must not import the daemon package internal/%s (§5.1, I17)", target)
			case strings.HasPrefix(p, module+"/") && !toInternal && !pcOwnPaths[own]:
				add("pc-imports", "the PC app must not import %s (§5.1, I17)", p)
			case isThirdParty(p) && !strings.HasPrefix(p, module+"/") && !hasAnyPrefix(p, pcModulePaths):
				add("pc-imports", "the PC app may use only x/sys/windows and x/crypto/ssh, not %s (§5.1)", p)
			}
		} else if (toInternal && pcPackages[target]) || p == "golang.org/x/crypto/ssh" || strings.HasPrefix(p, "golang.org/x/crypto/ssh/") {
			add("daemon-imports-pc", "a daemon package must not import %s (§5.1)", p)
		}
		if (p == "net/http" || strings.HasPrefix(p, "net/http/")) && !httpPackages[pkg] {
			add("http-importer", "only llm (client), api (server) and pcapp (client) may import %s (§5.1, I11)", p)
		}
		if noExecutor[pkg] && toInternal && target == "executor" {
			add("api-control-executor", "%s must submit commands to pipeline, not call executor (§5.1)", pkg)
		}
		if pkg == "ingest" {
			if toInternal && !ingestInternal[target] {
				add("ingest-imports", "ingest may import only config, fsx, fsx/mutate, control and clock, not %s (§5.1)", target)
			}
			if p == "net" || strings.HasPrefix(p, "net/") {
				add("ingest-network", "ingest uses the network only through the control client, not %s (§5.1)", p)
			}
		}
		if pureInternal[pkg] {
			for _, fb := range pureForbiddenStd {
				if p == fb || strings.HasPrefix(p, fb+"/") {
					add("pure-imports", "pure package %s must not import %s (§5.1)", pkg, p)
				}
			}
			if toInternal && pureForbiddenInternal[target] {
				add("pure-imports", "pure package %s must not import internal/%s (§5.1)", pkg, target)
			}
		}
	}
	if isTest {
		return vs
	}

	// A database value whose error nobody looks at: "cannot be read" would look like "not there" (I7).
	ast.Inspect(f, func(n ast.Node) bool {
		var call ast.Expr
		switch n := n.(type) {
		case *ast.ExprStmt:
			call = n.X
		case *ast.AssignStmt:
			if id, ok := n.Lhs[0].(*ast.Ident); ok && len(n.Lhs) == 1 && id.Name == "_" {
				call = n.Rhs[0]
			}
		}
		if c, ok := call.(*ast.CallExpr); ok && len(c.Args) > 0 {
			if sel, ok := c.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Scan" {
				add("scan-error", "the error of Scan is dropped (I7)")
			}
		}
		return true
	})

	// The worker reads the index through pipeline/query.go, which halts if that fails (§12.6, C148, C151).
	if pkg == "pipeline" && !strings.HasSuffix(rel, "/query.go") {
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Query" || sel.Sel.Name == "QueryRow") {
				if c, ok := sel.X.(*ast.CallExpr); ok {
					if db, ok := c.Fun.(*ast.SelectorExpr); ok && db.Sel.Name == "DB" {
						add("worker-read", "%s on the index: use rows, row, find or one of query.go (§12.6)", sel.Sel.Name)
					}
				}
			}
			return true
		})
	}

	// Selector rules: wall clock in pure packages, HTTP client use outside llm.
	timeName, hasTime := localNames["time"]
	httpName, hasHTTP := localNames["net/http"]
	_, hasSSH := localNames["golang.org/x/crypto/ssh"]
	if isPC {
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sshSessionCalls[sel.Sel.Name] && (hasSSH || pcPackages[pkg]) && !pcSessionFiles[rel] {
				add("pc-ssh-session", "%s: the PC app opens only direct-tcpip channels; only pcsetup/mac.go opens sessions for the maintenance runs (I15, I17, D30, C111)", sel.Sel.Name)
			}
			return true
		})
	}
	if netName, ok := localNames["net"]; ok && isPC {
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && strings.HasPrefix(sel.Sel.Name, "Listen") {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == netName || sel.Sel.Name == "ListenConfig" {
					add("pc-listen", "net.%s: the PC app opens no port (I17)", sel.Sel.Name)
				}
			}
			return true
		})
	}
	if (pureInternal[pkg] && hasTime) || (!httpClients[pkg] && hasHTTP) {
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			switch {
			case pureInternal[pkg] && hasTime && id.Name == timeName && clockFuncs[sel.Sel.Name]:
				add("pure-clock", "pure package %s calls time.%s; pass the time in (§5.1)", pkg, sel.Sel.Name)
			case !httpClients[pkg] && hasHTTP && id.Name == httpName && httpClientIdents[sel.Sel.Name]:
				add("http-client", "only llm and pcapp make HTTP requests, found http.%s (§5.1, I11)", sel.Sel.Name)
			}
			return true
		})
	}
	return vs
}

// readGoMod returns the module path and the direct requirements (no "// indirect").
func readGoMod(path string) (module string, direct []string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", nil, fmt.Errorf("archtest: %w", err)
	}
	defer f.Close()
	inRequire := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "module "):
			module = strings.TrimSpace(strings.TrimPrefix(line, "module "))
		case line == "require (":
			inRequire = true
		case inRequire && line == ")":
			inRequire = false
		case inRequire || strings.HasPrefix(line, "require "):
			line = strings.TrimSpace(strings.TrimPrefix(line, "require "))
			if line == "" || strings.HasPrefix(line, "//") || strings.Contains(line, "// indirect") {
				continue
			}
			direct = append(direct, strings.Fields(line)[0])
		}
	}
	if err := sc.Err(); err != nil {
		return "", nil, fmt.Errorf("archtest: %w", err)
	}
	if module == "" {
		return "", nil, errors.New("archtest: no module line in go.mod")
	}
	return module, direct, nil
}

// moduleOf maps an import path to its module for the modules of §4.5 (longest prefix match).
func moduleOf(p string) string {
	best := ""
	for m := range AllowedModules {
		if (p == m || strings.HasPrefix(p, m+"/")) && len(m) > len(best) {
			best = m
		}
	}
	return best
}

// isThirdParty: an import path with a dot in its first element (not the standard library).
func isThirdParty(p string) bool {
	first, _, _ := strings.Cut(p, "/")
	return strings.Contains(first, ".")
}

func hasAnyPrefix(p string, prefixes []string) bool {
	for _, x := range prefixes {
		if p == x || strings.HasPrefix(p, x+"/") {
			return true
		}
	}
	return false
}

func set(xs ...string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}
