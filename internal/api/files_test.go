package api

import (
	"context"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

func (f *fakeBackend) CorrectFile(_ context.Context, id string, version int64, actor string) (pipeline.UndoResult, error) {
	f.calls = append(f.calls, call{id: id, action: "correct", version: version, actor: actor})
	return pipeline.UndoResult{ReviewID: "rv-000001"}, f.err
}

func (f *fakeBackend) ConfirmFile(_ context.Context, id string, version int64, v pipeline.ConfirmValues, actor string) (pipeline.ConfirmResult, error) {
	f.calls = append(f.calls, call{id: id, action: "confirm", version: version, actor: actor, confirm: v})
	return f.confirmed, f.err
}

var fileE = strings.Repeat("e", 64) // added to the archive by the user, only tracked

// newFileUI adds a tracked file to the review fixtures. fileC is an archived reference.
func newFileUI(t *testing.T) *testUI {
	u := newReviewUI(t)
	u.exec(`INSERT INTO files(file_id, first_seen, original_name, type, status, root, rel_path, last_seq) VALUES (?, '', 'x.pdf', 'pdf', 'archived', 'archive_root', 'Rechnungen/2025/Strom 2025-11-03 LI78 9999 9000 0001 2345 6.pdf', 31)`, fileE)
	u.event(31, "2026-12-07T08:00:00.000Z", "archive_added", fileE, `{"to":{"root":"archive_root","path":"Rechnungen/2025/Strom <b>.pdf"},"ino":7,"trigger":"archive_sync"}`)
	return u
}

func TestDocument(t *testing.T) {
	u := newFileUI(t)
	u.backend.texts[fileC] = "IBAN CH12 9999 9000 0006 5432 1"
	u.event(32, "2026-12-07T08:01:00.000Z", "review_resolved", fileC,
		`{"review_id":"rv-000003","action":"file","values":{"category":"steuern","issuer":"<i>Anna</i>","date":"2026-10-01"},"note":"an LI78 9999 9000 0001 2345 6","hash":"`+fileA+`"}`)
	doc := func(id string) wire.Document { t.Helper(); return get[wire.Document](u, "/v1/documents/"+id) }
	b := doc(fileC)
	if b.Name != "2026-10-01_Anna_Brief.pdf" || b.Label != "Filed as" || b.Place.Full != "/Volumes/Archiv/Privat/Briefe/2026/2026-10-01_Anna_Brief.pdf" || !b.Place.Exists ||
		b.Recognized.Text != "By you" || !b.CanCorrect || b.Version != 1 || b.Confirm != nil || !b.Masked {
		t.Errorf("filed: %+v", b)
	}
	if e := b.Events[len(b.Events)-1]; e.Time != "2026-12-07 09:01:00" || e.Event != "review_resolved" || e.Text != "filed by you: steuern · <i>Anna</i> · 2026-10-01 (rv-000003)" ||
		!strings.Contains(e.Data, "an LI78 •••• 3456") || !strings.Contains(e.Data, fileA) {
		t.Errorf("event: %+v", e)
	}
	s := u.flat("/v1/documents/" + fileC)
	for _, want := range []string{"Original name alt.pdf", "IBAN CH12 •••• 4321"} {
		if !strings.Contains(s, want) {
			t.Errorf("document lacks %q: %s", want, s)
		}
	}
	if strings.Contains(s, "9000 0001") {
		t.Error("IBAN")
	}
	if !strings.Contains(u.flat("/v1/documents/"+fileC+"?reveal=1"), "CH1299999000000654321") {
		t.Error("reveal=1 does not reveal")
	}

	// In review: the item, how it was classified, the pages; no actions here.
	if b = doc(fileB); b.Waiting != "rv-000002" || b.Recognized.Text != "Like an earlier document of this sender" || b.Recognized.Link != "2026-10-01_Anna_Brief.pdf" ||
		b.Recognized.To.ID != fileC || b.Archived || b.CanCorrect || b.Confirm != nil {
		t.Errorf("in review: %+v", b)
	}
	if b = doc(fileA); b.Images != (wire.Images{Pages: 5, More: "First 5 of 7 pages"}) {
		t.Errorf("pages: %+v", b.Images)
	}

	// Only tracked: the form with what folder and name say.
	b = doc(fileE)
	if b.Version != 31 || b.Images.Pages != 1 || b.Confirm == nil || b.Confirm.Values.Category != "rechnung" || b.Confirm.Values.Date != "2025-11-03" || b.Confirm.Values.MonthOnly ||
		!strings.Contains(b.Recognized.Text, "only knows that the file is there") || b.Events[0].Text != "you added Rechnungen/2025/Strom <b>.pdf" || strings.Contains(b.Name, "9000 0001") {
		t.Errorf("tracked: %+v", b)
	}
	for _, id := range []string{"x", strings.ToUpper(fileA), fileA + "%27"} {
		if w := u.v1("GET", "/v1/documents/"+id, nil); w.Code != 404 {
			t.Errorf("%s: %d", id, w.Code)
		}
	}
	// Dry run: nothing can be corrected, but a file can be confirmed.
	u.backend.view.Policy.Runtime.Mode = config.ModeDryRun
	if b = doc(fileE); b.CanCorrect || !b.Archived || b.Confirm == nil {
		t.Errorf("dry run: %+v", b)
	}
}

func TestConfirmText(t *testing.T) {
	u := newFileUI(t)
	req := wire.ConfirmRequest{Version: 31, Values: wire.Values{Category: "rechnung", Sender: " Muster & Co ", Date: "2025-11-03", Learn: true}}
	const path = "/v1/documents/"
	for _, c := range []struct {
		res  pipeline.ConfirmResult
		want []string
	}{
		{pipeline.ConfirmResult{Recognizable: true}, []string{"now knows this sender"}},
		{pipeline.ConfirmResult{NoDate: true}, []string{"cannot recognize the sender", "The learned name has no date"}},
	} {
		u.backend.confirmed = c.res
		done, _ := pageOf[wire.Done](t, u.v1("POST", path+fileE+"/confirm", req))
		for _, w := range c.want {
			if !strings.Contains(done.Message, w) {
				t.Errorf("%+v: %s", c.res, done.Message)
			}
		}
	}
	n := len(u.backend.calls)
	if w := u.v1("POST", path+strings.Repeat("0", 64)+"/correct", wire.VersionRequest{Version: 1}); w.Code != 404 || len(u.backend.calls) != n {
		t.Errorf("unknown document: %d", w.Code)
	}
}

// The summary of a document: its full path, or the one TidySafe would give it (C46).
func TestDocumentPlace(t *testing.T) {
	u := newFileUI(t)
	p := u.backend.view.Policy
	has := func(id, want string, open ...string) {
		t.Helper()
		b := get[wire.Document](u, "/v1/documents/"+id)
		if b.Place == nil || b.Label+" "+b.Place.Full != want || strings.Join(b.Open, ",") != strings.Join(open, ",") {
			t.Errorf("%.4s: %s %+v %v, want %s", id, b.Label, b.Place, b.Open, want)
		}
	}
	has(fileC, "Filed as /Volumes/Archiv/Privat/Briefe/2026/2026-10-01_Anna_Brief.pdf")
	p.UI.ArchiveShownAs = `M:\Archiv\`
	has(fileC, `Filed as M:\Archiv\Privat\Briefe\2026\2026-10-01_Anna_Brief.pdf`)

	// Still in the inbox (dry run): the target of the last decision.
	u.event(40, "2026-12-07T09:00:00.000Z", "decision", fileD, `{"decision":"file","reason":"rule_match","mode":"dry_run"}`)
	u.event(41, "2026-12-07T09:00:00.000Z", "action_intent", fileD, `{"op":"file","dst":{"root":"archive_root","path":"Bank/Anna 001/2026/2026-11_Kontoauszug.pdf"},"mode":"dry_run"}`)
	has(fileD, `Would be filed as M:\Archiv\Bank\Anna 001\2026\2026-11_Kontoauszug.pdf`)
	// In review: as far as it is known, with the way there.
	u.event(42, "2026-12-07T09:00:00.000Z", "decision", fileB, `{"decision":"review","reason":"no_date"}`)
	has(fileB, `Would be filed as M:\Archiv\Privat\Briefe\‹year›\‹date›_Anna_Steuerdokument.pdf`, "date")
	// Nothing decided yet.
	if b := get[wire.Document](u, "/v1/documents/"+fileA); b.Label != "" || b.Place != nil {
		t.Errorf("a place without a decision: %+v", b)
	}
}
