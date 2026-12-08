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
	"strings"
)

// Commands of later milestones (§17.2). They parse their arguments like the final version, so
// scripts and the PC side can rely on the syntax, and then exit 2 with the milestone (§17.3).

var (
	seqOrFileIDRE = regexp.MustCompile(`^([1-9][0-9]{0,15}|[0-9a-f]{64})$`)
	fileIDOnlyRE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func notYet(stderr io.Writer, cmd, milestone string) int {
	fmt.Fprintf(stderr, "tidysafe %s: not yet implemented (%s)\n", cmd, milestone)
	return exitUsage
}

func usageErr(stderr io.Writer, line string) int {
	fmt.Fprintln(stderr, "usage: "+line)
	return exitUsage
}

// laterCommand describes one not-yet-implemented command.
type laterCommand struct {
	usage     string
	milestone string
	flags     func(fs *flag.FlagSet) func() error // registers flags; returns a validator
	args      func(rest []string) error           // validates positional arguments
}

func noArgs(rest []string) error {
	if len(rest) != 0 {
		return fmt.Errorf("unexpected arguments %v", rest)
	}
	return nil
}

var laterCommands = map[string]laterCommand{
	"run": {
		usage: "tidysafe run --once [--dry-run] [--policy PATH]", milestone: "M1",
		flags: func(fs *flag.FlagSet) func() error {
			once := fs.Bool("once", false, "run one scan now")
			fs.Bool("dry-run", false, "decide but do not move")
			return func() error {
				if !*once {
					return fmt.Errorf("--once is required")
				}
				return nil
			}
		},
		args: noArgs,
	},
	"undo": {
		usage: "tidysafe undo [--policy PATH] <seq|file_id>", milestone: "M2",
		args: func(rest []string) error {
			if len(rest) != 1 || !seqOrFileIDRE.MatchString(rest[0]) {
				return fmt.Errorf("one seq or file_id is required")
			}
			return nil
		},
	},
	"retry": {
		usage: "tidysafe retry [--policy PATH] <file_id>", milestone: "M2",
		args: func(rest []string) error {
			if len(rest) != 1 || !fileIDOnlyRE.MatchString(rest[0]) {
				return fmt.Errorf("one file_id (64 hex characters) is required")
			}
			return nil
		},
	},
	"index-archive": {
		usage: "tidysafe index-archive [--limit N] [--rekey] [--policy PATH]", milestone: "M2",
		flags: func(fs *flag.FlagSet) func() error {
			limit := fs.Int("limit", 0, "hash at most N files")
			fs.Bool("rekey", false, "recompute IBAN sender keys")
			return func() error {
				if *limit < 0 {
					return fmt.Errorf("--limit must not be negative")
				}
				return nil
			}
		},
		args: noArgs,
	},
	"eval": {
		usage:     "tidysafe eval --testset DIR [--model NAME] [--thinking on|off] [--max-tokens N] [--no-rules] [--no-archive] [--json OUT] [--policy PATH]",
		milestone: "M4",
		flags: func(fs *flag.FlagSet) func() error {
			testset := fs.String("testset", "", "evaluation set directory")
			fs.String("model", "", "model to evaluate")
			thinking := fs.String("thinking", "", "on or off")
			maxTokens := fs.Int("max-tokens", 0, "override classification.llm.max_tokens")
			fs.Bool("no-rules", false, "skip the rule engine")
			fs.Bool("no-archive", false, "skip the archive match")
			fs.String("json", "", "write the report as JSON")
			return func() error {
				switch {
				case *testset == "":
					return fmt.Errorf("--testset is required")
				case *thinking != "" && *thinking != "on" && *thinking != "off":
					return fmt.Errorf("--thinking must be on or off")
				case *maxTokens < 0:
					return fmt.Errorf("--max-tokens must not be negative")
				}
				return nil
			}
		},
		args: noArgs,
	},
	"ingest": {
		usage: "tidysafe ingest [--policy PATH]", milestone: "M2",
		args: noArgs,
	},
}

// cmdLater parses a later command and reports its milestone.
func cmdLater(name string, args []string, stderr io.Writer) int {
	lc := laterCommands[name]
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var validate func() error
	if lc.flags != nil {
		validate = lc.flags(fs)
	}
	if fs.Lookup("policy") == nil { // every command that talks to the daemon needs the policy (C18)
		fs.String("policy", defaultPolicy, "policy file")
	}
	if err := fs.Parse(args); err != nil {
		return usageErr(stderr, lc.usage)
	}
	for _, a := range fs.Args() {
		if strings.HasPrefix(a, "-") {
			fmt.Fprintf(stderr, "tidysafe %s: options go before the arguments (%s)\n", name, a)
			return usageErr(stderr, lc.usage)
		}
	}
	if validate != nil {
		if err := validate(); err != nil {
			fmt.Fprintf(stderr, "tidysafe %s: %v\n", name, err)
			return usageErr(stderr, lc.usage)
		}
	}
	if err := lc.args(fs.Args()); err != nil {
		fmt.Fprintf(stderr, "tidysafe %s: %v\n", name, err)
		return usageErr(stderr, lc.usage)
	}
	return notYet(stderr, name, lc.milestone)
}

// cmdRules: `tidysafe rules check [--policy PATH] [FILE]` validates a rules file against the
// policy's categories (§7.2, §7.3 1–2). FILE defaults to rules_repo/rules.yaml.
func cmdRules(args []string, stdout, stderr io.Writer) int {
	const use = "tidysafe rules check [--policy PATH] [FILE]"
	if len(args) == 0 || args[0] != "check" {
		return usageErr(stderr, use)
	}
	fs := flag.NewFlagSet("rules check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	policy := fs.String("policy", defaultPolicy, "policy file")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 1 {
		return usageErr(stderr, use)
	}
	p, rc := loadPolicy(*policy, stderr, "rules check")
	if rc != exitOK {
		return rc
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
