package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// The values the user enters or approves (§14.1, §11.1, C44, C48), and what the pages count.

// TestApproveIncomplete: a proposal in which something is open can't be approved, whatever it is.
func TestApproveIncomplete(t *testing.T) {
	s := newShelf(t)
	approve := func() error { _, err := s.resolve(t, s.open.id, ActionApprove, nil, 1); return err }
	before := s.queryStr(t, `SELECT proposal_json FROM review_items WHERE id = ?`, s.open.id)
	for _, field := range []string{"category", "issuer", "date", ""} {
		s.do(func() {
			if field == "" {
				s.ix.DB().Exec(`UPDATE review_items SET proposal_json = NULL WHERE id = ?`, s.open.id)
				return
			}
			s.ix.DB().Exec(`UPDATE review_items SET proposal_json = json_remove(?, '$.' || ?) WHERE id = ?`, before, field, s.open.id)
		})
		state := s.e.where(t, s.running)
		var fe FieldErrors
		if err := approve(); !errors.As(err, &fe) || fe["proposal"] == "" || s.e.where(t, s.running) != state {
			t.Errorf("without %q: %v", field, err)
		}
	}
	s.do(func() { s.ix.DB().Exec(`UPDATE review_items SET proposal_json = ? WHERE id = ?`, before, s.open.id) })
	if err := approve(); err != nil {
		t.Errorf("complete: %v", err)
	}
}

func TestCheckValues(t *testing.T) {
	d := paymentsEnv(t)
	p, now := d.cfg.Policy, time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	ok := ResolveValues{Category: "rechnung", Issuer: "Laden", Date: "2026-11-05", Payment: "Karte"}
	with := func(change func(v *ResolveValues)) ResolveValues { v := ok; change(&v); return v }
	long := strings.Repeat("a", 100)
	for _, c := range []struct {
		name  string
		v     ResolveValues
		known bool
		wrong string // the fields
	}{
		{"complete", ok, true, ""},
		{"no category", with(func(v *ResolveValues) { v.Category = "x" }), true, "category"},
		{"no sender", with(func(v *ResolveValues) { v.Issuer = "" }), true, "issuer"},
		{"no date", with(func(v *ResolveValues) { v.Date = "5.11.2026" }), true, "date"},
		{"too far ahead", with(func(v *ResolveValues) { v.Date = "2027-01-08" }), true, "date"},
		{"the day on which it begins", ResolveValues{Category: "steuern", Issuer: "Amt", Date: "2027-03-01"}, true, ""},
		{"another day after the window", ResolveValues{Category: "steuern", Issuer: "Amt", Date: "2027-03-02"}, true, "date"},
		{"as far ahead as allowed", with(func(v *ResolveValues) { v.Date = "2027-01-07" }), true, ""},
		{"paid in a month", with(func(v *ResolveValues) { v.Date = "2026-11" }), true, "date"},
		{"another document in a month", ResolveValues{Category: "steuern", Issuer: "Amt", Date: "2026-11"}, true, ""},
		{"no payment", with(func(v *ResolveValues) { v.Payment = "Bar" }), true, "payment"},
		{"a new account", ResolveValues{Category: "steuern", Issuer: "Amt", Date: "2026-11"}, false, "dir"},
		{"a new account with its folder", ResolveValues{Category: "steuern", Issuer: "Amt", Date: "2026-11", Dir: "Neu"}, false, ""},
		{"a folder outside", with(func(v *ResolveValues) { v.Dir = "../x" }), true, "dir"},
		{"a wrong name", with(func(v *ResolveValues) { v.Name = "a/b" }), true, "name"},
		{"a wrong suffix", with(func(v *ResolveValues) { v.Suffix = "a/b" }), true, "suffix"},
		{"name and suffix together too long", with(func(v *ResolveValues) { v.Name, v.Suffix = long, long }), true, "suffix"},
		{"name and suffix", with(func(v *ResolveValues) { v.Name, v.Suffix = long[:naming.MaxBaseBytes-11], strings.Repeat("b", 10) }), true, ""},
	} {
		got, _, errs := CheckValues(p, c.v, c.known, "Police\nGültig ab: 01.03.2027", now)
		var wrong []string
		for f := range errs {
			wrong = append(wrong, f)
		}
		if strings.Join(wrong, " ") != c.wrong {
			t.Errorf("%s: %v, want %q", c.name, errs, c.wrong)
		}
		if c.wrong == "" && c.v.Category == "steuern" && got.Payment != "" {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	if v, _, errs := CheckValues(p, ResolveValues{Category: "steuern", Issuer: "Amt", Date: "2026-11", Payment: "Karte", Suffix: "_ zwei _"}, true, "", now); len(errs) != 0 || v.Payment != "" || v.Suffix != "zwei" {
		t.Errorf("tidied: %+v %v", v, errs)
	}
}

// TestTargetNames: the names that are tried, with the user's suffix and with the number of a taken name.
func TestTargetNames(t *testing.T) {
	d := newEnv(t).start()
	p, date := d.cfg.Policy, dates.Date{Y: 2026, M: 11, D: 5}
	names := func(v ResolveValues) string {
		dir, names, errs := TargetNames(p, v, date, nil, nil, "", "pdf")
		if len(errs) != 0 {
			return errs.Error()
		}
		return dir + ": " + strings.Join(names[:2], " ")
	}
	v := ResolveValues{Category: "rechnung", Issuer: "Laden", Date: "2026-11-05"}
	if got := names(v); got != "Rechnungen/2026: 2026-11-05_Laden_Rechnung.pdf 2026-11-05_Laden_Rechnung_2.pdf" {
		t.Error(got)
	}
	v.Suffix = "Anna"
	if got := names(v); got != "Rechnungen/2026: 2026-11-05_Laden_Rechnung_Anna.pdf 2026-11-05_Laden_Rechnung_Anna_2.pdf" {
		t.Error(got)
	}
	v.Name, v.Dir = "Meins", "Privat"
	if got := names(v); got != "Privat: Meins_Anna.pdf Meins_Anna_2.pdf" {
		t.Error(got)
	}
	for field, v := range map[string]ResolveValues{"dir": {Category: "none", Issuer: "Laden"}, "name": {Category: "none", Issuer: "Laden", Dir: "Privat"}} {
		if dir, names, errs := TargetNames(p, v, date, nil, nil, "", "pdf"); errs[field] == "" || dir != "" || names != nil {
			t.Errorf("%s: %q %v %v", field, dir, names, errs)
		}
	}
}

// TestUserIssuerText: a sender is recognized again by what stands in the document.
func TestUserIssuerText(t *testing.T) {
	d := newEnv(t).start()
	for _, c := range []struct {
		issuer, text string
		prop         *decide.Proposal
		want         string
	}{
		{"Muster AG", "An der MUSTER AG, Dorf", nil, "muster ag"},
		{"Muster AG", "An der Muster AGB", nil, ""},
		{"Muster AG", "An der Muster AGB", &decide.Proposal{IssuerText: "dorf"}, "dorf"},
		{"AG", "Die AG", nil, ""}, // too short to tell senders apart
		{"Übermut", "vübermut Übermut", nil, "übermut"},
		{"", "Text", nil, ""},
	} {
		if got := d.userIssuerText(c.issuer, c.text, c.prop); got != c.want {
			t.Errorf("%q in %q: %q, want %q", c.issuer, c.text, got, c.want)
		}
	}
}

// TestNoteKept: the user's suffix comes back with undo: from the name of a paid invoice, else from what was
// entered last (C48).
func TestNoteKept(t *testing.T) {
	d := paymentsEnv(t)
	id := strings.Repeat("a", 64)
	for i, suffix := range []string{"alt", "neu"} {
		d.do(func() {
			d.put("review_created", id, map[string]any{"review_id": fmt.Sprintf("rv-%06d", i+1), "reason": "no_rule", "virtual": false})
			d.put("review_resolved", id, map[string]any{"review_id": fmt.Sprintf("rv-%06d", i+1), "action": "file", "values": map[string]any{"suffix": suffix}, "version": 2})
		})
	}
	for _, c := range []struct{ category, base, want string }{
		{"rechnung", "Laden_2026-11-05_Anna_Karte", "Anna"}, {"rechnung", "Laden_2026-11-05_Karte", ""}, {"rechnung", "Anderes", "neu"},
		{"steuern", "Laden_2026-11-05_Anna_Karte", "neu"},
	} {
		d.do(func() {
			if got := d.noteOf(id, c.category, c.base); got != c.want {
				t.Errorf("%s %s: %q, want %q", c.category, c.base, got, c.want)
			}
		})
	}
}

// TestUndoTargets: undo takes the number of an event or the ID of a file. An ID that has only digits is no
// number.
func TestUndoTargets(t *testing.T) {
	s := newShelf(t)
	digits := strings.Repeat("7", 64)
	s.do(func() {
		s.ix.DB().Exec(`INSERT INTO files(file_id, first_seen, original_name, status, last_seq) VALUES (?, '', 'x.pdf', 'review', 1)`, digits)
	})
	none := s.queryInt(t, `SELECT MIN(seq) FROM events WHERE file_id IS NULL`)
	for target, want := range map[string]string{
		digits: "the file is review, not archived", "77777777777777777": "unknown file", "7777777777777777": "no file event with that seq",
		fmt.Sprint(none): "no file event with that seq", "x": "unknown file",
	} {
		if _, err := s.undo(t, target); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", target, err, want)
		}
	}
	seq := s.queryInt(t, `SELECT MAX(seq) FROM events WHERE file_id = ? AND event = 'action_result'`, s.archived.fileID)
	if _, err := s.undo(t, fmt.Sprint(seq)); err != nil {
		t.Error(err)
	}
	if u := last(s.e.events(), "undo"); fmt.Sprint(u["target_seq"]) != fmt.Sprint(seq) {
		t.Errorf("%v, want event %d", u, seq)
	}
}

// TestReviewIDs: an ID the index has in another form stops, and gives none a second time.
func TestReviewIDs(t *testing.T) {
	d := newEnv(t).start()
	next := func() (id string, err error) { d.do(func() { id, err = d.nextReviewID() }); return id, err }
	add := func(id string) {
		d.do(func() {
			d.ix.DB().Exec(`INSERT INTO review_items(id, file_id, created_seq, created_at, reason, status) VALUES (?, 'x', 1, '', 'no_rule', 'open')`, id)
		})
	}
	for _, want := range []string{"rv-000001", "rv-000042"} {
		if id, err := next(); id != want || err != nil {
			t.Errorf("%s %v, want %s", id, err, want)
		}
		add("rv-000041")
	}
	add("rv-x")
	if id, err := next(); err == nil || id != "" {
		t.Errorf("after an unknown one: %q %v", id, err)
	}
}

// TestConfirmPaidInvoice: an invoice of the archive that the user confirms brings how it was paid (C44).
func TestConfirmPaidInvoice(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("payments: {}", "payments: {Hausbank: bank}")
	e.setPolicy(`  document:  "{date}_{issuer}_{label}"`, "  document:  \"{date}_{issuer}_{label}\"\n  paid: \"{sender}_{date}_{payment}\"")
	e.setPolicy("    dir: \"Rechnungen/{year}\"\n    template: document", "    dir: \"Rechnungen/{year}\"\n    template: paid")
	d := e.startProcessing(t)
	for name, want := range map[string]string{"Stromwerk_2026-10-01_Hausbank": "Hausbank", "Strom Oktober": ""} {
		id, v := d.tracked(t, e, "Alt/"+name+".pdf", docgen.TextPDF(strom+"01.10.2026\n"+name))
		if _, err := d.ConfirmFile(context.Background(), id, v, ConfirmValues{Category: "rechnung", Issuer: "Stromwerk", Date: "2026-10-01"}, "pc:TEST"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := d.queryStr(t, `SELECT COALESCE(payment, '') FROM files WHERE file_id = ?`, id); got != want {
			t.Errorf("%s: paid by %q, want %q", name, got, want)
		}
	}
}

// TestCountWithoutIndex: what can't be counted is no 0.
func TestCountWithoutIndex(t *testing.T) {
	d := newEnv(t).start()
	for _, table := range []string{"files", "events"} {
		d.do(func() {
			db := d.ix.DB()
			db.Exec(`ALTER TABLE ` + table + ` RENAME TO lost`)
			for _, mode := range []string{config.ModeLive, config.ModeDryRun} {
				if _, err := CountRange(db, mode, 0, 3000); err == nil {
					t.Errorf("%s: counted without %s", mode, table)
				}
			}
			db.Exec(`ALTER TABLE lost RENAME TO ` + table)
		})
	}
}

// TestSeenWithoutIndex: the cursor of the user is neither moved nor taken for 0 when it can't be read.
func TestSeenWithoutIndex(t *testing.T) {
	d := newEnv(t).start()
	d.do(func() { d.ix.DB().Exec(`ALTER TABLE meta RENAME TO lost`) })
	d.do(func() {
		if n, err := SeenSeq(d.ix.DB()); err == nil || errors.Is(err, sql.ErrNoRows) {
			t.Errorf("%d %v", n, err)
		}
	})
	if err := d.MarkSeen(context.Background(), 1, "pc:TEST"); err == nil {
		t.Error("marked")
	}
	d.do(func() { d.ix.DB().Exec(`ALTER TABLE lost RENAME TO meta`); d.indexBroken = true })
	if err := d.MarkSeen(context.Background(), 1, "pc:TEST"); codeOf(err) != control.CodeHalted {
		t.Errorf("without an index: %v", err)
	}
}

// TestSaveRulesNotWritten: rules that can't be read or written leave those in force as they are.
func TestSaveRulesNotWritten(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	dir := filepath.Join(e.root, "rules")
	path := filepath.Join(dir, RulesFile)
	old, err := os.ReadFile(path)
	must(t, err)
	next := strings.Replace(string(old), "priority: 50", "priority: 40", 1)
	save := func() (s RulesSaved, err error) {
		d.do(func() { s, err = d.saveRules([]byte(next), rulesVersion(old), "uid:501") })
		return s, err
	}
	inForce, events := d.rulesSHA256, len(e.events())
	must(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { os.Chmod(dir, 0o750) })
	if s, err := save(); codeOf(err) != control.CodeConflict || !strings.Contains(err.Error(), "could not be written") || s.Rules != 0 {
		t.Errorf("no right to write: %+v %v", s, err)
	}
	must(t, os.Chmod(dir, 0o750))
	must(t, os.Rename(path, path+".away"))
	if _, err := save(); err == nil {
		t.Error("no file, and no error")
	}
	must(t, os.Rename(path+".away", path))
	if b, _ := os.ReadFile(path); string(b) != string(old) || d.rulesSHA256 != inForce || len(e.events()) != events {
		t.Error("something changed")
	}
	if lines := ruleLines([]byte("version: 1\nnote: x\nrules:\n  - id: a\n  - id: b\n")); fmt.Sprint(lines) != "[4 5]" {
		t.Errorf("lines of the rules: %v", lines)
	}
	for _, text := range []string{"", "[", "- a", "version: 1", "rules: x", "rules:"} {
		if lines := ruleLines([]byte(text)); len(lines) != 0 {
			t.Errorf("%q: %v", text, lines)
		}
	}
}

// TestMatchBlock: the block for the tunnel user has to say everything that App. H wants.
func TestMatchBlock(t *testing.T) {
	block := "Match User " + TunnelUser + "\n"
	for k, v := range tunnelDirectives("8484") {
		block += "  " + k + " " + v + "\n"
	}
	for alive, want := range map[string]bool{"30": true, "1": true, "0": false, "-5": false, "x": false, "": false} {
		if err := checkMatchBlock([]byte(block+"  ClientAliveInterval "+alive+"\n"), "8484"); (err == nil) != want {
			t.Errorf("ClientAliveInterval %q: %v", alive, err)
		}
	}
	for name, b := range map[string]string{"no block": "ClientAliveInterval 30\n", "of another port": strings.ReplaceAll(block, "8484", "8485") + "ClientAliveInterval 30\n",
		"in another block": block + "Match User x\nClientAliveInterval 30\n"} {
		if err := checkMatchBlock([]byte(b), "8484"); err == nil {
			t.Errorf("%s: passed", name)
		}
	}
}

// TestCanceledSelfTest: a self-test nobody waits for ends after the document at hand.
func TestCanceledSelfTest(t *testing.T) {
	d := newEnv(t).start()
	ids := d.knows(t, archived{rel: "a.pdf"}, archived{rel: "b.pdf"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d.do(func() {
		v, err := d.Daemon.evalArchive(ctx, control.EvalArchiveArgs{})
		if res, _ := v.(EvalArchiveResult); err != nil || res.Next != ids[0] || res.NotReadable != 1 {
			t.Errorf("%+v %v", v, err)
		}
	})
}
