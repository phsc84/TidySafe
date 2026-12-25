package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/phsc84/tidysafe/tools/quality/measure"
)

// plan is what prepare leaves for run: one package with its mutants.
type plan struct {
	Package string           `json:"package"`
	Source  string           `json:"source"`
	Total   int              `json:"total"`
	Mutants []measure.Mutant `json:"mutants"`
	Skip    []string         `json:"skip,omitempty"` // tests that cannot pass in the sandbox
}

const testBinary = "package.test.exe" // the name is good on every system

// prepare builds the tests of the critical packages with their mutants. It
// changes no file of the project and runs no test.
func prepare(args []string) error {
	var out, only string
	target := runtime.GOOS + "/" + runtime.GOARCH
	n := 150
	err := flags("prepare", args, func(fs *flag.FlagSet) {
		fs.StringVar(&out, "out", "", "folder for the test programs")
		fs.StringVar(&target, "target", target, "system they run on")
		fs.StringVar(&only, "only", "", "one critical package")
		fs.IntVar(&n, "n", n, "mutants per package")
	})
	if err != nil {
		return err
	}
	goos, goarch, ok := strings.Cut(target, "/")
	if out == "" || !ok {
		return errors.New("prepare needs -out DIR, and -target as GOOS/GOARCH")
	}
	if out, err = filepath.Abs(out); err != nil {
		return err
	}
	r, err := open()
	if err != nil {
		return err
	}
	env := []string{"GOOS=" + goos, "GOARCH=" + goarch, "CGO_ENABLED=0"}
	packages := r.project.Critical
	if only != "" {
		if !slices.Contains(packages, only) {
			return fmt.Errorf("%s is not a critical package", only)
		}
		packages = []string{only}
	}
	for _, pkg := range packages {
		dir := filepath.Join(out, strings.ReplaceAll(pkg, "/", "_"))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		p, err := r.build(pkg, env, dir, n)
		if err != nil {
			return fmt.Errorf("%s: %w", pkg, err)
		}
		if err := measure.WriteJSON(filepath.Join(dir, "plan.json"), p); err != nil {
			return err
		}
		fmt.Printf("%s: %d mutants, %d to try\n", pkg, p.Total, len(p.Mutants))
	}
	return nil
}

var compileError = regexp.MustCompile(`(?m)([^\s:/\\]+\.go):(\d+):`)

// build compiles the tests of pkg with its mutants. Mutants that do not
// compile are left out, until the rest does.
func (r *repo) build(pkg string, env []string, dir string, n int) (*plan, error) {
	out, err := output(r.root, env, "go", "list", "-json=Dir,Name,GoFiles", "./"+pkg)
	if err != nil {
		return nil, err
	}
	var info struct {
		Dir, Name string
		GoFiles   []string
	}
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		return nil, err
	}
	src, err := os.MkdirTemp("", "quality")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(src)

	var in measure.Instrumenter
	for {
		in.Mutants = nil
		replace := map[string]string{}
		for file, other := range r.project.Sandbox.Replace {
			replace[filepath.Join(r.root, filepath.FromSlash(file))] = filepath.Join(r.root, filepath.FromSlash(other))
		}
		write := func(name string, data []byte) error {
			replace[filepath.Join(info.Dir, name)] = filepath.Join(src, name)
			return os.WriteFile(filepath.Join(src, name), data, 0o600)
		}
		for _, name := range info.GoFiles {
			data, err := os.ReadFile(filepath.Join(info.Dir, name))
			if err != nil {
				return nil, err
			}
			if data, err = in.File(name, data); err != nil {
				return nil, err
			}
			if err := write(name, data); err != nil {
				return nil, err
			}
		}
		if err := write("quality_switch.go", []byte(measure.Switch(info.Name, len(in.Mutants)))); err != nil {
			return nil, err
		}
		overlay := filepath.Join(src, "overlay.json")
		if err := measure.WriteJSON(overlay, map[string]any{"Replace": replace}); err != nil {
			return nil, err
		}
		_, err := output(r.root, env, "go", "test", "-c", "-vet=off", "-gcflags=-e", "-overlay", overlay,
			"-o", filepath.Join(dir, testBinary), "./"+pkg)
		if err == nil {
			break
		}
		dropped := false
		for _, m := range compileError.FindAllStringSubmatch(err.Error(), -1) {
			line, _ := strconv.Atoi(m[2])
			dropped = in.DropAt(m[1], line) || dropped
		}
		if !dropped {
			return nil, err
		}
	}
	sum, err := sourceHash(info.Dir)
	if err != nil {
		return nil, err
	}
	usable := in.Usable()
	skip := slices.Sorted(maps.Keys(r.project.Sandbox.Skip))
	return &plan{pkg, sum, len(usable), measure.Sample(usable, n, sum), skip}, nil
}

// run runs what prepare built and writes result.json beside each plan.json.
func run(args []string) error {
	var dir string
	src := false
	jobs := max(1, runtime.NumCPU()/2)
	err := flags("run", args, func(fs *flag.FlagSet) {
		fs.StringVar(&dir, "dir", "", "folder of prepare")
		fs.BoolVar(&src, "src", false, "run each test in the folder of its package, for its testdata")
		fs.IntVar(&jobs, "j", jobs, "mutants at a time")
	})
	if err != nil {
		return err
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return err
	}
	if err := sandboxed(); err != nil {
		return err
	}
	plans, err := filepath.Glob(filepath.Join(dir, "*", "plan.json"))
	if err != nil || len(plans) == 0 {
		return fmt.Errorf("no plan.json below %s", dir)
	}
	root := ""
	if src {
		mod, err := output("", nil, "go", "env", "GOMOD")
		if err != nil {
			return err
		}
		root = filepath.Dir(strings.TrimSpace(mod))
	}
	for _, file := range plans {
		var p plan
		if err := measure.ReadJSON(file, &p); err != nil {
			return err
		}
		t := trial{program: filepath.Join(filepath.Dir(file), testBinary)}
		if src {
			t.dir = filepath.Join(root, p.Package)
		}
		start := time.Now()
		m := t.all(&p, jobs)
		if m.Error != "" {
			fmt.Printf("%s: %s\n", p.Package, m.Error)
		} else {
			fmt.Printf("%s: %d of %d noticed, %.0f s\n", p.Package, m.Killed, m.Tried, time.Since(start).Seconds())
		}
		if err := measure.WriteJSON(filepath.Join(filepath.Dir(file), "result.json"), map[string]*measure.Mutation{p.Package: m}); err != nil {
			return err
		}
	}
	return nil
}

// sandboxed refuses to run mutants where they could do harm. A mutant of code
// that deletes or moves files may delete or move the wrong ones, so it runs
// only on a GitHub runner, which is thrown away afterwards, or where the
// system forbids it to write outside its own folder.
func sandboxed() error {
	if os.Getenv("GITHUB_ACTIONS") == "true" && os.Getenv("RUNNER_ENVIRONMENT") == "github-hosted" {
		return nil
	}
	if runtime.GOOS != "darwin" {
		return errors.New("mutants run on a GitHub runner or in the sandbox of a Mac only: they could delete files here (SPEC-quality section 5.2)")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(home, ".quality-probe-")
	if err == nil {
		f.Close()
		os.Remove(f.Name())
		return errors.New("this is no sandbox: a file could be written to the home folder; nothing was run")
	}
	if !errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("cannot tell whether this is a sandbox: %w", err)
	}
	return nil
}

// trial runs one test program.
type trial struct {
	program string
	dir     string // "" for an empty folder each time
}

// all tries the mutants of p. First and last, each test runs alone without a
// mutant, as many at a time as mutants will. All must pass, or the result
// would count failures that have other reasons. The first time also shows
// which tests get to which mutant: only those run on it.
func (t trial) all(p *plan, jobs int) *measure.Mutation {
	m := &measure.Mutation{Source: p.Source, Total: p.Total, Tried: len(p.Mutants), Survived: []string{}}
	tests, err := t.tests(p.Skip)
	if err == nil {
		err = t.unchanged(tests, jobs)
	}
	if err != nil {
		m.Error = "the tests fail without a mutant: " + err.Error()
		return m
	}
	survived := make([]string, len(p.Mutants))
	each(len(p.Mutants), jobs, func(i int) {
		mutant := p.Mutants[i]
		var names []string
		limit := 5 * time.Second
		for _, test := range tests {
			if test.reaches[mutant.ID] {
				names = append(names, test.name)
				limit += 3 * test.took
			}
		}
		if len(names) == 0 {
			survived[i] = mutant.String() + " (no test gets there)"
		} else if _, err := t.once(names, mutant.ID, "", limit); err == nil {
			survived[i] = mutant.String()
		}
	})
	if err := t.unchanged(tests, jobs); err != nil {
		m.Error = "the tests fail without a mutant afterwards: " + err.Error()
		return m
	}
	for _, s := range survived {
		if s != "" {
			m.Survived = append(m.Survived, s)
		}
	}
	slices.Sort(m.Survived)
	m.Killed = m.Tried - len(m.Survived)
	return m
}

// test is a test of a package, with how long it takes and the mutants it
// gets to.
type test struct {
	name    string
	took    time.Duration
	reaches map[int]bool
}

func (t trial) tests(skip []string) ([]*test, error) {
	out, err := output(t.dir, nil, t.program, "-test.list=.")
	if err != nil {
		return nil, err
	}
	var tests []*test
	for name := range strings.FieldsSeq(out) {
		if !strings.HasPrefix(name, "Benchmark") && !slices.Contains(skip, name) {
			tests = append(tests, &test{name: name})
		}
	}
	return tests, nil
}

// unchanged runs each test alone without a mutant and notes what it reaches.
func (t trial) unchanged(tests []*test, jobs int) error {
	dir, err := os.MkdirTemp("", "hits")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	errs := make([]error, len(tests))
	each(len(tests), jobs, func(i int) {
		test := tests[i]
		hits := filepath.Join(dir, strconv.Itoa(i))
		if test.took, errs[i] = t.once([]string{test.name}, 0, hits, 10*time.Minute); errs[i] != nil {
			return
		}
		data, err := os.ReadFile(hits)
		if err != nil && !os.IsNotExist(err) { // no file: it reaches none
			errs[i] = err
			return
		}
		test.reaches = map[int]bool{}
		for id := range strings.FieldsSeq(string(data)) {
			n, _ := strconv.Atoi(id)
			test.reaches[n] = true
		}
	})
	for _, err := range errs {
		if err != nil {
			return err // one is enough to explain it
		}
	}
	return nil
}

// each calls f for 0 to n-1, jobs at a time.
func each(n, jobs int, f func(int)) {
	slots := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	for i := range n {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			f(i)
		})
	}
	wg.Wait()
}

// once runs the tests named with one mutant, 0 for none, and with a temporary
// folder of their own.
func (t trial) once(names []string, mutant int, hits string, limit time.Duration) (time.Duration, error) {
	tmp, err := os.MkdirTemp("", "q")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp) // what a mutant still holds open stays in the sandbox
	ctx, cancel := context.WithTimeout(context.Background(), limit+5*time.Second)
	defer cancel()
	// A name of its own: some tests look for other processes of their program.
	program := filepath.Join(filepath.Dir(t.program), filepath.Base(tmp)+".exe")
	if err := os.Link(t.program, program); err != nil {
		return 0, err
	}
	defer os.Remove(program)
	cmd := exec.CommandContext(ctx, program, "-test.run=^("+strings.Join(names, "|")+")$", "-test.failfast", "-test.count=1", "-test.timeout="+limit.String())
	cmd.Dir = t.dir
	if cmd.Dir == "" {
		cmd.Dir = tmp
	}
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "TMP="+tmp, "TEMP="+tmp, "QUALITY_HITS="+hits, "QUALITY_MUTANT="+strconv.Itoa(mutant))
	var log *os.File
	if mutant == 0 { // a mutant may write without end
		if log, err = os.Create(filepath.Join(tmp, "log")); err != nil {
			return 0, err
		}
		defer log.Close()
		cmd.Stdout, cmd.Stderr = log, log
	}
	start := time.Now()
	err = cmd.Run()
	took := time.Since(start)
	if err != nil && log != nil {
		data, _ := os.ReadFile(log.Name())
		err = fmt.Errorf("%w: %s", err, failure(string(data)))
	}
	return took, err
}

// failure picks the lines of a test log that say what failed.
func failure(log string) string {
	var out []string
	for line := range strings.Lines(log) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "--- FAIL") || strings.HasPrefix(line, "panic:") || strings.Contains(line, "_test.go:") {
			out = append(out, line)
		}
	}
	return strings.Join(out[:min(5, len(out))], " / ")
}
