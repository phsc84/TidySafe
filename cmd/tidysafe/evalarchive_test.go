package main

import (
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pipeline"
)

func TestEvalArchiveReport(t *testing.T) {
	sum := pipeline.EvalArchiveResult{Outcomes: map[string]int{}, ByKnown: map[string]map[string]int{}, ByCategory: map[string]map[string]int{}}
	slice := pipeline.EvalArchiveResult{Documents: 2, NoDate: 1, Outcomes: map[string]int{pipeline.EvalFiledSame: 1, pipeline.EvalFiledOther: 1},
		ByKnown:    map[string]map[string]int{pipeline.EvalMany: {pipeline.EvalFiledSame: 1, pipeline.EvalFiledOther: 1}},
		ByCategory: map[string]map[string]int{"rechnung": {pipeline.EvalFiledSame: 1}, "": {pipeline.EvalFiledOther: 1}}}
	addEval(&sum, slice)
	addEval(&sum, slice)
	var b strings.Builder
	printEval(&b, sum)
	text := strings.Join(strings.Fields(b.String()), " ")
	for _, want := range []string{"4 documents, not readable 0, without a clear date 2", "filed in the same folder 2 50 %", "filed in ANOTHER folder 2 50 %",
		"3 and more 2 2 0 0 0", "rechnung 2 0 0 0 0 (only tracked) 0 2 0 0 0"} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, b.String())
		}
	}
}

func TestEvalArchiveUsage(t *testing.T) {
	for _, args := range [][]string{{"--archive", "--testset", "x"}, {"--archive", "--list"}, {"--from", "2020"}, {"--archive", "--from", "-1"}} {
		var out, errOut strings.Builder
		if rc := cmdEval(args, &out, &errOut); rc != exitUsage {
			t.Errorf("%v: exit %d", args, rc)
		}
	}
}
