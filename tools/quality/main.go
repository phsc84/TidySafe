// Command quality measures the quality of the code and the maturity of the
// program, and writes the level it has reached to docs/quality/REPORT.md.
// docs/SPEC-quality.md says what is measured and why.
//
// It is the same in RestoreSafe, TidySafe and DeskSafe, and uses the
// standard library only; a change to one copy is made to the others.
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/tools/quality/measure"
)

const usage = `Usage: go run ./tools/quality <command> [flags]

  check     run the tool checks and the tests, write results and report
              -profile NAME=FILE   add the coverage profile of another system
  guard     fail if code went above a size limit since the last results
  prepare   build the tests of the critical packages with their mutants
              -out DIR [-target GOOS/GOARCH] [-only PACKAGE] [-n 150]
  run       run what prepare built; only in a sandbox (SPEC-quality 5.2)
              -dir DIR [-src] [-j N]
  merge     take over the result files of run:  merge FILE_OR_FOLDER...
  report    write the report again from the files in docs/quality
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	commands := map[string]func([]string) error{
		"check": check, "guard": guard, "prepare": prepare, "run": run, "merge": merge,
		"report": func([]string) error { return update(func(*repo) error { return nil }) },
	}
	command, ok := commands[os.Args[1]]
	if !ok {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err := command(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "quality:", err)
		os.Exit(1)
	}
}

// repo is the project the tool runs in.
type repo struct {
	root, module string
	project      measure.Project
	evidence     measure.Evidence
	results      measure.Results
}

func (r *repo) path(name string) string { return filepath.Join(r.root, "docs", "quality", name) }

func open() (*repo, error) {
	mod, err := output("", nil, "go", "env", "GOMOD")
	if err != nil {
		return nil, err
	}
	r := &repo{root: filepath.Dir(strings.TrimSpace(mod))}
	name, err := output(r.root, nil, "go", "list", "-m")
	if err != nil {
		return nil, err
	}
	r.module = strings.TrimSpace(name)
	if err := measure.ReadJSON(r.path("project.json"), &r.project); err != nil {
		return nil, err
	}
	if err := measure.ReadJSON(r.path("evidence.json"), &r.evidence); err != nil {
		return nil, err
	}
	// Without results, this is the first measurement.
	if err := measure.ReadJSON(r.path("results.json"), &r.results); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if bad := r.project.Check(); len(bad) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(bad, "; "))
	}
	return r, nil
}

// update opens the project, lets change work on it, and writes the results
// and the report.
func update(change func(*repo) error) error {
	r, err := open()
	if err != nil {
		return err
	}
	if err := change(r); err != nil {
		return err
	}
	if err := measure.WriteJSON(r.path("results.json"), &r.results); err != nil {
		return err
	}
	name := r.module[strings.LastIndex(r.module, "/")+1:]
	now := time.Now()
	text := measure.Report(name, &r.project, &r.results, &r.evidence, now)
	if err := os.WriteFile(r.path("REPORT.md"), []byte(text), 0o644); err != nil {
		return err
	}
	conditions := measure.Conditions(&r.project, &r.results, &r.evidence, now)
	for _, c := range conditions {
		state := [...]string{"OPEN", "?", "ok"}[c.State]
		fmt.Printf("%-4s %d  %-62s %s (target: %s)\n", state, c.Level, c.Name, c.Value, c.Target)
	}
	fmt.Printf("\nLevel %d. Report: docs/quality/REPORT.md\n", measure.Level(conditions))
	return nil
}

// guard compares the size limits with the last results.
func guard(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("guard takes no arguments")
	}
	r, err := open()
	if err != nil {
		return err
	}
	now, err := r.size()
	if err != nil {
		return err
	}
	worse := r.project.Worse(r.results.Size.Over, now.Over)
	for _, o := range worse {
		fmt.Printf("%s: %s %d\n", o.Name, o.Measure, o.Value)
	}
	if len(worse) > 0 {
		return fmt.Errorf("%d places went above a limit or further above it; make them smaller, or give a reason in docs/quality/project.json (SPEC-quality section 3)", len(worse))
	}
	fmt.Println("No function or file went above a limit.")
	return nil
}

func merge(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("merge needs the result files, or their folder")
	}
	return update(func(r *repo) error {
		if r.results.Mutation == nil {
			r.results.Mutation = map[string]*measure.Mutation{}
		}
		files, err := resultFiles(args)
		if err != nil {
			return err
		}
		for _, file := range files {
			var res map[string]*measure.Mutation
			if err := measure.ReadJSON(file, &res); err != nil {
				return err
			}
			for pkg, m := range res {
				if !measure.Under(pkg, r.project.Critical) {
					return fmt.Errorf("%s: %s is not a critical package", file, pkg)
				}
				r.results.Mutation[pkg] = m
			}
		}
		return nil
	})
}

// resultFiles returns the files named, and all result.json below the folders.
func resultFiles(args []string) ([]string, error) {
	var out []string
	for _, arg := range args {
		err := filepath.WalkDir(arg, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && (path == arg || d.Name() == "result.json") {
				out = append(out, path)
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no result.json found")
	}
	return out, nil
}

// output runs a command and returns what it prints; env is added to the
// environment. On failure the error says what the command said.
func output(dir string, env []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), env...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, stderr.String())
	}
	return string(out), err
}

func flags(name string, args []string, define func(*flag.FlagSet)) error {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	define(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%s: unexpected argument %q", name, fs.Arg(0))
	}
	return nil
}
