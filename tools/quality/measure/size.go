// Package measure holds the parts of tools/quality that need no command:
// the size and complexity of functions, coverage profiles, mutants, the
// levels, and the report. docs/SPEC-quality.md defines all of them.
//
// tools/quality is the same in RestoreSafe, TidySafe and DeskSafe; a change
// to one copy is made to the others. What differs is in docs/quality.
package measure

import (
	"go/ast"
	"go/token"
)

// Limits of SPEC-quality section 3. They are the same for all projects and
// are not settings: an exception needs a reason in project.json.
const (
	MaxComplexity    = 20
	MaxFunctionLines = 100
	MaxFileLines     = 500
)

// The measures an Exception can name.
const (
	Complexity = "complexity"
	Lines      = "lines"
	FileLines  = "file"
)

// Over is a function or file above a limit.
type Over struct {
	Name    string `json:"name"` // "internal/x/y.go" or "internal/x/y.go T.method"
	Measure string `json:"measure"`
	Value   int    `json:"value"`
}

// Size counts what was looked at and lists what is above a limit.
type Size struct {
	Files     int    `json:"files"`
	Functions int    `json:"functions"`
	Over      []Over `json:"over"`
}

// Add measures one parsed production file.
func (s *Size) Add(fset *token.FileSet, path string, file *ast.File) {
	s.Files++
	if n := fset.Position(file.FileEnd).Line; n > MaxFileLines {
		s.Over = append(s.Over, Over{path, FileLines, n})
	}
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		s.Functions++
		name := path + " " + funcName(fn)
		if c := complexity(fn); c > MaxComplexity {
			s.Over = append(s.Over, Over{name, Complexity, c})
		}
		if n := fset.Position(fn.End()).Line - fset.Position(fn.Pos()).Line + 1; n > MaxFunctionLines {
			s.Over = append(s.Over, Over{name, Lines, n})
		}
	}
}

// complexity is the cyclomatic complexity: 1, and 1 more for each if, for,
// case other than default, && and ||. Function literals count for the
// function they stand in.
func complexity(fn *ast.FuncDecl) int {
	n := 1
	ast.Inspect(fn, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt:
			n++
		case *ast.CaseClause:
			if x.List != nil {
				n++
			}
		case *ast.CommClause:
			if x.Comm != nil {
				n++
			}
		case *ast.BinaryExpr:
			if x.Op == token.LAND || x.Op == token.LOR {
				n++
			}
		}
		return true
	})
	return n
}

// funcName returns "f", or "T.f" for a method.
func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	t := fn.Recv.List[0].Type
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.Ident:
			return x.Name + "." + fn.Name.Name
		default:
			return fn.Name.Name
		}
	}
}
