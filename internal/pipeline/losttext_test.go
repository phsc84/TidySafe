package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

const (
	gardener = "Gartenbau Muster GmbH\nIBAN LI21 9999 9000 0007 7700 1"
	bank     = "Sparkasse Beispiel\nIhre Zahlung\nIBAN LI21 9999 9000 0007 7700 1" // names the gardener's account
)

func letterOf(sender string, day int) []byte {
	return docgen.TextPDF(fmt.Sprintf("%s\nBeleg %d\nDatum: %02d.11.2026", sender, day, day))
}

// twoOfGardener files two letters of a sender and returns their IDs.
func twoOfGardener(t *testing.T, e *env, d *running) (ids []string) {
	t.Helper()
	d.next(t, e, "a1.pdf", letterOf(gardener, 1))
	d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Gartenbau Muster", Date: "2026-11-01"})
	if r := d.next(t, e, "a2.pdf", letterOf(gardener, 2)); r.Counts.Filed != 1 {
		t.Fatalf("the known sender is not recognized: %+v", r.Counts)
	}
	for day := 1; day <= 2; day++ {
		ids = append(ids, d.queryStr(t, `SELECT file_id FROM files WHERE doc_date = ?`, fmt.Sprintf("2026-11-%02d", day)))
	}
	return ids
}

// loseText removes or damages the text of a document in the cache.
func (d *Daemon) loseText(t *testing.T, id string, damage bool) {
	t.Helper()
	must(t, os.Remove(d.textFile(id)))
	if damage {
		must(t, os.WriteFile(d.textFile(id), []byte("damaged"), 0o600))
	}
}

// A reference whose text is lost must not count as one that does not name its sender: a letter of somebody
// else would be filed as one of the sender, in live mode without a question (§10.8, C247). The text is read
// again, and the sender is recognized as before.
func TestLostTextIsReadAgain(t *testing.T) {
	for _, c := range []struct {
		name   string
		lost   int
		damage bool
	}{{"both lost", 2, false}, {"one lost", 1, false}, {"one damaged", 1, true}} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.setPolicy("mode: dry_run", "mode: live")
			d := e.startProcessing(t)
			ids := twoOfGardener(t, e, d)
			method := d.fileRow(t, ids[0])["method"]
			d.stop()
			for _, id := range ids[:c.lost] {
				d.loseText(t, id, c.damage)
			}
			read := e.count("extraction_done", nil)

			d = e.startProcessing(t)
			if r := d.next(t, e, "b.pdf", letterOf(bank, 5)); r.Counts.Filed != 0 || r.Counts.Review != 1 {
				t.Errorf("filed as the known sender: %v", e.files("archive"))
			}
			d.sync(t, e)
			for _, id := range ids {
				if d.cachedText(id) == "" {
					t.Error("the text was not read again")
				}
			}
			if n := e.count("extraction_done", nil) - read; n != c.lost+1 { // and the new document
				t.Errorf("%d documents read, want %d", n, c.lost+1)
			}
			if got := d.fileRow(t, ids[0])["method"]; got != method {
				t.Errorf("filed by %q, now %q", method, got)
			}
			if r := d.next(t, e, "a3.pdf", letterOf(gardener, 6)); r.Counts.Filed != 1 {
				t.Errorf("the known sender is no longer recognized: %+v", r.Counts)
			}
		})
	}
}

// A document that cannot be read again counts as one without a text: it does not keep TidySafe from
// recognizing senders. index-archive tries it again.
func TestLostTextThatCannotBeRead(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	ids := twoOfGardener(t, e, d)
	d.sync(t, e)
	d.stop()
	d.loseText(t, ids[0], false)

	d = e.startProcessing(t)
	var tool string
	d.do(func() {
		tool, d.run.extractor.Opts.Tools.Pdfinfo = d.run.extractor.Opts.Tools.Pdfinfo, "/usr/bin/false"
		d.run.sync.next = time.Time{}
		d.syncTick()
		d.run.extractor.Opts.Tools.Pdfinfo = tool
	})
	if !d.run.sync.unreadable[ids[0]] || d.run.sync.unreadable[ids[1]] {
		t.Errorf("not readable: %v", d.run.sync.unreadable)
	}
	if r := d.next(t, e, "b.pdf", letterOf(bank, 5)); r.Counts.Filed != 0 || r.Counts.Review != 1 {
		t.Errorf("filed as the known sender: %v", e.files("archive"))
	}
	if r := d.next(t, e, "a3.pdf", letterOf(gardener, 6)); r.Counts.Filed != 1 {
		t.Errorf("the known sender is no longer recognized: %+v", r.Counts)
	}
	if d.cachedText(ids[0]) != "" {
		t.Error("tried more than once")
	}
	if r := d.mustIndex(t, control.IndexArchiveArgs{}); r.Errors != 0 || d.cachedText(ids[0]) == "" {
		t.Errorf("index-archive does not read it again: %+v", r)
	}
}

// Only a failure counts as not readable, not a reading that was broken off or a file that changed meanwhile.
func TestLostTextTriedAgain(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	ids := twoOfGardener(t, e, d)
	d.stop()
	d.loseText(t, ids[0], false)
	d = e.startProcessing(t)
	d.do(func() {
		w, err := d.walkArchive()
		if err != nil {
			t.Error(err)
			return
		}
		d.queue <- job{fn: func() (any, error) { return nil, nil }, reply: make(chan jobResult, 1)}
		if lost, all, err := d.lostTexts(w); len(lost) != 0 || all || err != nil {
			t.Errorf("went on while the user waits: %v, %v, %v", lost, all, err)
		}
		<-d.queue
		lost, all, err := d.lostTexts(w)
		if len(lost) != 1 || lost[0].knownID != ids[0] || !all || err != nil {
			t.Errorf("lost: %v, %v, %v", lost, all, err)
			return
		}
		ended, cancel := context.WithCancel(t.Context())
		cancel()
		if err := d.importQueued(ended, lost[0], &IndexArchiveResult{}); err == nil {
			t.Error("read although it was broken off")
		}
		changed := lost[0]
		changed.file.info.Identity.MTimeNs++
		if err := d.importQueued(t.Context(), changed, &IndexArchiveResult{}); !errors.Is(err, errChangedSinceScan) {
			t.Errorf("a file that changed: %v", err)
		}
		if !d.textLost(ids[0]) {
			t.Error("not tried again")
		}
		if err := d.importQueued(t.Context(), lost[0], &IndexArchiveResult{}); err != nil {
			t.Error(err)
		}
		if d.textLost(ids[0]) || d.textMissing(ids[0]) {
			t.Error("still lost")
		}
	})
}

// What a reference without a text means for the next document (§10.8, C247).
func TestReferenceWithoutText(t *testing.T) {
	const known, unknown = "Telemuster AG\nKunde anna@example.net", "Zahnarztpraxis Beispiel\nPatientin anna@example.net"
	for _, c := range []struct {
		name       string
		chars      int // of the text when it was read; -1: never read
		unreadable bool
		matches    bool // the sender's next document is recognized
	}{
		{"never read", -1, false, true},
		{"a photo without words", 0, false, true},
		{"lost", 80, false, false},
		{"lost, and cannot be read again", 80, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newEnv(t).start()
			ref := archived{rel: "Rechnungen/2026/a.pdf", method: "user", category: "rechnung", issuer: "Telemuster", date: "2026-11-01", text: known}
			second, without := ref, ref
			second.rel, without.rel, without.text = "Rechnungen/2026/b.pdf", "Rechnungen/2026/c.pdf", ""
			ids := d.knows(t, ref, second, without)
			d.do(func() {
				if _, err := d.ix.DB().Exec(`UPDATE files SET issuer_text = 'telemuster'`); err != nil {
					t.Error(err)
				}
				if c.chars >= 0 {
					d.put("extraction_done", ids[2], map[string]any{"text_chars": c.chars, "sender_keys": []any{}})
				}
				d.run.sync.unreadable[ids[2]] = c.unreadable
				match := func(text string) bool {
					pr, _ := d.archiveMatch(&study{fileID: fmt.Sprintf("%064x", 99), name: "neu.pdf", facts: d.factsOf(extract.TypePDF, text)})
					return pr != nil
				}
				if match(unknown) {
					t.Error("an unknown sender is taken for the known one")
				}
				if got := match(known); got != c.matches {
					t.Errorf("the known sender is recognized: %v, want %v", got, c.matches)
				}
			})
		})
	}
}

// Nothing speaks for a sender none of whose documents has a text.
func TestContradictsWithoutText(t *testing.T) {
	d := newEnv(t).start()
	ids := d.knows(t, archived{rel: "a.pdf", method: "user", category: "rechnung", issuer: "Telemuster", date: "2026-11-01"})
	d.do(func() {
		refs := []reference{{fileID: ids[0], issuer: "Telemuster", issuerText: "telemuster"}}
		if !d.contradicts(refs, issuerKey("Telemuster"), "Telemuster AG", "telemuster ag", 1) {
			t.Error("a sender without a readable document is confirmed")
		}
	})
}
