package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Confirm and Correct from the file page (M2.9, §12.7, §14.1).

// tracked adds a file to the archive as the user does and returns its ID and version.
func (r *running) tracked(t *testing.T, e *env, rel string, data []byte) (string, int64) {
	t.Helper()
	e.archive(rel, data)
	r.sync(t, e)
	return r.version(t, rel)
}

func (r *running) version(t *testing.T, rel string) (id string, v int64) {
	t.Helper()
	if err := r.ix.DB().QueryRow(`SELECT file_id, last_seq FROM files WHERE rel_path = ?`, rel).Scan(&id, &v); err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	return id, v
}

const strom = "Stromwerk & Soehne AG\nAbrechnung\nDatum: "

func TestConfirm(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	ctx := context.Background()
	id, v := d.tracked(t, e, "Wohnung/2026/Strom 2026-10-01.pdf", docgen.TextPDF(strom+"01.10.2026"))
	if got := d.fileRow(t, id); got["method"] != "" {
		t.Fatalf("already a reference: %v", got)
	}
	before, refs := e.archiveState(), d.refsVersion(t)
	values := ConfirmValues{Category: "rechnung", Issuer: "Stromwerk & Soehne", Date: "2026-10-01", LearnScheme: true}

	// Refused: nothing is recorded.
	n := len(e.events())
	for name, c := range map[string]struct {
		id   string
		v    int64
		val  ConfirmValues
		want string
	}{
		"stale version": {id, v - 1, values, control.CodeConflict},
		"unknown file":  {strings.Repeat("0", 64), v, values, control.CodeNotFound},
		"category":      {id, v, ConfirmValues{Category: "x", Issuer: "A", Date: "2026-10-01"}, "fields"},
		"issuer":        {id, v, ConfirmValues{Category: "rechnung", Issuer: "a/b", Date: "2026-10-01"}, "fields"},
		"no date":       {id, v, ConfirmValues{Category: "rechnung", Issuer: "A"}, "fields"},
		"future":        {id, v, ConfirmValues{Category: "rechnung", Issuer: "A", Date: "2206-10-01"}, "fields"},
	} {
		if _, err := d.ConfirmFile(ctx, c.id, c.v, c.val, "ui:admin"); codeOf(err) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(e.events()) != n {
		t.Error("a refused Confirm was journaled")
	}

	res, err := d.ConfirmFile(ctx, id, v, values, "ui:admin")
	if err != nil || !res.Recognizable || res.NoDate || res.Seq == 0 {
		t.Fatalf("confirm: %+v %v", res, err)
	}
	if !reflect.DeepEqual(e.archiveState(), before) {
		t.Error("Confirm changed the archive (I1)")
	}
	got := d.fileRow(t, id)
	for k, want := range map[string]string{"status": "archived", "method": "imported", "category": "rechnung", "issuer": "Stromwerk & Soehne", "doc_date": "2026-10-01",
		"issuer_text": "stromwerk & soehne", "dir_pattern": "Wohnung/{year}", "name_pattern": "Strom {date}", "rel_path": "Wohnung/2026/Strom 2026-10-01.pdf"} {
		if got[k] != want {
			t.Errorf("%s = %q, want %q", k, got[k], want)
		}
	}
	if d.refsVersion(t) <= refs {
		t.Error("refs_version: memoized documents must be decided again")
	}
	cls := eventsNamed(e.events(), "classification")
	if c := cls[len(cls)-1]; c.Actor != journal.ActorUser || c.ActorID == nil || *c.ActorID != "ui:admin" {
		t.Errorf("actor: %+v", c)
	}
	if _, v := d.version(t, "Wohnung/2026/Strom 2026-10-01.pdf"); v == 0 {
		t.Error("version")
	} else if _, err := d.ConfirmFile(ctx, id, v, values, "ui:admin"); codeOf(err) != control.CodeConflict {
		t.Errorf("confirmed twice: %v", err)
	}

	// The next document of the sender goes to the same folder, with the same name scheme.
	if r := d.next(t, e, "scan.pdf", docgen.TextPDF(strom+"01.11.2026")); r.Counts.Filed != 1 {
		t.Fatalf("next document: %+v", r.Counts)
	}
	if _, err := os.Stat(filepath.Join(e.root, "archive", "Wohnung", "2026", "Strom 2026-11-01.pdf")); err != nil {
		t.Errorf("next document: %v", e.files("archive"))
	}

	// Without the scheme, the one the sender has is kept, also if this is the latest document.
	id2, v2 := d.tracked(t, e, "Eingang/abc.pdf", docgen.TextPDF(strom+"20.11.2026"))
	values.Date, values.LearnScheme = "2026-11-20", false
	if _, err := d.ConfirmFile(ctx, id2, v2, values, "ui:admin"); err != nil {
		t.Fatal(err)
	}
	if got := d.fileRow(t, id2); got["dir_pattern"] != "Wohnung/{year}" || got["name_pattern"] != "Strom {date}" {
		t.Errorf("scheme not kept: %v", got)
	}

	// An issuer that is not in the text, no IBAN, and a name without a date.
	id3, v3 := d.tracked(t, e, "Verein/Beitrag.pdf", docgen.TextPDF("Turnverein\nBeitrag 2026"))
	res, err = d.ConfirmFile(ctx, id3, v3, ConfirmValues{Category: "rechnung", Issuer: "Sportclub", Date: "2026-03-01", LearnScheme: true}, "ui:admin")
	if err != nil || res.Recognizable || !res.NoDate {
		t.Errorf("not recognizable: %+v %v", res, err)
	}

	live := []map[string]string{d.fileRow(t, id), d.fileRow(t, id2), d.fileRow(t, id3)}
	if _, err := d.cmd(t, "reindex"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(live, []map[string]string{d.fileRow(t, id), d.fileRow(t, id2), d.fileRow(t, id3)}) {
		t.Error("reindex gives another index")
	}
}

func TestConfirmRefused(t *testing.T) {
	e := newEnv(t) // dry run: nothing moves, so Confirm works
	d := e.startProcessing(t)
	ctx := context.Background()
	values := ConfirmValues{Category: "rechnung", Issuer: "Stromwerk", Date: "2026-10-01"}
	txt, vt := d.tracked(t, e, "Notizen/a.txt", []byte("nur Text"))
	bad, vb := d.tracked(t, e, "Notizen/kaputt.pdf", []byte("%PDF-1.4 kaputt"))
	for name, c := range map[string]struct {
		id string
		v  int64
	}{"text file": {txt, vt}, "broken PDF": {bad, vb}} {
		if _, err := d.ConfirmFile(ctx, c.id, c.v, values, "ui:admin"); codeOf(err) != control.CodeConflict || !strings.Contains(err.Error(), "cannot be read") {
			t.Errorf("%s: %v", name, err)
		}
		if got := d.fileRow(t, c.id); got["method"] != "" {
			t.Errorf("%s became a reference", name)
		}
	}
	const rel = "Wohnung/strom.pdf"
	id, v := d.tracked(t, e, rel, docgen.TextPDF(strom+"01.10.2026"))
	e.setKillSwitch(true)
	if _, err := d.ConfirmFile(ctx, id, v, values, "ui:admin"); codeOf(err) != control.CodeKillSwitch {
		t.Errorf("kill switch: %v", err)
	}
	e.setKillSwitch(false)
	p := filepath.Join(e.root, "archive", filepath.FromSlash(rel))
	os.Rename(p, p+".away")
	if _, err := d.ConfirmFile(ctx, id, v, values, "ui:admin"); codeOf(err) != control.CodeConflict {
		t.Errorf("missing file: %v", err)
	}
	os.Rename(p+".away", p)
	_, v = d.version(t, rel) // the kill switch events belong to no file
	if _, err := d.ConfirmFile(ctx, id, v, values, "ui:admin"); err != nil {
		t.Errorf("dry run: %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(e.root, "state", "tmp", "index-archive")); len(left) != 0 {
		t.Errorf("working copies left: %v", left)
	}
	_, v = d.version(t, rel)
	if _, err := d.CorrectFile(ctx, id, v, "ui:admin"); codeOf(err) != control.CodeConflict {
		t.Errorf("Correct in dry run: %v", err)
	}
}

func TestCorrectFile(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	ctx := context.Background()
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	if r := d.settle(t, e); r.Counts.Filed != 1 {
		t.Fatalf("not filed: %+v", r.Counts)
	}
	id, v := d.version(t, "Rechnungen/2026/2026-11-03_Musterwerk_Rechnung.pdf")
	if _, err := d.CorrectFile(ctx, id, v-1, "ui:admin"); codeOf(err) != control.CodeConflict {
		t.Errorf("stale version: %v", err)
	}
	res, err := d.CorrectFile(ctx, id, v, "ui:admin")
	if err != nil || res.ReviewID == "" {
		t.Fatalf("correct: %+v %v", res, err)
	}
	if got := d.fileRow(t, id); got["status"] != "review" {
		t.Errorf("after Correct: %v", got)
	}
	u := eventsNamed(e.events(), "undo")
	if len(u) != 1 || u[0].Data["via"] != "ui" || u[0].ActorID == nil || *u[0].ActorID != "ui:admin" {
		t.Errorf("undo event: %+v", u)
	}
	if _, err := d.CorrectFile(ctx, id, v, "ui:admin"); codeOf(err) != control.CodeConflict {
		t.Errorf("corrected twice: %v", err)
	}
}
