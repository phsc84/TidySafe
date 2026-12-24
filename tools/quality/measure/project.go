package measure

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

// Project is docs/quality/project.json: what differs between the projects.
type Project struct {
	// Gate says what runs the tool checks before a change is merged.
	Gate string `json:"gate"`
	// Targets are the systems the program is built for, as "goos/goarch".
	Targets []string `json:"targets"`
	// Tools maps staticcheck, govulncheck and deadcode to "path@version",
	// or to "go tool" where go.mod pins the version.
	Tools map[string]string `json:"tools"`
	// Skip are folders that are not measured, Support are folders whose
	// coverage does not count: tests and tools, not the program.
	Skip    []string `json:"skip"`
	Support []string `json:"support"`
	// Critical are the packages that can lose, overwrite or expose data.
	Critical []string `json:"critical"`
	// DeadcodeAllowed is a regular expression on "file function".
	DeadcodeAllowed string `json:"deadcodeAllowed,omitempty"`
	// Profiles names the coverage profiles needed besides that of this PC.
	Profiles   []string    `json:"profiles,omitempty"`
	Sandbox    Sandbox     `json:"sandbox,omitzero"`
	Exceptions []Exception `json:"exceptions"`
}

// Sandbox is what the test programs with mutants need to run in a sandbox. It
// changes nothing in the program itself.
type Sandbox struct {
	// Replace maps a source file to the one that is compiled in its place.
	Replace map[string]string `json:"replace,omitempty"`
	// Skip maps a test that cannot pass there to the reason. A mutant that
	// only such a test would notice counts as not noticed.
	Skip map[string]string `json:"skip,omitempty"`
}

// Exception allows one function or file to stay above a limit, up to Value.
type Exception struct {
	Over
	Reason string `json:"reason"`
}

// Evidence is docs/quality/evidence.json: what no tool can measure.
type Evidence struct {
	// Reviews are the full reviews, the oldest first.
	Reviews []Review `json:"reviews"`
	// RealUseSince is the date from which the program is used with real
	// data, "" before that. Defects are the serious ones since then.
	RealUseSince string    `json:"realUseSince"`
	Defects      []Defect  `json:"defects"`
	Checklist    Checklist `json:"checklist"`
	// Operations are those that change files of the user.
	Operations []Operation `json:"operations"`
}

// Review is a review of all critical packages.
type Review struct {
	Date    string `json:"date"`
	What    string `json:"what"`
	Serious int    `json:"serious"`
	Items   string `json:"items"`
}

// Defect is a serious defect found in use.
type Defect struct {
	Date string `json:"date"`
	What string `json:"what"`
}

// Checklist is the manual test. Passed is the date on which all of it
// passed, "" before that.
type Checklist struct {
	File   string `json:"file"`
	Passed string `json:"passed"`
}

// Failures are the failures each Operation has a test for.
var Failures = []string{"crash", "disk full", "drive missing", "cancel"}

// Operation changes files of the user. Tests maps each of Failures to a test
// ("internal/x TestY"), to "n/a: reason", or to "" while there is none.
type Operation struct {
	Name  string            `json:"name"`
	Tests map[string]string `json:"tests"`
}

// ReadJSON reads path into v and refuses fields v does not have.
func ReadJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// WriteJSON writes v to path, indented.
func WriteJSON(path string, v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

// Under reports whether path is one of dirs or below one.
func Under(path string, dirs []string) bool {
	return slices.ContainsFunc(dirs, func(d string) bool {
		return path == d || strings.HasPrefix(path, d+"/")
	})
}

// Check returns what is wrong with the project's own data.
func (p *Project) Check() []string {
	var bad []string
	for _, e := range p.Exceptions {
		if strings.TrimSpace(e.Reason) == "" {
			bad = append(bad, "exception without a reason: "+e.Name)
		}
	}
	for test, reason := range p.Sandbox.Skip {
		if strings.TrimSpace(reason) == "" {
			bad = append(bad, "test skipped in the sandbox without a reason: "+test)
		}
	}
	if len(p.Critical) == 0 || len(p.Targets) == 0 {
		bad = append(bad, "project.json names no critical packages or no targets")
	}
	return bad
}

// Unexcused returns what no exception covers, and the exceptions that are no
// longer needed.
func (p *Project) Unexcused(over []Over) (open []Over, stale []Exception) {
	covers := func(e Exception, o Over) bool { return e.Name == o.Name && e.Measure == o.Measure }
	for _, o := range over {
		if !slices.ContainsFunc(p.Exceptions, func(e Exception) bool { return covers(e, o) && o.Value <= e.Value }) {
			open = append(open, o)
		}
	}
	for _, e := range p.Exceptions {
		if !slices.ContainsFunc(over, func(o Over) bool { return covers(e, o) }) {
			stale = append(stale, e)
		}
	}
	return open, stale
}

// Worse compares with the last results: what is above a limit now, has no
// exception, and was not there or was smaller.
func (p *Project) Worse(before, now []Over) []Over {
	open, _ := p.Unexcused(now)
	return slices.DeleteFunc(open, func(o Over) bool {
		return slices.ContainsFunc(before, func(b Over) bool {
			return b.Name == o.Name && b.Measure == o.Measure && o.Value <= b.Value
		})
	})
}
