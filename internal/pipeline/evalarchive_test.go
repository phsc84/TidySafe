package pipeline

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

func (r *running) evalArchive(t *testing.T, a control.EvalArchiveArgs) EvalArchiveResult {
	t.Helper()
	v, err := r.Handle(context.Background(), control.Command{Name: "eval_archive", Args: &a, Peer: control.Peer{UID: 501}})
	if err != nil {
		t.Fatal(err)
	}
	return v.(EvalArchiveResult)
}

// The self-test decides every archived document with the older ones only, on its own day, and leaves
// no trace in the archive, the journal or later decisions (§23.7, C127).
func TestEvalArchive(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	letter := func(day, n string) []byte {
		return docgen.TextPDF(fmt.Sprintf("Muster & Co. AG\nPolice %s\nDatum: %s", n, day))
	}
	// Three of one sender over the years: the first has nothing to go by.
	e.archive("Versicherungen/2005/2005-02-01_Muster-Co-AG_Versicherung.pdf", letter("01.02.2005", "1"))
	e.archive("Versicherungen/2006/2006-02-01_Muster-Co-AG_Versicherung.pdf", letter("01.02.2006", "2"))
	e.archive("Versicherungen/2007/2007-02-01_Muster-Co-AG_Versicherung.pdf", letter("01.02.2007", "3"))
	e.archive("Privat/Ferien.pdf", docgen.TextPDF("Reisebuero Beispiel\nDatum: 05.06.2010")) // only tracked
	e.archive("Privat/ohne.pdf", docgen.TextPDF("Notiz ohne Tag"))
	d.mustIndex(t, control.IndexArchiveArgs{})
	before, n := e.archiveState(), len(e.events())

	got := d.evalArchive(t, control.EvalArchiveArgs{})
	want := EvalArchiveResult{Documents: 4, NoDate: 1, Outcomes: map[string]int{EvalFiledSame: 2, EvalReviewNone: 2},
		ByKnown:    map[string]map[string]int{EvalNone: {EvalReviewNone: 1}, EvalFew: {EvalFiledSame: 2}, EvalSenderOpen: {EvalReviewNone: 1}},
		ByCategory: map[string]map[string]int{"versicherung": {EvalFiledSame: 2, EvalReviewNone: 1}, "": {EvalReviewNone: 1}},
		// The name of the tracked one shows no date; the first of the sender has no proposal.
		Values: map[string]map[string]int{EvalSender: {EvalRight: 2, EvalOpen: 1}, EvalDate: {EvalRight: 2, EvalOpen: 1}, EvalName: {EvalRight: 2, EvalOpen: 2}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("self-test\n got %+v\nwant %+v", got, want)
	}
	if got := d.evalArchive(t, control.EvalArchiveArgs{From: 2007}); got.Documents != 2 {
		t.Errorf("from 2007: %+v", got)
	}
	if !reflect.DeepEqual(e.archiveState(), before) || len(e.events()) != n {
		t.Errorf("the self-test left traces: %d new events", len(e.events())-n)
	}
	if d.run.asOf != nil {
		t.Error("the daemon still decides as in the self-test")
	}
}

// A document that would be filed without a question into another folder than the user's is what the
// self-test is there to find.
func TestEvalArchiveFindsWrongFolder(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	inv := func(day string) []byte {
		return docgen.TextPDF("Musterwerk Energie AG\nRechnung Nr. 1\nRechnungsdatum: " + day + "\nTotal CHF 10.00")
	}
	e.archive("Rechnungen/2026/2026-09-03_Musterwerk_Rechnung.pdf", inv("03.09.2026"))
	e.archive("Wohnen/Strom/2026/2026-10-03_Musterwerk_Rechnung.pdf", inv("03.10.2026"))
	d.mustIndex(t, control.IndexArchiveArgs{})
	if got := d.evalArchive(t, control.EvalArchiveArgs{}); got.Outcomes[EvalFiledSame] != 1 || got.Outcomes[EvalFiledOther] != 1 {
		t.Errorf("%+v", got)
	}
}

func TestArchivedDate(t *testing.T) {
	for _, c := range []struct{ rel, indexed, want string }{
		{"R/2024/2024-03-05_Muster.pdf", "2024-04-06", "2024-04-06"}, // the index first
		{"R/2024/2023-11-30_Muster.pdf", "", "2023-11-30"},           // the name before the folder
		{"R/2024/Muster_2024-03.pdf", "", "2024-03-28"},
		{"R/2024/Muster 2023.pdf", "", "2023-12-31"},
		{"R/2019/Garantie/Muster.pdf", "", "2019-12-31"},
		{"R/Muster 2022_2022-07-01.pdf", "", "2022-07-01"}, // the most exact one
		{"R/Muster 12345678.pdf", "", "0000-00-00"},
	} {
		if got := archivedDate(c.rel, c.indexed).String(); got != c.want {
			t.Errorf("%s (%s): %s, want %s", c.rel, c.indexed, got, c.want)
		}
	}
}
