package pipeline

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// The self-test compares sender, date, payment method and name, not only the folder (§23.7, C263).
func TestEvalValues(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	day := dates.Date{Y: 2026, M: 3, D: 28}
	letter := evalDoc{rel: "Versicherungen/2026/2026-03_Muster_Versicherung.pdf", category: "versicherung", issuer: "Muster"}
	tracked := evalDoc{rel: "Privat/Ferien.pdf"}
	for _, c := range []struct {
		name string
		doc  evalDoc
		pr   *decide.Proposal
		want map[string]string
	}{
		{"all right, the name shows the month", letter,
			&decide.Proposal{Category: "versicherung", Issuer: "Muster AG", Date: "2026-03-05", NamePattern: "{year}-{month}_Muster_{label}"},
			map[string]string{EvalSender: EvalRight, EvalDate: EvalRight, EvalName: EvalRight}},
		{"another month", letter, &decide.Proposal{Category: "versicherung", Issuer: "Muster", Date: "2026-04-05", NamePattern: "{year}-{month}_Muster_{label}"},
			map[string]string{EvalSender: EvalRight, EvalDate: EvalOther, EvalName: EvalOther}},
		{"another sender, date open", letter, &decide.Proposal{Category: "versicherung", Issuer: "Beispiel"},
			map[string]string{EvalSender: EvalOther, EvalDate: EvalOpen, EvalName: EvalOther}},
		{"no proposal", letter, nil, map[string]string{EvalSender: EvalOpen, EvalDate: EvalOpen, EvalName: EvalOpen}},
		{"only tracked: no sender and no date to compare with", tracked, &decide.Proposal{Category: "versicherung", Issuer: "Muster", Date: "2026-04-05"},
			map[string]string{EvalName: EvalOther}},
	} {
		var vs comparedValues
		d.do(func() { vs = d.evalValues(c.doc, c.pr, "", day) })
		got := map[string]string{}
		for _, v := range vs {
			got[v.Value] = v.result()
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSameName(t *testing.T) {
	for _, c := range []struct {
		has, proposed string
		want          bool
	}{
		{"2026_Muster", "2026_muster", true},
		{"2026_Muster_2", "2026_Muster", true}, // a collision suffix
		{"2026_Muster_1", "2026_Muster", false},
		{"2026_Muster_Nachtrag", "2026_Muster", false},
		{"2026_Muster", "", false},
	} {
		if got := sameName(c.has, c.proposed); got != c.want {
			t.Errorf("%q, %q: %v", c.has, c.proposed, got)
		}
	}
}

func TestInSample(t *testing.T) {
	if !inSample("00000003aa", 0) || !inSample("00000003aa", 3) || inSample("00000004aa", 3) {
		t.Error("the sample is not every third document")
	}
}

// With the model, the self-test asks it as on the document's day. Its answer does not stand in for that
// of a waiting document, and other work meanwhile knows nothing of the self-test. Without its server there
// are no counts (C263).
func TestEvalArchiveModel(t *testing.T) {
	e := newEnv(t)
	m, with := e.withModel(t, "supervised")
	d := e.startProcessing(t, with)
	e.archive("Versicherungen/2006/2006-02-01_Muster-Co-AG_Versicherung.pdf", docgen.TextPDF("Muster & Co. AG\nPolice 2\nDatum: 01.02.2006"))
	d.mustIndex(t, control.IndexArchiveArgs{})

	if got := d.evalArchive(t, control.EvalArchiveArgs{List: true}); m.calls() != 0 || got.Outcomes[EvalReviewNone] != 1 || len(got.List) != 1 || got.List[0].Differs[0].Value != "folder" {
		t.Errorf("without the model: %d calls, %+v", m.calls(), got)
	}
	asOf := "not run"
	m.set(func(in llm.Input) (llm.Output, error) {
		_, err := d.submitTo(context.Background(), d.quick, func() (any, error) { asOf = d.before(); return nil, nil })
		if err != nil {
			t.Error(err)
		}
		return says("versicherung", "Muster & Co. AG", "2006-02-01")(in)
	})
	got := d.evalArchive(t, control.EvalArchiveArgs{LLM: true, List: true})
	if got.Outcomes[EvalReviewSame] != 1 || len(got.List) != 0 || got.Values[EvalSender][EvalRight] != 1 || got.Values[EvalName][EvalRight] != 1 {
		t.Fatalf("with the model: %+v", got)
	}
	if m.last().Today != "2006-02-01" || asOf != "" {
		t.Errorf("asked as on %s; other work meanwhile as on %q", m.last().Today, asOf)
	}
	d.do(func() {
		if d.run.evalModel || d.run.asOf != nil {
			t.Error("the daemon still decides as in the self-test")
		}
		for key := range d.run.model.answers {
			if len(key) < 11 || key[len(key)-11:] != "|2006-02-01" {
				t.Errorf("answer kept as %q, like that for a waiting document", key)
			}
		}
	})

	m.set(func(llm.Input) (llm.Output, error) { return llm.Output{}, errors.New("away") })
	d.do(func() { d.run.model = newModelState() })
	_, err := d.Handle(context.Background(), control.Command{Name: "eval_archive", Args: &control.EvalArchiveArgs{LLM: true}, Peer: control.Peer{UID: 501}})
	var ce *control.Error
	if !errors.As(err, &ce) || ce.Code != control.CodeConflict {
		t.Errorf("server away: %v", err)
	}
}

// Without a model in the settings, it cannot be asked.
func TestEvalArchiveModelOff(t *testing.T) {
	d := newEnv(t).startProcessing(t)
	_, err := d.Handle(context.Background(), control.Command{Name: "eval_archive", Args: &control.EvalArchiveArgs{LLM: true}, Peer: control.Peer{UID: 501}})
	var ce *control.Error
	if !errors.As(err, &ce) || ce.Code != control.CodeConflict {
		t.Errorf("%v", err)
	}
}
