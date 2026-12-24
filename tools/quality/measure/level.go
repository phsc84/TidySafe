package measure

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Targets of SPEC-quality sections 3 and 4, the same for all projects.
const (
	CriticalCoverage = 90
	TotalCoverage    = 75
	MutationScore    = 80
	DaysInUse        = 90
)

// Results is docs/quality/results.json: what the last measurement found.
type Results struct {
	Commit string `json:"commit"`
	Date   string `json:"date"`
	// Checks maps each tool check to its findings.
	Checks   map[string][]string  `json:"checks"`
	Size     Size                 `json:"size"`
	Coverage map[string]Coverage  `json:"coverage"`
	Profiles []string             `json:"profiles"`
	Mutation map[string]*Mutation `json:"mutation"`
	// Sources are the hashes of the critical packages. A mutation result
	// for another hash is out of date.
	Sources map[string]string `json:"sources"`
	// Tests are the tests that evidence.json names and that exist.
	Tests []string `json:"tests"`
}

// State is the state of a condition.
type State int

// The states of a Condition.
const (
	Missed  State = iota // measured, target not reached
	Unknown              // not measured, or out of date
	Met
)

// Condition is one row of the report.
type Condition struct {
	Level  int
	Name   string
	Target string
	Value  string
	State  State
}

// CheckNames are the tool checks of level 1, in the order of the report.
var CheckNames = []string{"gofmt", "vet", "staticcheck", "govulncheck", "deadcode", "tests"}

// Conditions rates the project. today is the date of the report.
func Conditions(p *Project, r *Results, e *Evidence, today time.Time) []Condition {
	var out []Condition
	for _, name := range CheckNames {
		c := Condition{1, "Findings of " + name, "0", "not measured", Unknown}
		if found, ok := r.Checks[name]; ok {
			c.Value, c.State = fmt.Sprint(len(found)), met(len(found) == 0)
		}
		out = append(out, c)
	}
	out = append(out, Condition{1, "Checks run before every merge", "yes", or(p.Gate, "no"), met(p.Gate != "")})

	open, _ := p.Unexcused(r.Size.Over)
	for _, m := range []struct{ measure, name string }{
		{Complexity, fmt.Sprintf("Functions with a complexity over %d", MaxComplexity)},
		{Lines, fmt.Sprintf("Functions over %d lines", MaxFunctionLines)},
		{FileLines, fmt.Sprintf("Files over %d lines", MaxFileLines)},
	} {
		n, all := countOf(open, m.measure), countOf(r.Size.Over, m.measure)
		value := fmt.Sprint(n)
		if all > n {
			value += fmt.Sprintf(", and %d with a reason", all-n)
		}
		c := Condition{2, m.name, "0 without a reason", value, met(n == 0)}
		if len(r.Checks) == 0 {
			c.Value, c.State = "not measured", Unknown
		}
		out = append(out, c)
	}
	out = append(out, coverage(p, r)...)
	out = append(out, mutation(p, r), failureTests(r, e))
	return append(out, maturity(e, today)...)
}

// coverage rates the total and the critical packages.
func coverage(p *Project, r *Results) []Condition {
	var total Coverage
	for pkg, c := range r.Coverage {
		if !Under(pkg, p.Support) && !Under(pkg, p.Skip) {
			total.Statements += c.Statements
			total.Reached += c.Reached
		}
	}
	enough := 0
	for _, pkg := range p.Critical {
		if c, ok := r.Coverage[pkg]; ok && c.Percent() >= CriticalCoverage {
			enough++
		}
	}
	all := Condition{2, "Test coverage of the program", fmt.Sprintf("%d %%", TotalCoverage),
		fmt.Sprintf("%.1f %%", total.Percent()), met(total.Percent() >= TotalCoverage)}
	critical := Condition{2, fmt.Sprintf("Critical packages with %d %% coverage", CriticalCoverage), "all",
		fmt.Sprintf("%d of %d", enough, len(p.Critical)), met(enough == len(p.Critical))}
	for _, name := range p.Profiles {
		if !slices.Contains(r.Profiles, name) {
			all.Value, all.State = all.Value+", without "+name, Unknown
			critical.Value, critical.State = critical.Value+", without "+name, Unknown
		}
	}
	if total.Statements == 0 {
		all.Value, all.State = "not measured", Unknown
		critical.Value, critical.State = "not measured", Unknown
	}
	return []Condition{all, critical}
}

// Score is the share of mutants the tests noticed, in percent. Each package
// counts by its number of mutants, whatever share of them was tried. missing
// are the critical packages without a current result.
func Score(p *Project, r *Results) (percent float64, missing []string) {
	var sum, weight float64
	for _, pkg := range p.Critical {
		m := r.Mutation[pkg]
		if m == nil || m.Error != "" || m.Source != r.Sources[pkg] {
			missing = append(missing, pkg)
		}
		if m == nil || m.Tried == 0 {
			continue
		}
		sum += float64(m.Total) * float64(m.Killed) / float64(m.Tried)
		weight += float64(m.Total)
	}
	if weight == 0 {
		return 0, missing
	}
	return 100 * sum / weight, missing
}

func mutation(p *Project, r *Results) Condition {
	c := Condition{3, "Deliberate bugs that the tests of the critical packages notice", fmt.Sprintf("%d %%", MutationScore), "not measured", Unknown}
	percent, missing := Score(p, r)
	switch {
	case len(missing) == 0:
		c.Value, c.State = fmt.Sprintf("%.1f %%", percent), met(percent >= MutationScore)
	case percent > 0:
		c.Value = fmt.Sprintf("%.1f %%, %d packages missing or out of date", percent, len(missing))
	}
	return c
}

func failureTests(r *Results, e *Evidence) Condition {
	tested, needed := 0, 0
	for _, op := range e.Operations {
		for _, f := range Failures {
			needed++
			if t := op.Tests[f]; strings.HasPrefix(t, "n/a: ") || slices.Contains(r.Tests, t) {
				tested++
			}
		}
	}
	return Condition{3, "Failures with a test, for each operation that changes files", "all",
		fmt.Sprintf("%d of %d", tested, needed), met(needed > 0 && tested == needed)}
}

// maturity rates the reviews, the manual test and the real use.
func maturity(e *Evidence, today time.Time) []Condition {
	clean := 0
	for _, rev := range slices.Backward(e.Reviews) {
		if rev.Serious > 0 {
			break
		}
		clean++
	}
	last := "no full review yet"
	if n := len(e.Reviews); n > 0 {
		last = fmt.Sprintf("%d (%s)", e.Reviews[n-1].Serious, e.Reviews[n-1].Date)
	}
	use := Condition{4, "Days of real use without a serious defect", fmt.Sprint(DaysInUse), "not in use", Missed}
	since := e.RealUseSince
	for _, d := range e.Defects {
		since = max(since, d.Date)
	}
	if t, err := time.Parse(time.DateOnly, since); err == nil {
		days := int(today.Sub(t).Hours() / 24)
		use.Value, use.State = fmt.Sprint(days), met(days >= DaysInUse)
	}
	return []Condition{
		{3, "Serious defects in the last full review", "0", last, met(clean > 0)},
		{4, "Full reviews in a row without a serious defect", "2", fmt.Sprint(clean), met(clean >= 2)},
		{4, "Manual checklist passed", "yes", or(e.Checklist.Passed, "no"), met(e.Checklist.Passed != "")},
		use,
	}
}

// Level is the highest level whose conditions, and those of all levels
// below, are met; 0 if level 1 is not reached.
func Level(conditions []Condition) int {
	level := 4
	for _, c := range conditions {
		if c.State != Met {
			level = min(level, c.Level-1)
		}
	}
	return level
}

func met(ok bool) State {
	if ok {
		return Met
	}
	return Missed
}

func or(s, empty string) string {
	if s == "" {
		return empty
	}
	return s
}

func countOf(list []Over, measure string) int {
	n := 0
	for _, o := range list {
		if o.Measure == measure {
			n++
		}
	}
	return n
}
