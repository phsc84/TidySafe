package measure

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
)

// Mutation is the result of one package.
type Mutation struct {
	Source   string   `json:"source"` // hash of the package it was measured on
	Total    int      `json:"total"`  // mutants the package has
	Tried    int      `json:"tried"`
	Killed   int      `json:"killed"` // noticed by a test
	Survived []string `json:"survived"`
	Error    string   `json:"error,omitempty"`
}

// Mutant is one deliberate bug.
type Mutant struct {
	ID   int    `json:"id"`
	File string `json:"file"`
	Func string `json:"func"`
	Line int    `json:"line"`
	What string `json:"what"`

	first, last int // lines in the instrumented file
}

func (m Mutant) String() string { return fmt.Sprintf("%s:%d %s: %s", m.File, m.Line, m.Func, m.What) }

// Instrumenter puts all mutants of a package into its source at once. Each is
// switched on by its number in the environment variable QUALITY_MUTANT, so
// the package is compiled once and not once per mutant.
type Instrumenter struct {
	Mutants []Mutant
	// Drop are the numbers of mutants to leave out because they do not compile.
	// The others keep their numbers.
	Drop map[int]bool

	src     []byte
	fset    *token.FileSet
	file    string
	fn      string
	results []*ast.FuncType // the functions around the current node
	edits   []edit
}

// edit inserts text at pos. An edit belongs to the node [start, end).
type edit struct {
	pos, start, end int
	text            string
	id              int
}

// File returns the source of a file with its mutants.
func (in *Instrumenter) File(name string, src []byte) ([]byte, error) {
	in.src, in.file, in.edits, in.fset = src, name, nil, token.NewFileSet()
	f, err := parser.ParseFile(in.fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
			in.fn = funcName(fn)
			in.results = []*ast.FuncType{fn.Type}
			in.walk(fn.Body)
		}
	}
	return in.apply(), nil
}

// walk adds the mutants of n and everything in it.
func (in *Instrumenter) walk(n ast.Node) {
	ast.Inspect(n, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.FuncLit:
			in.results = append(in.results, x.Type)
			in.walk(x.Body)
			in.results = in.results[:len(in.results)-1]
			return false
		case *ast.GenDecl:
			return x.Tok != token.CONST
		case *ast.BlockStmt:
			in.statements(x.List)
		case *ast.CaseClause:
			in.statements(x.Body)
		case *ast.CommClause:
			in.statements(x.Body)
		case *ast.IfStmt:
			in.condition(x.Cond)
		case *ast.BinaryExpr:
			in.binary(x)
		}
		return true
	})
}

func (in *Instrumenter) offset(p token.Pos) int { return in.fset.Position(p).Offset }

func (in *Instrumenter) text(n ast.Node) string {
	return string(in.src[in.offset(n.Pos()):in.offset(n.End())])
}

// add registers a mutant of n and returns its number.
func (in *Instrumenter) add(n ast.Node, what string) int {
	id := len(in.Mutants) + 1
	in.Mutants = append(in.Mutants, Mutant{ID: id, File: in.file, Func: in.fn, Line: in.fset.Position(n.Pos()).Line, What: what})
	return id
}

func (in *Instrumenter) wrap(n ast.Node, id int, before, after string) {
	if in.Drop[id] {
		return
	}
	a, b := in.offset(n.Pos()), in.offset(n.End())
	in.edits = append(in.edits, edit{a, a, b, before, id})
	if after != "" {
		in.edits = append(in.edits, edit{b, a, b, after, id})
	}
}

// swapped are the operators, each with the one that replaces it. The limits
// are moved by one; the others are turned around.
var swapped = map[token.Token]token.Token{
	token.LSS: token.LEQ, token.LEQ: token.LSS, token.GTR: token.GEQ, token.GEQ: token.GTR,
	token.LAND: token.LOR, token.LOR: token.LAND,
}

// binary mutates comparisons, && and ||.
func (in *Instrumenter) binary(x *ast.BinaryExpr) {
	if x.Op == token.EQL || x.Op == token.NEQ {
		in.negate(x)
		return
	}
	to, ok := swapped[x.Op]
	if !ok {
		return
	}
	id := in.add(x, short(in.text(x))+" with "+to.String())
	alt := in.text(x.X) + " " + to.String() + " " + in.text(x.Y)
	in.wrap(x, id, fmt.Sprintf("(func() bool { if qualityAt(%d) { return %s }; return ", id, alt), " }())")
	if x.Op != token.LAND && x.Op != token.LOR {
		in.negate(x)
	}
}

// negate turns the result of a condition around.
func (in *Instrumenter) negate(x ast.Expr) {
	id := in.add(x, "not ("+short(in.text(x))+")")
	in.wrap(x, id, fmt.Sprintf("(qualityAt(%d) != (", id), "))")
}

// condition mutates the condition of an if that binary does not reach.
func (in *Instrumenter) condition(x ast.Expr) {
	if _, ok := ast.Unparen(x).(*ast.BinaryExpr); !ok {
		in.negate(x)
	}
}

// statements leaves out calls and assignments, turns ++ and -- around, and
// returns no error where one is returned.
func (in *Instrumenter) statements(list []ast.Stmt) {
	for _, s := range list {
		switch x := s.(type) {
		case *ast.ExprStmt:
			if call, ok := x.X.(*ast.CallExpr); ok && !skipCall(call) {
				in.leaveOut(s)
			}
		case *ast.AssignStmt:
			if id, ok := x.Lhs[0].(*ast.Ident); x.Tok != token.DEFINE && (!ok || id.Name != "_") {
				in.leaveOut(s)
			}
		case *ast.IncDecStmt:
			to := token.DEC
			if x.Tok == token.DEC {
				to = token.INC
			}
			id := in.add(s, in.text(x.X)+to.String()+" for "+in.text(x))
			in.wrap(s, id, fmt.Sprintf("if qualityAt(%d) { %s%s } else { ", id, in.text(x.X), to), " }")
		case *ast.ReturnStmt:
			in.noError(x)
		}
	}
}

func (in *Instrumenter) leaveOut(s ast.Stmt) {
	id := in.add(s, "without "+short(in.text(s)))
	in.wrap(s, id, fmt.Sprintf("if !qualityAt(%d) { ", id), " }")
}

// noError mutates a return whose last value is an error.
func (in *Instrumenter) noError(x *ast.ReturnStmt) {
	fields := in.results[len(in.results)-1].Results
	if fields == nil || len(x.Results) == 0 {
		return
	}
	n := 0
	for _, f := range fields.List {
		n += max(1, len(f.Names))
	}
	typ, ok := fields.List[len(fields.List)-1].Type.(*ast.Ident)
	last := x.Results[len(x.Results)-1]
	if !ok || typ.Name != "error" || n != len(x.Results) || in.text(last) == "nil" {
		return
	}
	id := in.add(x, "return nil for the error "+short(in.text(last)))
	values := string(in.src[in.offset(x.Results[0].Pos()):in.offset(last.Pos())])
	in.wrap(x, id, fmt.Sprintf("if qualityAt(%d) { return %snil }; ", id, values), "")
}

// skipCall names the calls that stay: panic ends a function, and a missing
// line in a log is no bug.
func skipCall(call *ast.CallExpr) bool {
	switch f := call.Fun.(type) {
	case *ast.Ident:
		return f.Name == "panic"
	case *ast.SelectorExpr:
		if x, ok := f.X.(*ast.Ident); ok {
			name := strings.ToLower(x.Name)
			return name == "log" || name == "slog" || name == "logger"
		}
		if x, ok := f.X.(*ast.SelectorExpr); ok {
			name := strings.ToLower(x.Sel.Name)
			return name == "log" || name == "logger"
		}
	}
	return false
}

// apply makes the edits and notes on which lines each mutant is now.
func (in *Instrumenter) apply() []byte {
	// At the same place, what ends comes before what begins; of what ends the
	// inner first, of what begins the outer first.
	slices.SortStableFunc(in.edits, func(a, b edit) int {
		if a.pos != b.pos {
			return a.pos - b.pos
		}
		aEnds, bEnds := a.pos == a.end, b.pos == b.end
		switch {
		case aEnds && !bEnds:
			return -1
		case !aEnds && bEnds:
			return 1
		case aEnds:
			return cmp.Or(b.start-a.start, b.id-a.id)
		}
		return cmp.Or(b.end-a.end, a.id-b.id)
	})
	var out strings.Builder
	line, done := 1, 0
	write := func(s string) {
		out.WriteString(s)
		line += strings.Count(s, "\n")
	}
	for _, e := range in.edits {
		write(string(in.src[done:e.pos]))
		done = e.pos
		m := &in.Mutants[e.id-1]
		if m.first == 0 {
			m.first = line
		}
		write(e.text)
		m.last = line
	}
	write(string(in.src[done:]))
	return []byte(out.String())
}

// DropAt drops the mutants on a line of an instrumented file on which the
// compiler found an error: the smallest around it, of equal ones the outer. It
// reports whether there was one.
func (in *Instrumenter) DropAt(file string, line int) bool {
	best := -1
	for i, m := range in.Mutants {
		if m.File != file || in.Drop[m.ID] || m.first == 0 || line < m.first || line > m.last {
			continue
		}
		if best < 0 || m.last-m.first < in.Mutants[best].last-in.Mutants[best].first {
			best = i
		}
	}
	if best < 0 {
		return false
	}
	if in.Drop == nil {
		in.Drop = map[int]bool{}
	}
	in.Drop[in.Mutants[best].ID] = true
	return true
}

// Usable returns the mutants that compile.
func (in *Instrumenter) Usable() []Mutant {
	return slices.DeleteFunc(slices.Clone(in.Mutants), func(m Mutant) bool { return in.Drop[m.ID] })
}

// Sample picks up to n mutants. The choice depends only on what the mutants
// are, not on their lines or numbers, and on seed. The seed changes with the
// tests: after tests were written for the mutants of one choice, the same
// choice would only confirm them and say nothing about the rest.
func Sample(all []Mutant, n int, seed string) []Mutant {
	seen := map[string]int{}
	key := map[int]string{}
	for _, m := range all {
		k := m.File + "\x00" + m.Func + "\x00" + m.What
		seen[k]++
		sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%d", seed, k, seen[k]))
		key[m.ID] = hex.EncodeToString(sum[:])
	}
	out := slices.SortedFunc(slices.Values(all), func(a, b Mutant) int { return strings.Compare(key[a.ID], key[b.ID]) })
	return out[:min(n, len(out))]
}

// Switch is the file added to an instrumented package. QUALITY_HITS names a
// file that gets the number of each mutant the tests reach. A mutant that
// eats memory without end is stopped before the computer runs out of it.
func Switch(pkg string, mutants int) string {
	return fmt.Sprintf(`package %s

import (
	"os"
	"runtime/metrics"
	"strconv"
	"sync/atomic"
	"time"
)

var qualityActive, qualityHits = func() (int, string) {
	n, _ := strconv.Atoi(os.Getenv("QUALITY_MUTANT"))
	return n, os.Getenv("QUALITY_HITS")
}()

var qualitySeen [%d]atomic.Bool

func qualityAt(n int) bool {
	if qualityHits != "" && !qualitySeen[n].Swap(true) {
		if f, err := os.OpenFile(qualityHits, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			f.WriteString(strconv.Itoa(n) + "\n")
			f.Close()
		}
	}
	return n == qualityActive
}

func init() {
	if qualityActive == 0 {
		return
	}
	go func() {
		s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		for {
			time.Sleep(50 * time.Millisecond)
			if metrics.Read(s); s[0].Value.Uint64() > 2<<30 {
				os.Exit(97)
			}
		}
	}()
}
`, pkg, mutants+1)
}

func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 70 {
		return string(r[:67]) + "..."
	}
	return s
}
