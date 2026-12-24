// Package corpus makes the journal of an archive of any size, for measuring (docs/SPEC-refactoring.md).
// Everything in it is invented (I14); the same size gives the same records.
package corpus

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/phsc84/tidysafe/internal/journal"
)

// start is when the first document arrives; one follows every hour.
var start = time.Date(2024, 1, 1, 6, 0, 0, 0, time.UTC)

// EventsPerDocument is about how many records a document leaves.
const EventsPerDocument = 8

type maker struct {
	recs []journal.Record
	at   time.Time
	err  error
}

func (m *maker) add(event, actor, fileID string, data map[string]any) {
	if m.err != nil {
		return
	}
	prev := ""
	if n := len(m.recs); n > 0 {
		prev = m.recs[n-1].Hash
	}
	m.at = m.at.Add(time.Second)
	ev := journal.Event{Event: event, Actor: actor, FileID: fileID, Data: data}
	if actor == journal.ActorUser {
		ev.ActorID = "pc:TEST-PC"
	}
	var r journal.Record
	r, m.err = journal.NewRecord(ev, int64(len(m.recs)+1), m.at, prev)
	m.recs = append(m.recs, r)
}

// FileID is the ID of document n.
func FileID(n int) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "document %d", n))
	return hex.EncodeToString(sum[:])
}

// Records is the journal of an archive with this many documents that came in through the inbox. One in
// five waited for the user, and the last ten still do.
func Records(documents int) ([]journal.Record, error) {
	m := &maker{}
	categories := []string{"rechnung", "steuern", "kontoauszug", "versicherung"}
	for n := range documents {
		m.at = start.Add(time.Duration(n) * time.Hour)
		id, category := FileID(n), categories[n%len(categories)]
		sender := fmt.Sprintf("Muster %d AG", n%97)
		place := func(root string) map[string]any {
			return map[string]any{"root": root, "path": fmt.Sprintf("%s/%d/%s %05d.pdf", category, m.at.Year(), sender, n)}
		}
		asks := n%5 == 0
		m.add("file_detected", journal.ActorDaemon, id, map[string]any{"original_name": fmt.Sprintf("scan %05d.pdf", n), "size": 50000 + n, "type": "pdf"})
		m.add("extraction_done", journal.ActorDaemon, id, map[string]any{"page_count": 2, "method": "text",
			"sender_keys": []any{map[string]any{"kind": "iban", "hash": FileID(-1 - n%97)}}})
		m.add("classification", journal.ActorDaemon, id, map[string]any{"method": "archive", "category": category, "issuer": sender})
		decision := map[string]any{"decision": "file", "date": m.at.Format(time.DateOnly), "issuer_text": sender, "mode": "supervised", "op": "file"}
		op, root := "file", "archive_root"
		if asks {
			decision["decision"], op, root = "review", "to_review", "review"
		}
		m.add("decision", journal.ActorDaemon, id, decision)
		m.add("action_intent", journal.ActorDaemon, id, map[string]any{"op": op, "src": map[string]any{"root": "inbox", "path": "scan.pdf"}, "dst": place(root)})
		m.add("action_result", journal.ActorDaemon, id, map[string]any{"op": op, "status": "ok", "dst": place(root)})
		if asks {
			review := fmt.Sprintf("rv-%06d", n+1)
			m.add("review_created", journal.ActorDaemon, id, map[string]any{"review_id": review, "reason": "supervised", "fields": []any{},
				"proposal": map[string]any{"method": "archive", "category": category}, "virtual": false})
			if n < documents-50 {
				m.add("review_resolved", journal.ActorUser, "", map[string]any{"review_id": review, "action": "approve", "issuer_text": sender,
					"values": map[string]any{"category": category, "issuer": sender}, "corrected": false})
				m.add("action_result", journal.ActorDaemon, id, map[string]any{"op": "resolve", "status": "ok", "dst": place("archive_root")})
			}
		}
		m.add("run_finished", journal.ActorDaemon, "", map[string]any{"duration_ms": 900, "counts": map[string]any{"filed": 1, "review": 0, "errors": 0}})
	}
	return m.recs, m.err
}

// WriteJournal writes the records as monthly files into dir, the way the daemon does.
func WriteJournal(dir string, recs []journal.Record) error {
	files := map[string][]byte{}
	for _, r := range recs {
		line, err := journal.Canonicalize(r)
		if err != nil {
			return err
		}
		name := r.TS[:len("2024-01")] + ".jsonl"
		files[name] = append(append(files[name], line...), '\n')
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			return err
		}
	}
	return nil
}
