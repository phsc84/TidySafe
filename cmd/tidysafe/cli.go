package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/rules"
)

var (
	seqOrFileIDRE = regexp.MustCompile(`^([1-9][0-9]{0,15}|[0-9a-f]{64})$`)
	fileIDOnlyRE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func usageErr(stderr io.Writer, line string) int {
	fmt.Fprintln(stderr, "usage: "+line)
	return exitUsage
}

// cmdRules: `tidysafe rules check [--policy PATH] [FILE]` validates a rules file against the
// policy's categories (§7.2, §7.3 1–2). FILE defaults to rules_repo/rules.yaml.
func cmdRules(args []string, stdout, stderr io.Writer) int {
	const use = "tidysafe rules check [--policy PATH] [FILE | --json] | rules get | rules put"
	if len(args) > 0 && (args[0] == "get" || args[0] == "put") {
		return cmdRulesEdit(args[0], args[1:], os.Stdin, stdout, stderr)
	}
	if len(args) == 0 || args[0] != "check" {
		return usageErr(stderr, use)
	}
	fs := flag.NewFlagSet("rules check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	policy := fs.String("policy", defaultPolicy, "policy file")
	asJSON := fs.Bool("json", false, "check the text on stdin, for the PC app")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 1 || *asJSON && fs.NArg() > 0 {
		return usageErr(stderr, use)
	}
	p, rc := loadPolicy(*policy, stderr, "rules check")
	if rc != exitOK {
		return rc
	}
	if *asJSON {
		return rulesCheckJSON(p, os.Stdin, stdout, stderr)
	}
	path := filepath.Join(p.Paths.RulesRepo, "rules.yaml")
	if fs.NArg() == 1 {
		path = fs.Arg(0)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe rules check: %v\n", err)
		return exitError
	}
	c, err := rules.Parse(data, categorySet(p))
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe rules check: %s: %v\n", path, err)
		return exitError
	}
	enabled := 0
	for _, r := range c.File.Rules {
		if *r.Enabled {
			enabled++
		}
	}
	fmt.Fprintf(stdout, "OK: %s has %d rules (%d enabled)\n", path, len(c.File.Rules), enabled)
	return exitOK
}

func categorySet(p *config.Policy) map[string]bool {
	m := map[string]bool{}
	for id := range p.Categories {
		m[id] = true
	}
	return m
}

// cmdInternalExec is the hidden tool runner of §9.1 (`internal-exec --cpu S --fsize B --nofile N
// -- TOOL ARGS`): it sets the rlimits and execs the tool; it only returns on an error.
func cmdInternalExec(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("internal-exec", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cpu := fs.Int("cpu", 0, "")
	fsize := fs.Int64("fsize", 0, "")
	nofile := fs.Int("nofile", 0, "")
	if err := fs.Parse(args); err != nil || fs.NArg() == 0 || *cpu < 0 || *fsize < 0 || *nofile < 0 {
		return usageErr(stderr, "tidysafe internal-exec --cpu SEC --fsize BYTES --nofile N -- TOOL [ARGS...]")
	}
	rest := fs.Args()
	err := extract.ExecWithLimits(*cpu, *fsize, *nofile, rest[0], rest[1:])
	fmt.Fprintf(stderr, "tidysafe internal-exec: %v\n", err)
	return exitError
}
