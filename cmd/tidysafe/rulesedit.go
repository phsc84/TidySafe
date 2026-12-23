package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// rulesCheckJSON checks {text} from stdin as `rules put` would, and saves nothing (§17.2, C136): Check
// in the editor of the PC app. The daemon need not run.
func rulesCheckJSON(p *config.Policy, stdin io.Reader, stdout, stderr io.Writer) int {
	var in struct {
		Text string `json:"text"`
	}
	dec := json.NewDecoder(io.LimitReader(stdin, control.MaxRequestBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		fmt.Fprintf(stderr, "tidysafe rules check: JSON with text is expected on stdin: %v\n", err)
		return exitUsage
	}
	c := pipeline.CheckRulesText(p, pipeline.NormalizeRulesText(in.Text))
	if c.Problems == nil {
		c.Problems = []pipeline.RulesProblem{}
	}
	return printJSON(stdout, struct {
		Problems []pipeline.RulesProblem `json:"problems"`
		Rules    int                     `json:"rules"`
		NextID   string                  `json:"next_id"`
	}{c.Problems, c.Rules, c.NextID})
}

// cmdRulesEdit: `tidysafe rules get` prints the rules in force as JSON {text, version, next_id};
// `rules put` reads JSON {text, version} from stdin and prints the result (§17.2, C132). The PC app
// runs both for Edit rules…; the daemon checks, saves and records.
func cmdRulesEdit(verb string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fl, policy := newFlags("rules "+verb, stderr)
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 {
		return usageErr(stderr, "tidysafe rules "+verb+" [--policy PATH]")
	}
	cmd, in := "rules_read", any(nil)
	if verb == "put" {
		var a control.RulesSaveArgs
		dec := json.NewDecoder(io.LimitReader(stdin, control.MaxRequestBytes))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&a); err != nil {
			fmt.Fprintf(stderr, "tidysafe rules put: JSON with text and version is expected on stdin: %v\n", err)
			return exitUsage
		}
		cmd, in = "rules_save", a
	}
	p, rc := loadPolicy(*policy, stderr, "rules "+verb)
	if rc != exitOK {
		return rc
	}
	res, rc := call(p, cmd, in, stderr)
	if rc != exitOK {
		return rc
	}
	fmt.Fprintln(stdout, string(res))
	return exitOK
}
