package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/rules"
	"github.com/phsc84/tidysafe/internal/rulesrepo"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Rules from a review item (M3.2, §14.2–§14.4).

func (e *env) realRulesRepo(t *testing.T) {
	t.Helper()
	dir := filepath.Join(e.root, "rules")
	os.RemoveAll(filepath.Join(dir, ".git"))
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@localhost", "commit", "-q", "-m", "start"}} {
		if out, err := exec.Command("/usr/bin/git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	e.setPolicy(e.root+"/tools/git", "/usr/bin/git")
}

func draftKeys(dr RuleDraft) string {
	var out []string
	for _, c := range dr.Conditions {
		k := c.Key + "=" + c.Value
		if c.Used {
			k += "*"
		}
		out = append(out, k)
	}
	return strings.Join(out, " | ")
}

// One bank sends statements and tax statements: the archive cannot tell them apart, a rule can.
func TestRuleFromReview(t *testing.T) {
	e := newEnv(t)
	e.realRulesRepo(t)
	m, opt := e.withModel(t, "dry_run") // rules can be made in dry run, too
	m.set(says("steuern", "Andere Bank", ""))
	e.archive("Steuern/2025/2025-12-31_Andere-Bank_Steuerdokument.pdf", docgen.TextPDF("Andere Bank\nSteuerauszug 2025\nDatum: 31.12.2025"))
	e.archive("Rechnungen/2026/2026-10-01_Andere-Bank_Rechnung.pdf", docgen.TextPDF("Andere Bank\nGebührenrechnung\nDatum: 01.10.2026"))
	e.archive("Rechnungen/2026/2026-10-02_Laden_Rechnung.pdf", docgen.TextPDF("Laden\nzahlbar an die Andere Bankgesellschaft\nDatum: 02.10.2026"))
	d := e.startProcessing(t, opt)
	d.syncAll(e)
	e.inbox("neu.pdf", docgen.TextPDF("Andere Bank\nSteuerauszug per 30.11.2026\nDatum: 30.11.2026"))
	d.settle(t, e)
	it := d.lastItem(t)
	ctx := context.Background()

	dr, err := d.DraftRule(ctx, it.id, RuleInput{Proposed: true})
	if err != nil || len(dr.Errors) > 0 {
		t.Fatalf("%v %v", err, dr.Errors)
	}
	if got := draftKeys(dr); got != "sender=Andere Bank* | term:Steuerauszug=Steuerauszug*" || !dr.Suggested || dr.Category != "steuern" || dr.Issuer != "Andere-Bank" {
		t.Errorf("proposal: %s %+v", got, dr.RuleInput)
	}
	if dr.Origin != "" || dr.Matches != 1 || dr.Changed != 0 || dr.ID != "r-0005" || dr.DateOpen {
		t.Errorf("checks: %+v", dr)
	}

	// Too general: the other kind and another sender would change. It needs the user's consent.
	wide := RuleInput{Category: "steuern", Issuer: "Andere-Bank", Use: []string{CondSender}, Priority: 100}
	if dr, _ = d.DraftRule(ctx, it.id, wide); dr.Matches != 3 || dr.Changed != 2 || len(dr.Changes) != 2 || dr.Changes[0].Category != "rechnung" {
		t.Errorf("too general: %+v", dr)
	}
	if _, err := d.CreateRule(ctx, it.id, wide, false, "ui:admin"); code(err) != control.CodeConflict {
		t.Errorf("created without consent: %v", err)
	}
	// Not deciding, incomplete, unknown.
	if dr, _ = d.DraftRule(ctx, it.id, RuleInput{Category: "steuern", Issuer: "X", Phrases: []string{"kommt nicht vor"}, Priority: 100}); dr.Origin == "" {
		t.Error("a rule that does not apply to its own document")
	}
	if dr, _ = d.DraftRule(ctx, it.id, RuleInput{Category: "nix", Issuer: "../x", Phrases: []string{"ab"}, Priority: -1}); len(dr.Errors) != 4 || dr.Checked {
		t.Errorf("errors: %v", dr.Errors)
	}
	if dr, _ = d.DraftRule(ctx, it.id, RuleInput{Category: "steuern", Issuer: "X", Priority: 5}); dr.Errors["conditions"] == "" {
		t.Error("a rule without a condition")
	}
	if _, err := d.DraftRule(ctx, "rv-999999", RuleInput{Proposed: true}); code(err) != control.CodeNotFound {
		t.Errorf("unknown item: %v", err)
	}
	path := filepath.Join(e.root, "rules", RulesFile)
	before, _ := os.ReadFile(path)
	if e.count("rule_proposed", nil)+e.count("rule_created", nil) != 0 {
		t.Error("a check was journaled")
	}

	in := RuleInput{Category: "steuern", Issuer: "Andere-Bank", Use: []string{CondSender}, Phrases: []string{"Steuerauszug  per", ""}, Priority: 60}
	if dr, err = d.CreateRule(ctx, it.id, in, false, "ui:admin"); err != nil || dr.ID != "r-0005" {
		t.Fatalf("create: %+v %v", dr, err)
	}
	after, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(after), string(before)) || !strings.Contains(string(after), `contains: "Steuerauszug per"`) {
		t.Error("rules.yaml")
	}
	if log, _ := exec.Command("/usr/bin/git", "-C", filepath.Dir(path), "log", "--format=%an %s").Output(); !strings.HasPrefix(string(log), "tidysafe rule r-0005 from "+it.id) {
		t.Errorf("commit: %s", log)
	}
	ev := eventsNamed(e.events(), "rule_created")
	if len(ev) != 1 || ev[0].Data["rule_id"] != "r-0005" || len(ev[0].Data["commit"].(string)) < 40 || ev[0].Actor != "user" {
		t.Errorf("rule_created: %v", ev)
	}
	// It is in force: the waiting document is decided by it, without the model.
	calls := m.calls()
	e.inbox("anderes.pdf", docgen.TextPDF("Ein ganz anderer Brief\nDatum: 01.12.2026"))
	d.settle(t, e)
	if m.calls() != calls+1 {
		t.Errorf("asked %d times, want once for the new document", m.calls()-calls)
	}
	calls = m.calls()
	later := RuleInput{Category: "steuern", Issuer: "Anderes", Phrases: []string{"kommt sonst nie vor, ganz anderer"}, Priority: 70}
	if _, err := d.CreateRule(ctx, d.lastItem(t).id, later, false, "ui:admin"); err == nil {
		t.Error("a rule that does not apply was created")
	}
	later.Phrases = []string{"ganz anderer Brief"}
	if _, err := d.CreateRule(ctx, d.lastItem(t).id, later, false, "ui:admin"); err != nil {
		t.Error(err)
	}
	d.settle(t, e)
	if c := eventsNamed(e.events(), "classification"); fmt.Sprintf("%v %v", c[len(c)-2].Data["rule_id"], c[len(c)-1].Data["rule_id"]) != "r-0006 r-0005" || m.calls() != calls {
		t.Errorf("after creating: %v", c[len(c)-1].Data)
	}
	if st, _ := d.cmd(t, "status"); attentionKinds(st) != "" {
		t.Errorf("attention: %v", st["attention"])
	}
}

// IBANs go into the rule, but not into the journal; a failed commit is reported, the rule stays.
func TestRuleWithIBANAndFailedCommit(t *testing.T) {
	e := newEnv(t) // its git is a stub that always succeeds without output
	os.Chmod(filepath.Join(e.root, "tools", "git"), 0o755)
	os.WriteFile(filepath.Join(e.root, "tools", "git"), []byte("#!/bin/sh\nexit 1\n"), 0o555)
	os.Chmod(filepath.Join(e.root, "tools", "git"), 0o555)
	d := e.startProcessing(t)
	e.inbox("a.pdf", docgen.TextPDF("Gartenbau Muster\nKonto CH12 9999 9000 0006 5432 1\nohne Tag"))
	d.settle(t, e)
	it := d.lastItem(t)
	dr, err := d.CreateRule(context.Background(), it.id, RuleInput{Category: "rechnung", Issuer: "Gartenbau", Use: []string{CondIBAN}, Priority: 100}, false, "ui:admin")
	if err != nil || !dr.DateOpen {
		t.Fatalf("%+v %v", dr, err)
	}
	if b, _ := os.ReadFile(filepath.Join(e.root, "rules", RulesFile)); !strings.Contains(string(b), `{ field: ibans, contains: "CH1299999000000654321" }`) {
		t.Error("the rule lacks the IBAN")
	}
	for _, r := range eventsNamed(e.events(), "rule_proposed") {
		if strings.Contains(strings.ReplaceAll(strings.Join(strings.Fields(mustJSON(t, r.Data)), ""), " ", ""), "0006") {
			t.Error("IBAN in the journal")
		}
	}
	if st, _ := d.cmd(t, "status"); attentionKinds(st) != "rules_commit_failed" {
		t.Errorf("attention: %v", st["attention"])
	}
	d.settle(t, e)
	if got := d.proposal(t, d.lastItem(t).id); !strings.HasPrefix(got, "no_date rechnung/Gartenbau") {
		t.Errorf("the rule is not in force: %s", got)
	}
}

// §14.3: the analysis takes less than 5 s for 10,000 texts.
func TestRuleCheckSpeed(t *testing.T) {
	e := newEnv(t)
	d := e.start(func(o *Options) { o.SkipChecks = true })
	dir := filepath.Join(e.root, "state", "cache", "text")
	os.MkdirAll(dir, 0o700)
	long := strings.Repeat("Lorem ipsum dolor sit amet, consetetur sadipscing elitr. ", 60)
	d.do(func() {
		tx, _ := d.ix.DB().Begin()
		for i := range 10000 {
			id := strings.Repeat("0", 56) + string([]byte{hexd(i >> 12), hexd(i >> 8), hexd(i >> 4), hexd(i)}) + "0000"
			if err := extract.CacheText(dir, id, "Firma Muster "+long); err != nil {
				t.Error(err)
			}
			tx.Exec(`INSERT INTO files(file_id, first_seen, original_name, status, root, rel_path, category, issuer, last_seq) VALUES (?, '', 'a.pdf', 'archived', 'archive_root', ?, 'steuern', 'Muster', 1)`, id, id+".pdf")
		}
		tx.Commit()
		nr, err := d.extendRules(newRuleFor("text_head", "Firma Muster"))
		if err != nil {
			t.Error(err)
			return
		}
		dr := RuleDraft{RuleInput: RuleInput{Category: "rechnung", Issuer: "Muster"}, ID: nr.rule.ID}
		start := time.Now()
		d.checkRule(&dr, nr.compiled, rules.Doc{Text: "Firma Muster", TextHead: "Firma Muster"})
		took := time.Since(start)
		t.Logf("10,000 texts in %s", took)
		limit := 5 * time.Second
		if raceEnabled {
			limit *= 12
		}
		if took > limit || dr.Matches != 10000 || dr.Changed != 10000 || len(dr.Changes) != maxRuleChanges {
			t.Errorf("%s, %d matches, %d changed, %d listed", took, dr.Matches, dr.Changed, len(dr.Changes))
		}
	})
}

func hexd(n int) byte { return "0123456789abcdef"[n&15] }

func newRuleFor(field, value string) rulesrepo.NewRule {
	return rulesrepo.NewRule{Category: "rechnung", Issuer: "Muster", Priority: 100, All: []rulesrepo.Leaf{{Field: field, Op: "contains", Value: value}}}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
