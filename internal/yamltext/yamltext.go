// Package yamltext reads the errors of the YAML decoder: one text per problem, with its line in front, which
// is where the editors jump to (§14.5, C188).
package yamltext

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

// hasLineRE matches what our own UnmarshalYAML functions return: they name the line themselves.
var hasLineRE = regexp.MustCompile(`^line \d+: `)

// Problems returns what is wrong, each as "line N: message", or only the message if no line is known.
func Problems(err error) []string {
	var many *yaml.LoadErrors
	if errors.As(err, &many) {
		out := make([]string, len(many.Errors))
		for i, e := range many.Errors {
			out[i] = problem(e)
		}
		return out
	}
	var one *yaml.LoadError
	if errors.As(err, &one) {
		return []string{problem(one)}
	}
	return []string{strings.TrimPrefix(err.Error(), "yaml: ")}
}

func problem(e *yaml.LoadError) string {
	line := e.Mark.Line
	// An open quote or bracket is noticed further down; the user has to look where it begins. A block
	// begins at the top of the file or the group, which would not help.
	if e.ContextMark.Line > 0 && !strings.Contains(e.ContextMsg, "block") {
		line = e.ContextMark.Line
	}
	if line == 0 || hasLineRE.MatchString(e.Message) {
		return e.Message
	}
	return fmt.Sprintf("line %d: %s", line, e.Message)
}
