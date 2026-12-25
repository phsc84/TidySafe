//go:build windows

package win32

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// A Go pointer converted to uintptr in a call's arguments stays alive and
// in place until the call returns only when the callee is a system call
// (Proc.Call, syscall.SyscallN) or carries //go:uintptrescapes (unsafe.Pointer
// rule 4). A wrapper that takes uintptr and calls Proc.Call itself doesn't
// count: without the directive, the garbage collector may free the object
// or stack growth may move it before Windows uses it.
//
// This test finds every call in the module (tests excluded) that passes uintptr(unsafe.Pointer(...)) as an argument,
// and requires its callee to be a system call or a function of the module
// declared with the directive. A pointer stored in a struct as an integer
// is not a call argument: its code keeps it alive with runtime.KeepAlive
// (TaskDialog.Show).
func TestPointerArgumentsReachOnlyCalleesThatKeepThemAlive(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	fset := token.NewFileSet()
	files := map[*ast.File]string{} // with the folder of its package
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
			if err != nil {
				return err
			}
			files[f] = filepath.Dir(path)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// The functions and methods by package folder and name, and under the name
	// alone for all packages: whether every declaration carries the directive.
	escapes := map[string]bool{}
	declared := map[string]bool{}
	for f, dir := range files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			has := fn.Doc != nil && strings.Contains(directiveLines(fn.Doc), "//go:uintptrescapes")
			for _, name := range []string{fn.Name.Name, dir + "." + fn.Name.Name} {
				escapes[name] = has && (escapes[name] || !declared[name])
				declared[name] = true
			}
		}
	}
	here := filepath.Join(root, "internal", "pcgui", "win32")
	for _, must := range []string{"SendMessage", "PostMessage", "call"} {
		if !escapes[here+"."+must] {
			t.Errorf("%s must be declared with //go:uintptrescapes", must)
		}
	}

	var bad []string
	for f, dir := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !hasPointerArgument(call) {
				return true
			}
			name, system := callee(call)
			own := dir + "." + name
			if system || declared[own] && escapes[own] || !declared[own] && escapes[name] {
				return true
			}
			if name != "" {
				bad = append(bad, fset.Position(call.Pos()).String()+": "+name)
			}
			return true
		})
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Errorf("%s gets uintptr(unsafe.Pointer(...)) but has no //go:uintptrescapes: add the directive, or let it take unsafe.Pointer and convert in the Proc.Call", b)
	}
}

// directiveLines returns the //go: lines of a doc comment, which Text drops.
func directiveLines(doc *ast.CommentGroup) string {
	var b strings.Builder
	for _, c := range doc.List {
		if strings.HasPrefix(c.Text, "//go:") {
			b.WriteString(c.Text + "\n")
		}
	}
	return b.String()
}

// hasPointerArgument reports whether one of call's arguments is
// uintptr(unsafe.Pointer(...)).
func hasPointerArgument(call *ast.CallExpr) bool {
	for _, arg := range call.Args {
		conv, ok := arg.(*ast.CallExpr)
		if !ok || len(conv.Args) != 1 {
			continue
		}
		if id, ok := conv.Fun.(*ast.Ident); !ok || id.Name != "uintptr" {
			continue
		}
		inner, ok := conv.Args[0].(*ast.CallExpr)
		if !ok {
			continue
		}
		if sel, ok := inner.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Pointer" {
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "unsafe" {
				return true
			}
		}
	}
	return false
}

// callee returns the name of the function call calls, and whether it is a
// system call that keeps its arguments alive itself: a (Lazy)Proc's Call
// or a syscall or windows Syscall function. Conversions to a numeric type
// (uint64(uintptr(...))) have no callee.
func callee(call *ast.CallExpr) (name string, system bool) {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		switch fn.Name {
		case "uint64", "uint32", "uintptr", "int64":
			return "", false
		}
		return fn.Name, false
	case *ast.SelectorExpr:
		name = fn.Sel.Name
		if name == "Call" {
			return name, true
		}
		if pkg, ok := fn.X.(*ast.Ident); ok && (pkg.Name == "syscall" || pkg.Name == "windows") && strings.HasPrefix(strings.TrimPrefix(name, "Raw"), "Syscall") {
			return name, true
		}
		return name, false
	}
	return "", false
}
