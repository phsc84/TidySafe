package pipeline

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/rules"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Conditions of which only one is met, or all but one: what the tests of whole runs don't tell apart.

// TestHaltFileOfAnother: a halt.json counts, also when the journal knows of no halt (I9).
func TestHaltFileOfAnother(t *testing.T) {
	e := newEnv(t)
	must(t, writeHalt(filepath.Join(e.root, "state"), HaltState{Reason: "by hand"}))
	if got := e.start().haltReason(); got != "by hand" {
		t.Errorf("halted: %q", got)
	}
}

// TestPolicyRefusedTwice: a policy that is refused again after a good one is reported again.
func TestPolicyRefusedTwice(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	for range 2 {
		e.writePolicy(e.src + "\nbroken: [")
		if _, err := d.cmd(t, "reload"); code(err) != control.CodeBadRequest {
			t.Errorf("a wrong policy: %v", err)
		}
		if got := d.attention(t); got != "config_rejected:critical" {
			t.Errorf("refused: %q", got)
		}
		e.writePolicy(e.src)
		_, err := d.cmd(t, "reload")
		must(t, err)
		if got := d.attention(t); got != "" {
			t.Errorf("corrected: %q", got)
		}
	}
}

// TestUploadsSwitchedOff: what the agent reported before says nothing once it is switched off.
func TestUploadsSwitchedOff(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	d.do(func() { d.ingest.notDownloaded, d.ingest.notDownloadedSince = 2, d.clk.Now() })
	e.clk.Advance(1000 * time.Hour)
	if got := d.attention(t); got != "" {
		t.Errorf("%q", got)
	}
}

// TestCacheWhileHalted: the cache is not looked at while TidySafe is halted, and at once afterwards.
func TestCacheWhileHalted(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	orphan := d.textFile(strings.Repeat("ab", 32))
	must(t, os.MkdirAll(filepath.Dir(orphan), 0o700))
	must(t, os.WriteFile(orphan, []byte("x"), 0o600))
	must(t, os.Chtimes(orphan, e.clk.Now(), e.clk.Now()))
	e.clk.Advance((CacheDays + 1) * 24 * time.Hour)
	there := func() bool { _, err := os.Stat(orphan); return err == nil }
	d.do(func() { d.halt(HaltCircuitBreaker, "test"); d.cacheTick() })
	if !there() {
		t.Error("removed while halted")
	}
	_, err := d.cmd(t, "resume")
	must(t, err)
	if d.do(d.cacheTick); there() {
		t.Error("still there after the halt")
	}
}

// TestFolderOfARule: a file of the archive is read for the rules only in the main folder of a rule in force.
func TestFolderOfARule(t *testing.T) {
	d := newEnv(t).startProcessing(t)
	d.do(func() {
		for rel, want := range map[string]bool{
			"Rechnungen/Strom 2026.pdf": true, "rechnungen/alt/Strom 2026.pdf": true, "Rechnungen/Strom.pdf": false,
			"Privat/Strom 2026.pdf": false,
		} {
			if d.byRules(rel) != want {
				t.Errorf("%s: %v", rel, !want)
			}
		}
		old := d.run.rules
		off := *old
		off.File.Rules = slices.Clone(off.File.Rules)
		for i := range off.File.Rules {
			off.File.Rules[i].Enabled = new(bool)
		}
		d.run.rules = &off
		if d.byRules("Rechnungen/Strom 2026.pdf") {
			t.Error("a rule that is switched off")
		}
		d.run.rules = old
	})
}

// TestClientOfADocument: the key of a client needs the number of one client in the text.
func TestClientOfADocument(t *testing.T) {
	_, d := bankEnv(t)
	d.do(func() {
		for text, want := range map[string]int{"Kunde 0012345": 1, "Kunde 0067890": 1, "Kunde 0099999": 0, "0012345 und 0067890": 0} {
			if got := d.docKeys(nil, text); len(got) != want {
				t.Errorf("%s: %v", text, got)
			}
		}
	})
}

// TestConfirmOfNoDocument: a file whose name, content or kind isn't that of a document is refused.
func TestConfirmOfNoDocument(t *testing.T) {
	s := newShelf(t)
	pdf := docgen.TextPDF(strom + "05.10.2026")
	for rel, data := range map[string][]byte{"Alt/kind.jpg": pdf, "Alt/content.pdf": []byte("\x00\x01no document\xFF")} {
		id, v := s.running.tracked(t, s.e, rel, data)
		s.refuses(t, rel, control.CodeConflict, "cannot be read as a document", func() error {
			_, err := s.ConfirmFile(t.Context(), id, v, ConfirmValues{Category: "rechnung", Issuer: "A", Date: "2026-10-05"}, "pc:TEST")
			return err
		})
	}
}

// TestSyncPasses: a pass counts when nothing is left, and a file that can't be read is not left.
func TestSyncPasses(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t, func(o *Options) { o.IndexSlice = -1 }) // one file per pass
	e.archive("Neu/broken.pdf", []byte("%PDF-1.4 broken"))
	e.archive("Neu/z.txt", []byte("Notiz"))
	for n, want := range []struct {
		passes  int
		pending bool
	}{{0, false}, {0, true}, {0, true}, {1, false}, {1, false}} { // the broken one is tried a second time, not a third
		d.do(func() {
			if got := d.run.sync; got.passes != want.passes || got.pending != want.pending {
				t.Errorf("after %d: %d passes, pending %v", n, got.passes, got.pending)
			}
			d.syncTick()
		})
	}
}

// TestSendersOfOneIBAN: the text tells senders apart who share an IBAN, else the latest three documents do, and
// else both are proposed (§10.8 step 2, C44).
func TestSendersOfOneIBAN(t *testing.T) {
	const iban = "LI2199999000000777001"
	look := func(text string, senders ...string) (issuer string, open []string) {
		d := newEnv(t).start()
		var docs []archived
		for i, s := range senders { // later ones are newer
			docs = append(docs, archived{rel: "Rechnungen/2026/" + string(rune('a'+i)) + ".pdf", method: "user", category: "rechnung", issuer: s,
				date: "2026-10-0" + string(rune('1'+i)), dir: "Rechnungen/{year}", name: "{date}", text: "Beitrag"})
		}
		ids := d.knows(t, docs...)
		d.do(func() {
			if _, err := d.ix.DB().Exec(`UPDATE files SET issuer_text = lower(issuer)`); err != nil {
				t.Error(err)
			}
			for _, k := range d.senderKeys([]string{iban}) {
				for _, id := range ids {
					_, err := d.ix.DB().Exec(`INSERT INTO sender_keys(file_id, kind, hash) VALUES (?, ?, ?)`, id, k.Kind, k.Hash)
					if err != nil {
						t.Error(err)
					}
				}
			}
			s := &study{fileID: strings.Repeat("f", 64), name: "scan.pdf", facts: extract.Facts{Text: text, TextHead: text, IBANs: []string{iban}}} // folded already
			if got, _ := d.archiveMatch(s); got != nil {
				issuer, open = got.Issuer, got.Issuers
			}
		})
		return issuer, open
	}
	if got, open := look("Beitrag schule", "Schule", "Feuerwehr", "Feuerwehr", "Feuerwehr"); got != "Schule" || open != nil {
		t.Errorf("the text names one: %q %v", got, open)
	}
	if got, open := look("Beitrag", "Schule", "Feuerwehr", "Feuerwehr", "Feuerwehr"); got != "Feuerwehr" || open != nil {
		t.Errorf("the latest agree: %q %v", got, open)
	}
	if got, open := look("Beitrag", "Schule", "Feuerwehr"); got != "" || len(open) != 2 {
		t.Errorf("nothing tells them apart: %q %v", got, open)
	}
	if got, open := look("Beitrag", "Schule"); got != "Schule" || open != nil {
		t.Errorf("one sender: %q %v", got, open)
	}
}

// TestSenderPrintedDifferently: a rule needs the sender as it is printed, not one that is only like it.
func TestSenderPrintedDifferently(t *testing.T) {
	d := newEnv(t).startProcessing(t)
	for head, want := range map[string]string{
		"Musterwerk Energie AG\nRechnung": "Musterwerk Energie", "MUSTERWERK ENERGIE AG": "MUSTERWERK ENERGIE",
		"Musterwerk-Energie AG\nRechnung": "", "Rechnung": "",
	} {
		got := ""
		d.do(func() {
			for _, c := range d.ruleConditions(RuleDraft{Category: "rechnung", Issuer: "Musterwerk Energie"}, rules.Doc{Text: head, TextHead: head}, nil) {
				if c.Key == CondSender {
					got = c.Value
				}
			}
		})
		if got != want {
			t.Errorf("%q: %q, want %q", head, got, want)
		}
	}
}
