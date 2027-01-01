package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// cmdEvalArchive: `tidysafe eval --archive [--from YEAR] [--llm] [--sample N] [--list] [--json OUT]` (§23.7, C127, C263). The daemon
// decides every archived document again, knowing only older ones, in slices like index-archive.
func cmdEvalArchive(o evalOptions, stdout, stderr io.Writer) int {
	p, rc := loadPolicy(o.policy, stderr, "eval")
	if rc != exitOK {
		return rc
	}
	sum := pipeline.NewEvalArchiveResult()
	a, timeouts := control.EvalArchiveArgs{From: o.from, LLM: o.llm, Sample: o.sample, List: o.list}, 0
	for {
		r, err := evalSliceCall(p.Control.Socket, a)
		var pe *control.Error
		if errors.As(err, &pe) && pe.Code == control.CodeTimeout && timeouts < maxIndexTimeouts {
			timeouts++ // a document with many pages; its text is kept, so asking again gets further
			continue
		}
		if err != nil {
			fmt.Fprintf(stderr, "tidysafe eval: %v\n", err)
			return exitFor(err)
		}
		timeouts = 0
		addEval(&sum, r)
		if r.Next == "" {
			break
		}
		a.After = r.Next
		fmt.Fprintf(stderr, "%d documents ...\n", sum.Documents)
	}
	printEval(stdout, sum)
	if o.json != "" {
		b, _ := json.MarshalIndent(sum, "", "  ")
		if err := os.WriteFile(o.json, append(b, '\n'), 0o600); err != nil {
			fmt.Fprintf(stderr, "tidysafe eval: %v\n", err)
			return exitError
		}
	}
	return exitOK
}

func evalSliceCall(socket string, a control.EvalArchiveArgs) (pipeline.EvalArchiveResult, error) {
	var r pipeline.EvalArchiveResult
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	raw, err := control.Call(ctx, socket, "eval_archive", a)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return r, fmt.Errorf("read answer: %w", err)
	}
	return r, nil
}

func addEval(sum *pipeline.EvalArchiveResult, r pipeline.EvalArchiveResult) {
	sum.List = append(sum.List, r.List...)
	sum.Documents += r.Documents
	sum.NotReadable += r.NotReadable
	sum.NoDate += r.NoDate
	for k, n := range r.Outcomes {
		sum.Outcomes[k] += n
	}
	for _, m := range []struct{ to, from map[string]map[string]int }{{sum.ByKnown, r.ByKnown}, {sum.ByCategory, r.ByCategory}, {sum.Values, r.Values}} {
		for group, by := range m.from {
			if m.to[group] == nil {
				m.to[group] = map[string]int{}
			}
			for k, n := range by {
				m.to[group][k] += n
			}
		}
	}
}

var evalOutcomes = []struct{ id, text, short string }{
	{pipeline.EvalFiledSame, "filed in the same folder", "filed"},
	{pipeline.EvalFiledOther, "filed in ANOTHER folder", "WRONG"},
	{pipeline.EvalReviewSame, "asks, right folder proposed", "asks+"},
	{pipeline.EvalReviewElse, "asks, other folder proposed", "asks-"},
	{pipeline.EvalReviewNone, "asks, no folder proposed", "asks"},
}

func printEval(w io.Writer, r pipeline.EvalArchiveResult) {
	fmt.Fprintf(w, "archive       %d documents, not readable %d, without a clear date %d\n", r.Documents, r.NotReadable, r.NoDate)
	for _, o := range evalOutcomes {
		pct := 0.0
		if r.Documents > 0 {
			pct = 100 * float64(r.Outcomes[o.id]) / float64(r.Documents)
		}
		fmt.Fprintf(w, "  %-28s %5d  %3.0f %%\n", o.text, r.Outcomes[o.id], pct)
	}
	table := func(title string, m map[string]map[string]int, keys []string) {
		fmt.Fprintf(w, "%-26s", title)
		for _, o := range evalOutcomes {
			fmt.Fprintf(w, " %6s", o.short)
		}
		fmt.Fprintln(w)
		for _, k := range keys {
			name := k
			if name == "" {
				name = "(only tracked)"
			}
			fmt.Fprintf(w, "  %-24s", name)
			for _, o := range evalOutcomes {
				fmt.Fprintf(w, " %6d", m[k][o.id])
			}
			fmt.Fprintln(w)
		}
	}
	table("older ones of the sender", r.ByKnown, []string{pipeline.EvalNone, pipeline.EvalFew, pipeline.EvalMany, pipeline.EvalSenderOpen})
	var cats []string
	for c := range r.ByCategory {
		cats = append(cats, c)
	}
	sort.Slice(cats, func(i, j int) bool { return strings.TrimSpace(cats[i]) > "" && (cats[j] == "" || cats[i] < cats[j]) })
	table("category", r.ByCategory, cats)
	fmt.Fprintf(w, "%-26s %6s %6s %6s %6s\n", "proposed value", "right", "other", "open", "WRONG")
	for _, v := range []struct{ id, text string }{{pipeline.EvalSender, "sender"}, {pipeline.EvalDate, "date"}, {pipeline.EvalPayment, "payment method"}, {pipeline.EvalName, "file name"}} {
		n := r.Values[v.id]
		fmt.Fprintf(w, "  %-24s %6d %6d %6d %6d\n", v.text, n[pipeline.EvalRight], n[pipeline.EvalOther], n[pipeline.EvalOpen], n[pipeline.EvalWrong])
	}
	fmt.Fprintln(w, "  WRONG: other value, filed without a question")
	printEvalList(w, r.List)
}

// printEvalList names the documents that are not right (--list), in the order of the archive.
func printEvalList(w io.Writer, list []pipeline.EvalDocument) {
	sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
	for _, doc := range list {
		fmt.Fprintf(w, "\n%s\n  %s, %s\n", doc.Path, doc.Outcome, strings.Trim(doc.Method+" "+doc.Reason, " "))
		for _, v := range doc.Differs {
			proposed := v.Proposed
			if proposed == "" {
				proposed = "(nothing)"
			}
			fmt.Fprintf(w, "  %-8s %s, not %s\n", v.Value, proposed, v.Has)
		}
		if len(doc.Open) > 0 {
			fmt.Fprintf(w, "  open     %s\n", strings.Join(doc.Open, ", "))
		}
	}
}
