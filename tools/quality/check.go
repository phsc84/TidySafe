package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/phsc84/tidysafe/tools/quality/measure"
)

// check runs everything that needs no sandbox. The mutation results stay.
func check(args []string) error {
	profiles := map[string]string{}
	err := flags("check", args, func(fs *flag.FlagSet) {
		fs.Func("profile", "NAME=FILE: coverage profile of another system", func(s string) error {
			name, file, ok := strings.Cut(s, "=")
			if !ok {
				return errors.New("want NAME=FILE")
			}
			abs, err := filepath.Abs(file)
			profiles[name] = abs
			return err
		})
	})
	if err != nil {
		return err
	}
	return update(func(r *repo) error { return r.measure(profiles) })
}

func (r *repo) measure(profiles map[string]string) error {
	res := &r.results
	var err error
	if res.Size, err = r.size(); err != nil {
		return err
	}
	if res.Commit, err = r.commit(); err != nil {
		return err
	}
	res.Date = time.Now().Format(time.DateOnly)
	if res.Sources, err = r.sources(); err != nil {
		return err
	}
	if res.Tests, err = r.tests(); err != nil {
		return err
	}
	if res.Checks, err = r.tools(); err != nil {
		return err
	}
	return r.coverage(profiles)
}

// commit names the commit, with a mark if other files were changed since.
func (r *repo) commit() (string, error) {
	id, err := output(r.root, nil, "git", "rev-parse", "--short=7", "HEAD")
	if err != nil {
		return "", err
	}
	changed, err := output(r.root, nil, "git", "status", "--porcelain", "--", ".", ":!docs/quality")
	if err != nil {
		return "", err
	}
	id = strings.TrimSpace(id)
	if changed != "" {
		id += " with changes"
	}
	return id, nil
}

// goFiles lists the Go files Git knows, with / in the paths.
func (r *repo) goFiles() ([]string, error) {
	out, err := output(r.root, nil, "git", "ls-files", "--cached", "--others", "--exclude-standard", "*.go")
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(strings.Fields(out), func(f string) bool {
		_, err := os.Stat(filepath.Join(r.root, f))
		return err != nil || measure.Under(f, r.project.Skip)
	}), nil
}

// size measures the functions and files outside tests and generated code.
func (r *repo) size() (measure.Size, error) {
	s := measure.Size{Over: []measure.Over{}}
	files, err := r.goFiles()
	if err != nil {
		return s, err
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(r.root, name), nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return s, err
		}
		if !ast.IsGenerated(f) {
			s.Add(fset, name, f)
		}
	}
	return s, nil
}

// sources hashes the Go files of each critical package, tests included. The
// line endings do not count, as they depend on the checkout.
func (r *repo) sources() (map[string]string, error) {
	out := map[string]string{}
	for _, pkg := range r.project.Critical {
		sum, err := sourceHash(filepath.Join(r.root, pkg))
		if err != nil {
			return nil, err
		}
		out[pkg] = sum
	}
	return out, nil
}

func sourceHash(dir string) (string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", fmt.Errorf("no Go files in %s", dir)
	}
	h := sha256.New()
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\n%s\n", filepath.Base(f), strings.ReplaceAll(string(data), "\r\n", "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

var testFunc = regexp.MustCompile(`(?m)^func (Test\w+)\(`)

// tests returns the tests evidence.json names, as far as they exist.
func (r *repo) tests() ([]string, error) {
	named := map[string]bool{}
	for _, op := range r.evidence.Operations {
		for _, t := range op.Tests {
			named[t] = true
		}
	}
	files, err := r.goFiles()
	if err != nil {
		return nil, err
	}
	found := []string{}
	for _, name := range files {
		if !strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(r.root, name))
		if err != nil {
			return nil, err
		}
		pkg := name[:strings.LastIndex(name, "/")+1]
		for _, m := range testFunc.FindAllSubmatch(data, -1) {
			if t := strings.TrimSuffix(pkg, "/") + " " + string(m[1]); named[t] {
				found = append(found, t)
			}
		}
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

// tools runs the static checks, four at a time.
func (r *repo) tools() (map[string][]string, error) {
	type job struct {
		name, target string
		findings     []string
		err          error
	}
	jobs := []*job{{name: "gofmt"}}
	for _, target := range r.project.Targets {
		for _, name := range []string{"vet", "staticcheck", "govulncheck", "deadcode"} {
			jobs = append(jobs, &job{name: name, target: target})
		}
	}
	bin := map[string][]string{"gofmt": {"gofmt", "-l", "."}, "vet": {"go", "vet", "./..."}}
	for _, name := range []string{"staticcheck", "govulncheck", "deadcode"} {
		cmd, err := r.tool(name)
		if err != nil {
			return nil, err
		}
		bin[name] = append(cmd, "./...")
	}
	bin["deadcode"] = slices.Insert(bin["deadcode"], len(bin["deadcode"])-1, "-test")

	slots := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			start := time.Now()
			j.findings, j.err = r.findings(j.name, j.target, bin[j.name])
			fmt.Printf("%s %s: %d findings, %.0f s\n", j.name, j.target, len(j.findings), time.Since(start).Seconds())
		})
	}
	wg.Wait()

	out := map[string][]string{}
	var dead [][]string
	for _, j := range jobs {
		if j.err != nil {
			return nil, j.err
		}
		if j.name == "deadcode" {
			dead = append(dead, j.findings)
			continue
		}
		out[j.name] = append(append([]string{}, out[j.name]...), j.findings...)
	}
	var err error
	out["deadcode"], err = measure.Dead(dead, r.project.DeadcodeAllowed)
	return out, err
}

// findings runs one check for one system and returns the lines it reports.
func (r *repo) findings(name, target string, command []string) ([]string, error) {
	env := []string{"CGO_ENABLED=0"}
	if goos, goarch, ok := strings.Cut(target, "/"); ok {
		env = append(env, "GOOS="+goos, "GOARCH="+goarch)
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir, cmd.Env = r.root, append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	var lines []string
	for line := range strings.Lines(string(out)) {
		if line = strings.TrimSpace(line); line != "" && (name != "govulncheck" || strings.HasPrefix(line, "Vulnerability #")) {
			lines = append(lines, line)
		}
	}
	if err != nil && len(lines) == 0 {
		return nil, fmt.Errorf("%s %s: %w\n%s", name, target, err, out)
	}
	if err == nil && (name == "vet" || name == "govulncheck") {
		lines = nil // nothing found; what it says is about downloads
	}
	return lines, nil
}

// tool returns the command of a tool, which it installs in the version of
// project.json if it is not there yet, apart from the user's own tools.
func (r *repo) tool(name string) ([]string, error) {
	from := r.project.Tools[name]
	if from == "go tool" {
		out, err := output(r.root, nil, "go", "tool", "-n", name)
		return []string{strings.TrimSpace(out)}, err
	}
	_, version, ok := strings.Cut(from, "@v")
	if !ok {
		return nil, fmt.Errorf("project.json: tool %s has no version", name)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(cache, "quality-tools", name+"-"+version)
	exe, err := exec.LookPath(filepath.Join(dir, name))
	if err != nil {
		fmt.Println("installing", from)
		if _, err := output(r.root, []string{"GOBIN=" + dir, "GOFLAGS="}, "go", "install", from); err != nil {
			return nil, err
		}
		exe, err = exec.LookPath(filepath.Join(dir, name))
	}
	return []string{exe}, err
}

// coverage runs the tests and reads the profiles.
func (r *repo) coverage(others map[string]string) error {
	dir, err := os.MkdirTemp("", "quality")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	profile := filepath.Join(dir, "cover.out")
	cmd := exec.Command("go", "test", "-count=1", "-coverprofile="+profile, "./...")
	cmd.Dir, cmd.Env = r.root, append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	failed := []string{}
	for line := range strings.Lines(string(out)) {
		if strings.HasPrefix(line, "FAIL\t") || strings.HasPrefix(strings.TrimSpace(line), "--- FAIL") {
			failed = append(failed, strings.TrimSpace(line))
		}
	}
	if err != nil && len(failed) == 0 {
		return fmt.Errorf("go test: %w\n%s", err, out)
	}
	if err != nil {
		fmt.Printf("%s", out)
	}
	r.results.Checks["tests"] = failed

	all := measure.Profile{}
	r.results.Profiles = nil
	files := map[string]string{"": profile}
	for name, file := range others {
		files[name] = file
		r.results.Profiles = append(r.results.Profiles, name)
	}
	slices.Sort(r.results.Profiles)
	for _, file := range files {
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		err = all.Read(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
	}
	r.results.Coverage = all.Packages(r.module)
	return nil
}
