package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/phsc84/tidysafe/internal/control"
)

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
