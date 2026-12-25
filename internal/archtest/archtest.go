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
	"golang.org/x/sys":          true,
	"golang.org/x/text":         true,
	"golang.org/x/crypto":       true,
	"go.yaml.in/yaml/v3":        true,
	"modernc.org/sqlite":        true,
	"github.com/oklog/ulid/v2":  true,
	"github.com/phsc84/safekit": true,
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
	pcPackages = set("pcapp", "pcapp/win", "pcsetup", "pcgui", "pcgui/view")
	pcInternal = set("clock", "version", "wire", "pcapp", "pcapp/win", "pcsetup", "pcgui", "pcgui/view")
	// What the pages and the flows may import of internal/: the flows know no window (C136).
	pcLayers = map[string]map[string]bool{
		"pcgui/view": set("wire"),
		"pcsetup":    set("clock", "version", "wire", "pcapp"),
		"pcapp":      set("clock", "version", "wire"),
	}
	pcModulePaths = []string{"golang.org/x/sys/windows", "golang.org/x/crypto/ssh"}
	// The window toolkit; safekit checks that it touches no files, network or programs itself. guitest is for tests.
	toolkit = set("github.com/phsc84/safekit/win32", "github.com/phsc84/safekit/widget")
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
	dir := rel[:max(strings.LastIndex(rel, "/"), 0)]
	pkg, isInternal := strings.CutPrefix(dir, "internal/")
	if !isInternal {
		pkg = ""
	}
	c := &fileCheck{module: module, rel: rel, dir: dir, pkg: pkg, names: map[string]string{},
		isTest: strings.HasSuffix(rel, "_test.go"),
		isPC:   pcPackages[pkg] || dir == "cmd/tidysafe-pc",
		isTool: dir == "tools" || strings.HasPrefix(dir, "tools/")}
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		local := p[strings.LastIndex(p, "/")+1:]
		if spec.Name != nil {
			local = spec.Name.Name
		}
		c.names[p] = local
		i := imported{path: p}
		i.target, i.internal = strings.CutPrefix(p, module+"/internal/")
		c.everywhere(i)
		if c.isTest {
			continue // the remaining rules concern production code
		}
		c.programRules(i)
		c.toolkitImport(i)
		if c.isPC {
			c.pcImport(i)
		} else if (i.internal && pcPackages[i.target]) || i.within("golang.org/x/crypto/ssh") {
			c.add("daemon-imports-pc", "a daemon package must not import %s (§5.1)", p)
		}
		if pkg == "ingest" {
			c.ingestImport(i)
		}
		if pureInternal[pkg] {
			c.pureImport(i)
		}
	}
	if c.isTest {
		return c.found
	}
	ast.Inspect(f, func(n ast.Node) bool {
		c.scanError(n)
		if sel, ok := n.(*ast.SelectorExpr); ok {
			c.workerRead(sel)
			c.pcCalls(sel)
			c.clockAndHTTP(sel)
		}
		return true
	})
	return c.found
}

// fileCheck applies the rules to one file.
type fileCheck struct {
	module, rel          string
	dir                  string
	pkg                  string // below internal/: "fsx/mutate", ...; "" for cmd/...
	isTest, isPC, isTool bool
	names                map[string]string // import path -> local name
	found                []Violation
}

func (c *fileCheck) add(rule, format string, a ...any) {
	c.found = append(c.found, Violation{c.rel, rule, fmt.Sprintf(format, a...)})
}

// imported is an import; target is its path below internal/, if it is one of ours there.
type imported struct {
	path     string
	target   string
	internal bool
}

// within reports whether the import is the package or one below it.
func (i imported) within(pkg string) bool {
	return i.path == pkg || strings.HasPrefix(i.path, pkg+"/")
}

// everywhere has the rules for every file, tests included.
func (c *fileCheck) everywhere(i imported) {
	switch i.path {
	case "C":
		c.add("no-cgo", "imports \"C\" (release builds use CGO_ENABLED=0, §4.4)")
	case "net/smtp", "net/mail":
		c.add("no-mail", "imports %s (I11)", i.path)
	}
	if mod := moduleOf(i.path); testOnlyModules[mod] && !c.isTest && c.pkg != "testutil" && !strings.HasPrefix(c.pkg, "testutil/") {
		c.add("test-only-module", "%s may only be used in tests (§4.5)", mod)
	}
}

// programRules say which package may import what others may not.
func (c *fileCheck) programRules(i imported) {
	if i.internal && i.target == "fsx/mutate" && c.pkg != "fsx/mutate" && !mutateImporters[c.pkg] {
		c.add("mutate-importer", "only executor, rulesrepo, journal and ingest may import fsx/mutate (§5.1)")
	}
	if c.isTool && (i.internal || strings.HasPrefix(i.path, c.module+"/cmd/")) || !c.isTool && strings.HasPrefix(i.path, c.module+"/tools/") {
		c.add("tools-apart", "the tools for development and the programs do not import each other (§5.1)")
	}
	if i.path == "os/exec" && !execImporters[c.pkg] && !c.isTool {
		c.add("exec-importer", "only extract and rulesrepo may import os/exec; the PC app runs no program this way (§5.1)")
	}
	if i.path == "html/template" || i.path == "text/template" {
		c.add("no-templates", "%s: the interface has no web page (D36)", i.path)
	}
	if i.within("net/http") && !httpPackages[c.pkg] {
		c.add("http-importer", "only llm (client), api (server) and pcapp (client) may import %s (§5.1, I11)", i.path)
	}
	if noExecutor[c.pkg] && i.internal && i.target == "executor" {
		c.add("api-control-executor", "%s must submit commands to pipeline, not call executor (§5.1)", c.pkg)
	}
}

// toolkitImport keeps the window toolkit out of the daemon, the pages and the flows.
func (c *fileCheck) toolkitImport(i imported) {
	if i.within("github.com/phsc84/safekit") && (c.pkg != "pcgui" || !toolkit[i.path]) {
		c.add("toolkit", "%s: only the windows of the PC app use win32 and widget (§5.1)", i.path)
	}
}

func (c *fileCheck) pcImport(i imported) {
	own, ours := strings.CutPrefix(i.path, c.module+"/")
	switch {
	case i.internal && pcInternal[i.target] && pcLayers[c.pkg] != nil && !pcLayers[c.pkg][i.target]:
		c.add("pc-layers", "%s must not import internal/%s (§5.1, C136)", c.pkg, i.target)
	case i.internal && !pcInternal[i.target]:
		c.add("pc-imports", "the PC app must not import the daemon package internal/%s (§5.1, I17)", i.target)
	case ours && !i.internal && !pcOwnPaths[own]:
		c.add("pc-imports", "the PC app must not import %s (§5.1, I17)", i.path)
	case !ours && isThirdParty(i.path) && !toolkit[i.path] && !hasAnyPrefix(i.path, pcModulePaths):
		c.add("pc-imports", "the PC app may use only x/sys/windows and x/crypto/ssh, not %s (§5.1)", i.path)
	}
}

func (c *fileCheck) ingestImport(i imported) {
	if i.internal && !ingestInternal[i.target] {
		c.add("ingest-imports", "ingest may import only config, fsx, fsx/mutate, control and clock, not %s (§5.1)", i.target)
	}
	if i.within("net") {
		c.add("ingest-network", "ingest uses the network only through the control client, not %s (§5.1)", i.path)
	}
}

func (c *fileCheck) pureImport(i imported) {
	for _, std := range pureForbiddenStd {
		if i.within(std) {
			c.add("pure-imports", "pure package %s must not import %s (§5.1)", c.pkg, i.path)
		}
	}
	if i.internal && pureForbiddenInternal[i.target] {
		c.add("pure-imports", "pure package %s must not import internal/%s (§5.1)", c.pkg, i.target)
	}
}

// scanError finds a database value whose error nobody looks at: "cannot be read" would look like
// "not there" (I7).
func (c *fileCheck) scanError(n ast.Node) {
	var call ast.Expr
	switch n := n.(type) {
	case *ast.ExprStmt:
		call = n.X
	case *ast.AssignStmt:
		if id, ok := n.Lhs[0].(*ast.Ident); ok && len(n.Lhs) == 1 && id.Name == "_" {
			call = n.Rhs[0]
		}
	}
	if call, ok := call.(*ast.CallExpr); ok && len(call.Args) > 0 {
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Scan" {
			c.add("scan-error", "the error of Scan is dropped (I7)")
		}
	}
}

// workerRead: the worker reads the index through pipeline/query.go, which halts if that fails
// (§12.6, C148, C151).
func (c *fileCheck) workerRead(sel *ast.SelectorExpr) {
	if c.pkg != "pipeline" || strings.HasSuffix(c.rel, "/query.go") || sel.Sel.Name != "Query" && sel.Sel.Name != "QueryRow" {
		return
	}
	if call, ok := sel.X.(*ast.CallExpr); ok {
		if db, ok := call.Fun.(*ast.SelectorExpr); ok && db.Sel.Name == "DB" {
			c.add("worker-read", "%s on the index: use rows, row, find or one of query.go (§12.6)", sel.Sel.Name)
		}
	}
}

// pcCalls finds SSH sessions and open ports in the PC app.
func (c *fileCheck) pcCalls(sel *ast.SelectorExpr) {
	if !c.isPC {
		return
	}
	_, hasSSH := c.names["golang.org/x/crypto/ssh"]
	if sshSessionCalls[sel.Sel.Name] && (hasSSH || pcPackages[c.pkg]) && !pcSessionFiles[c.rel] {
		c.add("pc-ssh-session", "%s: the PC app opens only direct-tcpip channels; only pcsetup/mac.go opens sessions for the maintenance runs (I15, I17, D30, C111)", sel.Sel.Name)
	}
	if _, hasNet := c.names["net"]; hasNet && strings.HasPrefix(sel.Sel.Name, "Listen") && (c.isFrom(sel, "net") || sel.Sel.Name == "ListenConfig") {
		c.add("pc-listen", "net.%s: the PC app opens no port (I17)", sel.Sel.Name)
	}
}

// clockAndHTTP finds the wall clock in pure packages, and HTTP requests outside the clients.
func (c *fileCheck) clockAndHTTP(sel *ast.SelectorExpr) {
	switch {
	case pureInternal[c.pkg] && c.isFrom(sel, "time") && clockFuncs[sel.Sel.Name]:
		c.add("pure-clock", "pure package %s calls time.%s; pass the time in (§5.1)", c.pkg, sel.Sel.Name)
	case !httpClients[c.pkg] && c.isFrom(sel, "net/http") && httpClientIdents[sel.Sel.Name]:
		c.add("http-client", "only llm and pcapp make HTTP requests, found http.%s (§5.1, I11)", sel.Sel.Name)
	}
}

// isFrom reports whether sel is a name of the imported package at path.
func (c *fileCheck) isFrom(sel *ast.SelectorExpr, path string) bool {
	name, ok := c.names[path]
	id, isIdent := sel.X.(*ast.Ident)
	return ok && isIdent && id.Name == name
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
