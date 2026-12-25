package measure

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func parse(t *testing.T, src string) (*token.FileSet, *ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	return fset, f
}

func TestComplexity(t *testing.T) {
	for src, want := range map[string]int{
		"func f() {}":                                                          1,
		"func f() { if a && b || c { } }":                                      4,
		"func f() { for i := range x { _ = i }; for { } }":                     3,
		"func f() { switch { case a: case b, c: default: } }":                  3,
		"func f() { select { case <-a: default: } }":                           2,
		"func f() { g := func() { if a { } }; g() }":                           2,
		"func (t *T[K]) f() { switch t.(type) { case int: case string: } }":    3,
		"func f() { if a { } else if b { } else { } }":                         3,
		"func f(xs []int) bool { return len(xs) > 0 && xs[0] == 1 && a == b }": 3,
	} {
		_, f := parse(t, "package p\n"+src)
		if got := complexity(f.Decls[0].(*ast.FuncDecl)); got != want {
			t.Errorf("%s: %d, want %d", src, got, want)
		}
	}
}

func TestSizeListsWhatIsAboveALimit(t *testing.T) {
	src := "package p\nfunc (t *T[K]) long() {\n" + strings.Repeat("\tx++\n", 99) + "}\n" + // 101 lines
		"func (T) fits() {\n" + strings.Repeat("\tx++\n", 98) + "}\n" + // 100 lines
		"func branches() {\n" + strings.Repeat("\tif a { }\n", 20) + "}\n" + // 21
		"func external()\n" + strings.Repeat("\n", 300)
	fset, f := parse(t, src)
	var s Size
	s.Add(fset, "internal/x/y.go", f)
	want := []Over{
		{"internal/x/y.go", FileLines, strings.Count(src, "\n")},
		{"internal/x/y.go T.long", Lines, 101},
		{"internal/x/y.go branches", Complexity, 21},
	}
	if !slices.Equal(s.Over, want) || s.Files != 1 || s.Functions != 3 {
		t.Errorf("got %+v, want %v", s, want)
	}
}

func TestProfilesOfTwoSystemsAddUp(t *testing.T) {
	p := Profile{}
	for _, text := range []string{
		"mode: set\nex.org/m/a/x.go:1.1,2.2 3 1\nex.org/m/a/x.go:3.1,4.2 1 0\nex.org/m/m.go:1.1,2.2 2 0\n",
		"mode: set\nex.org/m/a/x.go:1.1,2.2 3 0\nex.org/m/a/x.go:3.1,4.2 1 0\nex.org/m/a/mac.go:1.1,2.2 4 7\n",
	} {
		if err := p.Read(strings.NewReader(text)); err != nil {
			t.Fatal(err)
		}
	}
	got := p.Packages("ex.org/m")
	if len(got) != 2 || got["a"] != (Coverage{8, 7}) || got[""] != (Coverage{2, 0}) {
		t.Errorf("got %v", got)
	}
	if got["a"].Percent() != 87.5 || (Coverage{}).Percent() != 100 {
		t.Errorf("percent: %v, %v", got["a"].Percent(), Coverage{}.Percent())
	}
	if p.Read(strings.NewReader("nonsense\n")) == nil {
		t.Error("a broken profile was read")
	}
}

func TestDead(t *testing.T) {
	windows := []string{`internal\a\x.go:3:6: unreachable func: f`, "internal/a/x.go:9:6: unreachable func: T.g", "internal/copy/c.go:1:1: unreachable func: h"}
	mac := []string{"internal/a/x.go:3:6: unreachable func: f", "internal/copy/c.go:1:1: unreachable func: h"}
	got, err := Dead([][]string{windows, mac}, "^internal/copy/")
	if err != nil || !slices.Equal(got, []string{"internal/a/x.go f"}) {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := Dead(nil, "("); err == nil {
		t.Error("a broken expression was accepted")
	}
}

func TestExceptionsHoldUpToTheirValue(t *testing.T) {
	p := Project{Exceptions: []Exception{
		{Over{"a.go f", Complexity, 30}, "one list"},
		{Over{"a.go gone", Lines, 200}, "one list"},
	}}
	before := []Over{{"a.go f", Complexity, 25}, {"b.go g", Complexity, 40}, {"b.go h", Lines, 120}}
	now := []Over{{"a.go f", Complexity, 31}, {"b.go g", Complexity, 39}, {"b.go h", Lines, 121}, {"c.go i", FileLines, 501}}
	open, stale := p.Unexcused(now)
	if len(open) != 4 || len(stale) != 1 || stale[0].Name != "a.go gone" {
		t.Errorf("open %v, stale %v", open, stale)
	}
	if got := p.Worse(before, now); !slices.Equal(got, []Over{now[0], now[2], now[3]}) {
		t.Errorf("worse: %v", got)
	}
	now[0].Value = 30
	if open, _ := p.Unexcused(now); len(open) != 3 {
		t.Errorf("the exception does not hold: %v", open)
	}
}

func TestProjectCheck(t *testing.T) {
	p := Project{Exceptions: []Exception{{Over{"a.go f", Complexity, 30}, " "}}, Sandbox: Sandbox{Skip: map[string]string{"TestX": ""}}}
	if got := p.Check(); len(got) != 3 {
		t.Errorf("got %q", got)
	}
	if got := (&Project{Critical: []string{"a"}, Targets: []string{"windows/amd64"}}).Check(); len(got) != 0 {
		t.Errorf("got %q", got)
	}
}

func TestReadJSONRefusesUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	if err := WriteJSON(path, map[string]any{"gate": "CI", "criticl": []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(path, &Project{}); err == nil || !strings.Contains(err.Error(), "criticl") {
		t.Errorf("got %v", err)
	}
	var e Evidence
	if err := WriteJSON(path, &e); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(path, &e); err != nil {
		t.Error(err)
	}
}

// mature returns a project that meets every condition on the day it returns.
func mature() (*Project, *Results, *Evidence, time.Time) {
	p := &Project{Gate: "CI", Targets: []string{"windows/amd64"}, Critical: []string{"a", "b"}, Support: []string{"tools"}, Profiles: []string{"mac"},
		Exceptions: []Exception{{Over{"a/x.go f", Complexity, 30}, "one list"}}}
	r := &Results{
		Commit: "abc1234", Date: "2026-12-24", Checks: map[string][]string{},
		Size:     Size{Files: 2, Functions: 5, Over: []Over{{"a/x.go f", Complexity, 30}}},
		Coverage: map[string]Coverage{"a": {100, 90}, "b": {100, 95}, "c": {200, 115}, "tools": {900, 0}},
		Profiles: []string{"mac"},
		Mutation: map[string]*Mutation{"a": {Source: "1", Total: 300, Tried: 60, Killed: 48, Survived: []string{"x.go:1 f: not (`a`)"}}, "b": {Source: "2", Total: 10, Tried: 10, Killed: 8}},
		Sources:  map[string]string{"a": "1", "b": "2"},
		Tests:    []string{"a TestCrash"},
	}
	for _, name := range CheckNames {
		r.Checks[name] = []string{}
	}
	e := &Evidence{
		Reviews:      []Review{{"2026-01-01", "first", 3, "R-1"}, {"2026-02-01", "second", 0, ""}, {"2026-03-01", "third", 0, ""}},
		RealUseSince: "2026-01-01", Checklist: Checklist{"LIST.md", "2026-04-01"},
		Operations: []Operation{{"delete", map[string]string{"crash": "a TestCrash", "disk full": "n/a: writes nothing", "drive missing": "a TestCrash", "cancel": "a TestCrash"}}},
	}
	return p, r, e, time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC) // 90 days
}

func TestLevels(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(*Project, *Results, *Evidence)
		want int
	}{
		{"everything met", func(*Project, *Results, *Evidence) {}, 4},
		{"no gate", func(p *Project, _ *Results, _ *Evidence) { p.Gate = "" }, 0},
		{"a finding", func(_ *Project, r *Results, _ *Evidence) { r.Checks["vet"] = []string{"x"} }, 0},
		{"a check that did not run", func(_ *Project, r *Results, _ *Evidence) { delete(r.Checks, "deadcode") }, 0},
		{"a function grew past its exception", func(_ *Project, r *Results, _ *Evidence) { r.Size.Over[0].Value = 31 }, 1},
		{"a long file", func(_ *Project, r *Results, _ *Evidence) {
			r.Size.Over = append(r.Size.Over, Over{"b/x.go", FileLines, 501})
		}, 1},
		{"total coverage", func(_ *Project, r *Results, _ *Evidence) { r.Coverage["c"] = Coverage{200, 114} }, 1},
		{"a critical package", func(_ *Project, r *Results, _ *Evidence) { r.Coverage["a"] = Coverage{100, 89} }, 1},
		{"a critical package without a result", func(_ *Project, r *Results, _ *Evidence) { delete(r.Coverage, "b") }, 1},
		{"the profile of the Mac is missing", func(_ *Project, r *Results, _ *Evidence) { r.Profiles = nil }, 1},
		{"mutants", func(_ *Project, r *Results, _ *Evidence) { r.Mutation["a"].Killed = 47 }, 2},
		{"mutants of old code", func(_ *Project, r *Results, _ *Evidence) { r.Sources["b"] = "3" }, 2},
		{"mutants that could not run", func(_ *Project, r *Results, _ *Evidence) { r.Mutation["b"].Error = "x" }, 2},
		{"no checks", func(_ *Project, r *Results, _ *Evidence) { r.Checks = nil }, 0},
		{"no mutants at all", func(_ *Project, r *Results, _ *Evidence) { r.Mutation = nil }, 2},
		{"a failure test that is gone", func(_ *Project, r *Results, _ *Evidence) { r.Tests = nil }, 2},
		{"no operations", func(_ *Project, _ *Results, e *Evidence) { e.Operations = nil }, 2},
		{"the last review found something", func(_ *Project, _ *Results, e *Evidence) { e.Reviews[2].Serious = 1 }, 2},
		{"no review", func(_ *Project, _ *Results, e *Evidence) { e.Reviews = nil }, 2},
		{"one clean review only", func(_ *Project, _ *Results, e *Evidence) { e.Reviews[1].Serious = 1 }, 3},
		{"the checklist", func(_ *Project, _ *Results, e *Evidence) { e.Checklist.Passed = "" }, 3},
		{"89 days", func(_ *Project, _ *Results, e *Evidence) { e.RealUseSince = "2026-01-02" }, 3},
		{"a defect in use", func(_ *Project, _ *Results, e *Evidence) { e.Defects = []Defect{{"2026-02-01", "x"}} }, 3},
		{"not in use", func(_ *Project, _ *Results, e *Evidence) { e.RealUseSince = "" }, 3},
	} {
		p, r, e, today := mature()
		c.do(p, r, e)
		if got := Level(Conditions(p, r, e, today)); got != c.want {
			t.Errorf("%s: level %d, want %d", c.name, got, c.want)
		}
	}
}

// The packages count by their number of mutants, not of those that were tried.
func TestScoreIsWeighted(t *testing.T) {
	p, r, _, _ := mature()
	r.Mutation["a"].Killed, r.Mutation["b"].Killed = 60, 0
	if got, missing := Score(p, r); got < 96.7 || got > 96.8 || missing != nil {
		t.Errorf("got %v, %v", got, missing)
	}
}

func TestReport(t *testing.T) {
	p, r, e, today := mature()
	r.Checks["vet"] = []string{"x.go:1: a|b"}
	r.Size.Over = append(r.Size.Over, Over{"b/x.go g", Lines, 130}, Over{"b/x.go h", Lines, 140})
	p.Exceptions = append(p.Exceptions, Exception{Over{"b/x.go i", Lines, 130}, "x"})
	r.Mutation["b"].Source = "old"
	r.Tests = nil
	text := Report("demo", p, r, e, today)
	for _, want := range []string{
		"**Level 0 (below Clean).**", "| 2 | Functions over 100 lines | 0 without a reason | 2 | **open** |",
		"0, and 1 with a reason", "| `a` | 90.0 % | 80 % | 60 of 300 |", "80 %, out of date",
		"| `b/x.go h` | 140 lines |\n| `b/x.go g` | 130 lines |", "- `b/x.go i` (lines)", "`a TestCrash` does not exist",
		"n/a: writes nothing", `a\|b`, "- `x.go:1 f: not ('a')`", "| 2026-01-01 | first | 3 | R-1 |",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
}

func TestSampleFollowsCodeAndTests(t *testing.T) {
	var all, moved []Mutant
	for i := range 50 {
		m := Mutant{ID: i + 1, File: "a.go", Func: "f", Line: i, What: strings.Repeat("x", i%25)} // each twice
		all = append(all, m)
		m.Line, m.ID = m.Line+100, m.ID+7
		moved = append(moved, m)
	}
	a, b := Sample(all, 10, "s"), Sample(moved, 10, "s")
	if len(a) != 10 || len(Sample(all, 99, "s")) != 50 {
		t.Fatalf("%d and %d mutants", len(a), len(Sample(all, 99, "s")))
	}
	if slices.Equal(a, Sample(all, 10, "other tests")) {
		t.Error("other tests get the same mutants")
	}
	for i := range a {
		if b[i].ID != a[i].ID+7 {
			t.Errorf("mutant %d: %v became %v", i, a[i], b[i])
		}
	}
}

// What is written where, on code with several mutants at one place.
func TestInstrument(t *testing.T) {
	src := `package p

const small = 1 < 2

func f(a, b int, ok bool) (int, error) {
	if !ok { // a comment
		return 0, errFirst
	}
	if a < b && ok {
		g(a)
		log.Print(a)
		panic("x")
	}
	for a++; a < 3; a++ {
		b = a
	}
	x := func() bool { return a == b }
	_ = x
	return a, nil
}
`
	var in Instrumenter
	out, err := in.File("p.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "p.go", out, 0); err != nil {
		t.Fatalf("%v in\n%s", err, out)
	}
	var got []string
	for _, m := range in.Mutants {
		got = append(got, m.String())
	}
	want := []string{
		"p.go:6 f: not (!ok)",
		"p.go:7 f: return nil for the error errFirst",
		"p.go:9 f: a < b && ok with ||",
		"p.go:9 f: a < b with <=",
		"p.go:9 f: not (a < b)",
		"p.go:10 f: without g(a)",
		"p.go:14 f: a < 3 with <=",
		"p.go:14 f: not (a < 3)",
		"p.go:15 f: without b = a",
		"p.go:17 f: not (a == b)",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s", strings.Join(got, "\n"))
	}
	if !strings.Contains(string(out), "const small = 1 < 2\n") {
		t.Error("a constant was changed")
	}

	if !in.DropAt("p.go", 10) || len(in.Usable()) != len(want)-1 || in.DropAt("p.go", 3) || in.DropAt("q.go", 10) {
		t.Errorf("dropped: %v", in.Drop)
	}
	in.Mutants = nil
	if out, _ = in.File("p.go", []byte(src)); !strings.Contains(string(out), "\n\t\tg(a)\n") {
		t.Errorf("the dropped mutant is still there:\n%s", out)
	}
	if _, err := in.File("p.go", []byte("package")); err == nil {
		t.Error("a broken file was accepted")
	}
}
