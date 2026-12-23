package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

func (f *fakeBackend) TrashItem(_ context.Context, id string, back bool, version int64, actor string) error {
	f.calls = append(f.calls, call{id: id, action: map[bool]string{false: "delete", true: "return"}[back], version: version, actor: actor})
	return f.err
}

func (f *fakeBackend) RestoreFile(_ context.Context, id string, version int64, actor string) (pipeline.UndoResult, error) {
	f.calls = append(f.calls, call{id: id, action: "restore", version: version, actor: actor})
	return pipeline.UndoResult{ReviewID: "rv-000001"}, f.err
}

func (f *fakeBackend) EmptyTrash(_ context.Context, upTo int64, actor string) (pipeline.EmptyResult, error) {
	f.calls = append(f.calls, call{action: "empty", version: upTo, actor: actor})
	return f.emptied, f.err
}

func TestBin(t *testing.T) {
	u := trashUI(t)
	b := get[wire.Bin](u, "/v1/bin")
	if len(b.Rows) != 2 || b.At.Total != 2 || b.From != 50 || b.UpTo != 60 || !b.CanEmpty || !b.Rows[0].CanRestore || b.Rows[1].CanRestore ||
		b.Rows[0].Until != "2027-01-06" || b.Rows[0].Version != 60 || strings.Contains(b.Rows[0].Name, "9000 0001") {
		t.Errorf("%+v", b)
	}
	stop := errors.New("disk")
	for _, tc := range []struct {
		res  pipeline.EmptyResult
		err  error
		want string
		tone wire.Tone
	}{
		{pipeline.EmptyResult{Removed: 2}, nil, "emptied. 2 documents were removed for good", wire.ToneOK},
		{pipeline.EmptyResult{Removed: 1, Kept: 1}, nil, "1 stayed in the bin", wire.ToneWarning},
		{pipeline.EmptyResult{Removed: 1}, stop, "the others are still in the bin", wire.ToneWarning},
	} {
		u.backend.emptied, u.backend.err = tc.res, tc.err
		d, _ := pageOf[wire.Done](t, u.v1("POST", "/v1/bin/empty", wire.EmptyRequest{UpTo: 60}))
		if c := u.backend.calls[len(u.backend.calls)-1]; !strings.Contains(d.Message, tc.want) || d.Tone != tc.tone || c.version != 60 || c.actor != "pc:TEST-PC" {
			t.Errorf("%+v %+v", d, c)
		}
	}
	u.backend.err = nil
	u.backend.view.Policy.Runtime.Mode = config.ModeDryRun
	if b := get[wire.Bin](u, "/v1/bin"); b.CanEmpty || b.Rows[0].CanRestore {
		t.Error("dry run")
	}
}

// trashUI: fileA was deleted while it waited.
func trashUI(t *testing.T) *testUI {
	u := newDocumentsUI(t)
	u.exec(`UPDATE files SET status = 'gone', root = 'trash', rel_path = 'aaaaaaaaaaaa_scan.pdf', last_seq = 60 WHERE file_id = ?`, fileA)
	u.exec(`UPDATE review_items SET status = 'trashed', version = 4 WHERE id = 'rv-000001'`)
	u.exec(`INSERT INTO trash(rel_path, file_id, review_id, seq, at, why) VALUES ('aaaaaaaaaaaa_scan.pdf', ?, 'rv-000001', 60, '2026-12-07T08:30:00.000Z', 'delete'),
		('old.pdf', ?, 'rv-000009', 50, '2026-12-06T08:30:00.000Z', 'return')`, fileA, fileB) // fileB has arrived again
	u.event(60, "2026-12-07T08:30:00.000Z", "action_result", fileA, `{"op":"delete","status":"ok","dst":{"root":"trash","path":"aaaaaaaaaaaa_scan.pdf"}}`)
	return u
}

func TestTrashActions(t *testing.T) {
	u := newReviewUI(t)
	for id, want := range map[string]bool{"rv-000001": true, "rv-000004": false} { // rv-000004 is virtual
		if got := u.item(id).CanDelete; got != want {
			t.Errorf("%s: can delete %v", id, got)
		}
	}
	for path, want := range map[string]string{"delete": " was deleted. You can restore it from the Bin until ", "return": " was moved back to Downloads."} {
		d, _ := pageOf[wire.Done](t, u.v1("POST", "/v1/waiting/rv-000001/"+path, wire.VersionRequest{Version: 3}))
		c := u.backend.calls[len(u.backend.calls)-1]
		if !strings.Contains(d.Message, want) || strings.Contains(d.Message, "9000 0001") || d.Next == nil || d.Next.ID != "rv-000002" ||
			c.id != "rv-000001" || c.action != path || c.version != 3 || c.actor != "pc:TEST-PC" {
			t.Errorf("%s: %+v %+v", path, d, c)
		}
	}
	d, _ := pageOf[wire.Done](t, u.v1("POST", "/v1/documents/"+fileA+"/restore", wire.VersionRequest{Version: 60}))
	if d.Next == nil || d.Next.ID != "rv-000001" || u.backend.calls[len(u.backend.calls)-1].action != "restore" {
		t.Errorf("restore: %+v", d)
	}
	u.backend.view.Policy.Runtime.Mode = config.ModeDryRun
	if u.item("rv-000001").CanDelete {
		t.Error("dry run")
	}
}

func TestTrashShown(t *testing.T) {
	u := trashUI(t)
	doc := get[wire.Document](u, "/v1/documents/"+fileA)
	if doc.Trash == nil || !doc.Trash.CanRestore || doc.Status != "In the bin" || !doc.Available || doc.Version != 60 ||
		!strings.Contains(doc.Trash.Text, "2026-12-07") || !strings.Contains(doc.Trash.Text, "until 2027-01-06") {
		t.Errorf("%+v", doc)
	}
	if last := doc.Steps[len(doc.Steps)-1]; last.Title != "You deleted it" || last.Who != byYou {
		t.Errorf("step: %+v", last)
	}
	if it := u.item("rv-000001"); it.CanFile || it.CanDelete || it.CanReopen || !strings.Contains(it.Note, "in the bin") {
		t.Errorf("item: %+v", it)
	}
	for filter, n := range map[string]int{"trash": 1, "returned": 0, "removed": 0} {
		if l := get[wire.Documents](u, "/v1/documents?result="+filter); len(l.Rows) != n || l.Problem != "" {
			t.Errorf("%s: %+v", filter, l.Rows)
		}
	}
	u.exec(`UPDATE trash SET why = 'return'`)
	if l := get[wire.Documents](u, "/v1/documents?result=returned"); len(l.Rows) != 1 || l.Rows[0].Result != "Moved to Downloads" {
		t.Errorf("%+v", l.Rows)
	}
}
