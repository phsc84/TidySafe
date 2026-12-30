package pipeline

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Review actions, undo and Correct (M2.3, §14.1, §11.1, §12.1).

const letterText = "Anna Beispiel\nMusterweg 5, 9490 Musterdorf\nLiebe Grüsse aus den Ferien\nDatum: 01.11.2026"

func (r *running) resolve(t *testing.T, id, action string, v *ResolveValues, version int64) (ResolveResult, error) {
	t.Helper()
	var res ResolveResult
	_, err := r.Do(context.Background(), func() (any, error) {
		var err error
		res, err = r.Resolve(id, action, v, version, "uid:501")
		return nil, err
	})
	return res, err
}

func (r *running) undo(t *testing.T, target string) (UndoResult, error) {
	t.Helper()
	var res UndoResult
	_, err := r.Do(context.Background(), func() (any, error) {
		var err error
		res, err = r.Undo(target, "cli", "uid:501")
		return nil, err
	})
	return res, err
}

type itemRow struct {
	id, status, reason, fileID string
	version                    int64
}

func (r *running) items(t *testing.T) []itemRow {
	t.Helper()
	rows, err := r.ix.DB().Query(`SELECT id, status, reason, file_id, version FROM review_items ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []itemRow
	for rows.Next() {
		var it itemRow
		rows.Scan(&it.id, &it.status, &it.reason, &it.fileID, &it.version)
		out = append(out, it)
	}
	return out
}

func (r *running) fileRow(t *testing.T, fileID string) map[string]string {
	t.Helper()
	cols := []string{"status", "root", "rel_path", "category", "issuer", "issuer_text", "doc_date", "method", "dir_pattern", "name_pattern"}
	ns := make([]sql.NullString, len(cols))
	vals := make([]any, len(cols))
	for i := range ns {
		vals[i] = &ns[i]
	}
	if err := r.ix.DB().QueryRow(`SELECT `+strings.Join(cols, ", ")+` FROM files WHERE file_id = ?`, fileID).Scan(vals...); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for i, c := range cols {
		out[c] = ns[i].String
	}
	return out
}

func (r *running) refsVersion(t *testing.T) int {
	var v string
	r.ix.DB().QueryRow(`SELECT value FROM meta WHERE key = 'refs_version'`).Scan(&v)
	n, _ := strconv.Atoi(v)
	return n
}

func codeOf(err error) string {
	var fe FieldErrors
	if errors.As(err, &fe) {
		return "fields"
	}
	return code(err)
}

func TestApproveSupervised(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	d.settle(t, e)
	it := d.items(t)
	if len(it) != 1 || it[0].reason != "supervised" {
		t.Fatalf("items: %+v", it)
	}
	refs := d.refsVersion(t)
	res, err := d.resolve(t, it[0].id, ActionApprove, nil, 1)
	if err != nil || res.Target != "Rechnungen/2026/2026-11-03_Musterwerk_Rechnung.pdf" {
		t.Fatalf("approve: %+v %v", res, err)
	}
	if got := e.files("archive"); len(got) != 1 || got[0] != res.Target {
		t.Errorf("archive: %v", got)
	}
	if it := d.items(t); it[0].status != "resolved" || it[0].version != 2 {
		t.Errorf("item after approve: %+v", it[0])
	}
	f := d.fileRow(t, it[0].fileID)
	if f["status"] != "archived" || f["method"] != "user" || f["category"] != "rechnung" || f["doc_date"] != "2026-11-03" || f["issuer_text"] != "musterwerk energie ag" {
		t.Errorf("file row: %v", f)
	}
	if d.refsVersion(t) <= refs {
		t.Error("refs_version not bumped by a new reference")
	}
	if n := d.queryInt(t, `SELECT count FROM approvals WHERE category = 'rechnung'`); n != 1 {
		t.Errorf("approvals: %d (a rule proposal approved in supervised counts, §14.1)", n)
	}
	rr := eventsNamed(e.events(), "review_resolved")
	if len(rr) != 1 || rr[0].Actor != journal.ActorUser || rr[0].Data["corrected"] != false {
		t.Errorf("review_resolved: %v", rr)
	}
	// The same version again: 409.
	if _, err := d.resolve(t, it[0].id, ActionApprove, nil, 1); code(err) != control.CodeConflict {
		t.Errorf("stale version: %v", err)
	}
}

func TestFileWithCorrectionAndScheme(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	e.inbox("brief.pdf", docgen.TextPDF(letterText))
	d.settle(t, e)
	it := d.items(t)[0]
	if _, err := d.resolve(t, it.id, ActionApprove, nil, 1); codeOf(err) != "fields" {
		t.Errorf("approve without a proposal: %v", err)
	}
	bad := &ResolveValues{Category: "nope", Issuer: "a/b", Date: "1.11.2026", Dir: "../x", Name: ".hidden"}
	_, err := d.resolve(t, it.id, ActionFile, bad, 1)
	var fe FieldErrors
	if !errors.As(err, &fe) || len(fe) != 5 {
		t.Fatalf("invalid values: %v", err)
	}
	if _, err := d.resolve(t, it.id, ActionFile, &ResolveValues{Category: "rechnung", Issuer: "Anna", Date: "1990-01-01"}, 1); codeOf(err) != "fields" {
		t.Errorf("date outside the window: %v", err)
	}
	if got := e.files("archive"); len(got) != 0 {
		t.Fatalf("invalid input moved a file: %v", got)
	}
	v := &ResolveValues{Category: "rechnung", Issuer: "Anna Beispiel", Date: "2026-11-01",
		Dir: "Privat/Briefe/2026", Name: "2026-11-01_Anna-Beispiel_Brief", LearnScheme: true}
	res, err := d.resolve(t, it.id, ActionFile, v, 1)
	if err != nil || res.Target != "Privat/Briefe/2026/2026-11-01_Anna-Beispiel_Brief.pdf" {
		t.Fatalf("file: %+v %v", res, err)
	}
	f := d.fileRow(t, it.fileID)
	want := map[string]string{"status": "archived", "method": "user", "issuer": "Anna Beispiel", "issuer_text": "anna beispiel",
		"doc_date": "2026-11-01", "dir_pattern": "Privat/Briefe/{year}", "name_pattern": "{date}_{issuer}_Brief"}
	for k, w := range want {
		if f[k] != w {
			t.Errorf("%s = %q, want %q", k, f[k], w)
		}
	}
	rr := eventsNamed(e.events(), "review_resolved")
	if rr[len(rr)-1].Data["corrected"] != true {
		t.Error("a changed value is a correction")
	}
	if n := len(eventsNamed(e.events(), "mkdir")); n != 3 {
		t.Errorf("mkdir: %d", n)
	}

	// Without learn_scheme nothing is stored (another sender: Anna is matched by the archive now).
	e.inbox("brief2.pdf", docgen.TextPDF("Bruno Muster\nGrüsse aus Bern\nDatum: 02.11.2026"))
	d.settle(t, e)
	it2 := d.items(t)[1]
	if _, err := d.resolve(t, it2.id, ActionFile, &ResolveValues{Category: "rechnung", Issuer: "Bruno Muster", Date: "2026-11-02", Dir: "Privat/Briefe/2026"}, 1); err != nil {
		t.Fatal(err)
	}
	if f := d.fileRow(t, it2.fileID); f["dir_pattern"] != "" || f["name_pattern"] != "" {
		t.Errorf("no scheme without learn_scheme: %v", f)
	}
}

func TestUnfileReopenBulk(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	for i := 1; i <= 3; i++ {
		e.inbox(fmt.Sprintf("r%d.pdf", i), docgen.TextPDF(strings.Replace(invoiceText, "03.11.2026", fmt.Sprintf("0%d.11.2026", i), 1)))
	}
	d.settle(t, e)
	it := d.items(t)
	if len(it) != 3 {
		t.Fatalf("items: %+v", it)
	}
	if _, err := d.resolve(t, it[0].id, ActionUnfile, nil, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := d.resolve(t, it[0].id, ActionApprove, nil, 2); code(err) != control.CodeConflict {
		t.Errorf("approve of an unfiled item: %v", err)
	}
	if _, err := d.resolve(t, it[0].id, ActionUnfile, nil, 2); code(err) != control.CodeConflict {
		t.Errorf("unfile twice: %v", err)
	}
	if _, err := d.resolve(t, it[0].id, ActionReopen, nil, 2); err != nil {
		t.Fatal(err)
	}
	// Bulk: the second has a stale version, so the third is not touched.
	var br BulkResult
	d.Do(context.Background(), func() (any, error) {
		var err error
		br, err = d.BulkApprove([]BulkItem{{ID: it[0].id, Version: 3}, {ID: it[1].id, Version: 7}, {ID: it[2].id, Version: 1}}, "uid:501")
		return nil, err
	})
	if len(br.Done) != 1 || br.Failed != it[1].id {
		t.Errorf("bulk: %+v", br)
	}
	if got := e.files("archive"); len(got) != 1 {
		t.Errorf("archive after bulk: %v", got)
	}
	if _, err := d.Do(context.Background(), func() (any, error) { return d.BulkApprove(nil, "uid:501") }); code(err) != control.CodeBadRequest {
		t.Errorf("empty bulk: %v", err)
	}
}

func TestUndoAndCorrect(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	d.settle(t, e)
	fileID := fileIDOf(eventsNamed(e.events(), "file_detected")[0])
	var resultSeq int64
	for _, r := range eventsNamed(e.events(), "action_result") {
		resultSeq = r.Seq
	}
	refs := d.refsVersion(t)
	u, err := d.undo(t, strconv.FormatInt(resultSeq, 10))
	if err != nil {
		t.Fatalf("%v; items %+v; extraction %v", err, d.items(t), last(e.events(), "extraction_done"))
	}
	if got := e.files("review"); len(got) != 1 || len(e.files("archive")) != 0 {
		t.Fatalf("undo: review %v archive %v", got, e.files("archive"))
	}
	if d.refsVersion(t) <= refs {
		t.Error("undo of a reference must bump refs_version")
	}
	it := d.items(t)
	if len(it) != 1 || it[0].id != u.ReviewID || it[0].reason != ReasonUndone {
		t.Fatalf("items: %+v", it)
	}
	var prop map[string]any
	var pj string
	d.ix.DB().QueryRow(`SELECT proposal_json FROM review_items WHERE id = ?`, u.ReviewID).Scan(&pj)
	json.Unmarshal([]byte(pj), &prop)
	if prop["category"] != "rechnung" || prop["issuer"] != "Musterwerk" || prop["date"] != "2026-11-03" {
		t.Errorf("current values pre-filled: %v", prop)
	}
	if n := e.count("undo", dataIs("via", "cli")); n != 1 {
		t.Errorf("undo events: %d", n)
	}
	if _, err := d.undo(t, fileID); code(err) != control.CodeConflict {
		t.Errorf("undo of a file in review: %v", err)
	}
	// Correct and file again: the corrected values become the reference.
	res, err := d.resolve(t, u.ReviewID, ActionFile, &ResolveValues{Category: "versicherung", Issuer: "Musterwerk", Date: "2026-11-03"}, 1)
	if err != nil || res.Target != "Versicherungen/2026/2026-11-03_Musterwerk_Versicherung.pdf" {
		t.Fatalf("file again: %+v %v", res, err)
	}
	if f := d.fileRow(t, fileID); f["category"] != "versicherung" || f["method"] != "user" {
		t.Errorf("after correction: %v", f)
	}
	// Moved by the user meanwhile: the undo fails and moves nothing.
	src := filepath.Join(e.root, "archive", filepath.FromSlash(res.Target))
	os.Rename(src, filepath.Join(e.root, "archive", "moved.pdf"))
	if _, err := d.undo(t, fileID); code(err) != control.CodeConflict {
		t.Errorf("undo of a moved file: %v", err)
	}
	if got := e.files("review"); len(got) != 0 {
		t.Errorf("review: %v", got)
	}
	if _, err := d.undo(t, "999999"); code(err) != control.CodeNotFound {
		t.Errorf("unknown seq: %v", err)
	}
}

func TestReviewActionsRefused(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	d.settle(t, e)
	id := d.items(t)[0].id
	e.setKillSwitch(true)
	if _, err := d.resolve(t, id, ActionApprove, nil, 1); code(err) != control.CodeKillSwitch {
		t.Errorf("kill switch: %v", err)
	}
	e.setKillSwitch(false)
	d.do(func() { d.halt(HaltCircuitBreaker, "test") })
	if _, err := d.resolve(t, id, ActionApprove, nil, 1); code(err) != control.CodeHalted {
		t.Errorf("halted: %v", err)
	}
	if _, err := d.resolve(t, id, ActionUnfile, nil, 1); err != nil {
		t.Errorf("unfile moves nothing and is allowed while halted: %v", err)
	}
	if got := e.files("archive"); len(got) != 0 {
		t.Errorf("archive: %v", got)
	}
	// Socket: strict values, field errors as bad_request.
	h := func(args *control.ResolveArgs) error {
		_, err := d.Handle(context.Background(), control.Command{Name: "resolve", Args: args, Peer: control.Peer{UID: 501}})
		return err
	}
	if err := h(&control.ResolveArgs{ReviewID: id, Action: "file", Values: json.RawMessage(`{"category":"x","evil":1}`), Version: 2}); code(err) != control.CodeBadRequest {
		t.Errorf("unknown value key: %v", err)
	}
}

func TestDryRunItemsNotResolvable(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	e.inbox("brief.pdf", docgen.TextPDF(letterText))
	d.settle(t, e)
	id := d.items(t)[0].id
	if _, err := d.resolve(t, id, ActionFile, &ResolveValues{Category: "rechnung", Issuer: "Anna", Date: "2026-11-01"}, 1); code(err) != control.CodeConflict {
		t.Errorf("virtual item: %v", err)
	}
}

// FileItem files to the place the window shows, or nowhere (C137, SPEC-gui §18.6.3). TargetNames, from
// which the window computes it, names the same place.
func TestFileItemPlace(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	d.settle(t, e)
	it := d.items(t)[0]
	const place = "Rechnungen/2026/2026-11-03_Musterwerk_Rechnung.pdf"
	file := func(want string) (ResolveResult, error) {
		return d.FileItem(context.Background(), it.id, ActionApprove, nil, 1, "pc:test", func(rel string) bool { return rel == want })
	}
	before := len(e.events())
	if _, err := file("Rechnungen/2026/x.pdf"); !errors.Is(err, ErrTargetChanged) || code(err) != control.CodeConflict {
		t.Errorf("another place: %v", err)
	}
	if n := len(e.events()); n != before || len(e.files("archive")) != 0 {
		t.Errorf("something was written: %d events, before %d", n, before)
	}
	if got := d.items(t)[0]; got.status != "open" || got.version != 1 {
		t.Errorf("item: %+v", got)
	}
	v := ResolveValues{Category: "rechnung", Issuer: "Musterwerk", Date: "2026-11-03"}
	date, _ := dates.Parse(v.Date)
	if dir, names, errs := TargetNames(d.cfg.Policy, v, date, nil, nil, invoiceText, "pdf"); len(errs) != 0 || dir+"/"+names[0] != place {
		t.Errorf("computed: %s %v %v", dir, names, errs)
	}
	if res, err := file(place); err != nil || res.Target != place {
		t.Errorf("the place on the screen: %+v %v", res, err)
	}
	rr := eventsNamed(e.events(), "review_resolved")
	if len(rr) != 1 || rr[0].ActorID == nil || *rr[0].ActorID != "pc:test" {
		t.Errorf("review_resolved: %v", rr)
	}
}

// Several documents approved at once go to the places the list showed, or nowhere (C221): the list stands
// still while documents are selected.
func TestBulkApprovePlace(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	e.inbox("a.pdf", docgen.TextPDF(invoiceText))
	e.inbox("b.pdf", docgen.TextPDF(invoiceText+"\nKopie"))
	d.settle(t, e)
	it := d.items(t)
	if len(it) != 2 {
		t.Fatalf("items: %+v", it)
	}
	approve := func(places ...string) BulkResult {
		t.Helper()
		var items []BulkItem
		for i, place := range places {
			items = append(items, BulkItem{ID: it[i].id, Version: 1, Wanted: func(rel string) bool { return rel == place }})
		}
		res, err := d.BulkApproveItems(context.Background(), items, "pc:test")
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	const place = "Rechnungen/2026/2026-11-03_Musterwerk_Rechnung.pdf"
	if res := approve("Alt/2026/x.pdf", place); len(res.Done) != 0 || res.Failed != it[0].id || !errors.Is(res.Err, ErrTargetChanged) {
		t.Errorf("the scheme has changed: %+v", res)
	}
	if recs := e.events(); len(eventsNamed(recs, "review_resolved")) != 0 || len(e.files("archive")) != 0 || slices.ContainsFunc(recs, func(r journal.Record) bool {
		return r.Event == "action_intent" && r.Actor == journal.ActorUser
	}) {
		t.Error("a decision or a move was written")
	}
	// The list showed the same free name for both; the second one would silently get another.
	if res := approve(place, place); len(res.Done) != 1 || res.Done[0].Target != place || res.Failed != it[1].id || !errors.Is(res.Err, ErrTargetChanged) {
		t.Errorf("the same name: %+v", res)
	}
	if got := e.files("archive"); len(got) != 1 {
		t.Errorf("archive: %v", got)
	}
}
