package main

import (
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pipeline"
)

func TestEvalArchiveReport(t *testing.T) {
	sum := pipeline.NewEvalArchiveResult()
	slice := pipeline.EvalArchiveResult{Documents: 2, NoDate: 1, Outcomes: map[string]int{pipeline.EvalFiledSame: 1, pipeline.EvalFiledOther: 1},
		ByKnown:    map[string]map[string]int{pipeline.EvalMany: {pipeline.EvalFiledSame: 1, pipeline.EvalFiledOther: 1}},
		ByCategory: map[string]map[string]int{"rechnung": {pipeline.EvalFiledSame: 1}, "": {pipeline.EvalFiledOther: 1}},
		Values:     map[string]map[string]int{pipeline.EvalSender: {pipeline.EvalRight: 3, pipeline.EvalOther: 2, pipeline.EvalOpen: 1, pipeline.EvalWrong: 1}},
		List: []pipeline.EvalDocument{{Path: "R/2026/Muster.pdf", Outcome: pipeline.EvalFiledOther, Reason: "archive_match", Method: "archive",
			Differs: []pipeline.EvalValue{{Value: "folder", Has: "R/2026", Proposed: "S/2026"}, {Value: pipeline.EvalSender, Has: "Muster"}}, Open: []string{pipeline.EvalPayment}}}}
	addEval(&sum, slice)
	addEval(&sum, slice)
	var b strings.Builder
	printEval(&b, sum)
	text := strings.Join(strings.Fields(b.String()), " ")
	for _, want := range []string{"4 documents, not readable 0, without a clear date 2", "filed in the same folder 2 50 %", "filed in ANOTHER folder 2 50 %",
		"3 and more 2 2 0 0 0", "rechnung 2 0 0 0 0 (only tracked) 0 2 0 0 0",
		"sender 6 4 2 2 date 0 0 0 0", "R/2026/Muster.pdf filed_other, archive archive_match folder S/2026, not R/2026 sender (nothing), not Muster open payment"} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, b.String())
		}
	}
}

func TestEvalArchiveUsage(t *testing.T) {
	for _, args := range [][]string{{"--archive", "--testset", "x"}, {"--archive", "--model", "x"}, {"--from", "2020"}, {"--archive", "--from", "-1"}, {"--archive", "--sample", "-1"}, {"--testset", "x", "--llm"}, {"--testset", "x", "--sample", "2"}} {
		var out, errOut strings.Builder
		if rc := cmdEval(args, &out, &errOut); rc != exitUsage {
			t.Errorf("%v: exit %d", args, rc)
		}
	}
}
