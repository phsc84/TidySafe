package measure

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

var levelNames = []string{"0 (below Clean)", "1 (Clean)", "2 (Maintainable)", "3 (Proven)", "4 (Mature)"}

// report collects the lines of REPORT.md.
type report struct{ strings.Builder }

func (b *report) line(format string, args ...any) { fmt.Fprintf(b, format+"\n", args...) }

// Report returns the text of docs/quality/REPORT.md.
func Report(name string, p *Project, r *Results, e *Evidence, today time.Time) string {
	var b report
	conditions := Conditions(p, r, e, today)

	b.line("# %s: quality report\n", name)
	b.line("Written by `go run ./tools/quality` from the files beside it; do not edit it. [SPEC-quality.md](../SPEC-quality.md) says what the measures and levels mean.\n")
	b.line("**Level %s.** The goal is level 3. Measured %s at `%s`.\n", levelNames[Level(conditions)], r.Date, r.Commit)
	b.line("## Conditions\n")
	b.line("| Level | Condition | Target | Now | State |\n|---|---|---|---|---|")
	for _, c := range conditions {
		b.line("| %d | %s | %s | %s | %s |", c.Level, c.Name, c.Target, cell(c.Value), [...]string{"**open**", "**unknown**", "met"}[c.State])
	}
	b.critical(p, r)
	b.sizes(p, r)
	b.evidence(r, e)
	b.findings(r)
	return b.String()
}

func (b *report) critical(p *Project, r *Results) {
	b.line("\n## Critical packages\n")
	b.line("Only a package's own tests count. A mutant is a deliberate bug.\n")
	b.line("| Package | Coverage | Mutants noticed | Tried |\n|---|---|---|---|")
	for _, pkg := range p.Critical {
		cover := "not measured"
		if c, ok := r.Coverage[pkg]; ok {
			cover = fmt.Sprintf("%.1f %%", c.Percent())
		}
		noticed, tried := mutationCells(r.Mutation[pkg], r.Sources[pkg])
		b.line("| `%s` | %s | %s | %s |", pkg, cover, noticed, tried)
	}
}

func (b *report) sizes(p *Project, r *Results) {
	open, stale := p.Unexcused(r.Size.Over)
	b.line("\n## Above a size limit, without a reason\n")
	b.line("Measured: %d files, %d functions.\n", r.Size.Files, r.Size.Functions)
	if len(open) == 0 {
		b.line("None.")
	} else {
		b.line("| Where | Value |\n|---|---|")
	}
	slices.SortStableFunc(open, func(x, y Over) int {
		if c := strings.Compare(x.Measure, y.Measure); c != 0 {
			return c
		}
		return y.Value - x.Value
	})
	unit := map[string]string{Complexity: "complexity", Lines: "lines", FileLines: "lines in the file"}
	for _, o := range open {
		b.line("| `%s` | %d %s |", o.Name, o.Value, unit[o.Measure])
	}
	for i, s := range stale {
		if i == 0 {
			b.line("\nExceptions in `project.json` that are no longer needed:\n")
		}
		b.line("- `%s` (%s)", s.Name, s.Measure)
	}
}

func (b *report) evidence(r *Results, e *Evidence) {
	b.line("\n## Failure tests\n")
	b.line("| Operation | %s |\n|---|%s", strings.Join(Failures, " | "), strings.Repeat("---|", len(Failures)))
	for _, op := range e.Operations {
		row := "| " + op.Name + " |"
		for _, f := range Failures {
			row += " " + failureCell(op.Tests[f], r.Tests) + " |"
		}
		b.line("%s", row)
	}
	b.line("\n## Full reviews\n")
	b.line("| Date | Review | Serious defects | Items |\n|---|---|---|---|")
	for _, rev := range e.Reviews {
		b.line("| %s | %s | %d | %s |", rev.Date, cell(rev.What), rev.Serious, cell(rev.Items))
	}
}

// findings lists what the tool checks found, and the mutants nobody noticed.
func (b *report) findings(r *Results) {
	for _, name := range CheckNames {
		for i, f := range r.Checks[name] {
			if i == 0 {
				b.line("\n## Findings of %s\n", name)
			}
			b.line("- `%s`", cell(f))
		}
	}
	b.line("\n## Mutants no test noticed\n")
	b.line("After each of these changes all tests of the package still passed. Some change nothing that matters; the others show what a test is missing.")
	for _, pkg := range slices.Sorted(maps.Keys(r.Mutation)) {
		survived := r.Mutation[pkg].Survived
		if len(survived) == 0 {
			continue
		}
		b.line("\n<details><summary>%s: %d</summary>\n", pkg, len(survived))
		for _, s := range survived {
			b.line("- `%s`", strings.ReplaceAll(s, "`", "'"))
		}
		b.line("\n</details>")
	}
}

func mutationCells(m *Mutation, source string) (noticed, tried string) {
	switch {
	case m == nil:
		return "not measured", ""
	case m.Error != "":
		return "could not be measured: " + cell(m.Error), ""
	case m.Tried == 0:
		return "no mutants", ""
	}
	noticed = fmt.Sprintf("%.0f %%", 100*float64(m.Killed)/float64(m.Tried))
	if m.Source != source {
		noticed += ", out of date"
	}
	return noticed, fmt.Sprintf("%d of %d", m.Tried, m.Total)
}

func failureCell(test string, exist []string) string {
	switch {
	case test == "":
		return "**open**"
	case strings.HasPrefix(test, "n/a: "):
		return cell(test)
	case !slices.Contains(exist, test):
		return "**open**, `" + test + "` does not exist"
	}
	return "`" + test + "`"
}

func cell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "|", "\\|")
}
