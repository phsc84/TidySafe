package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A category leaves the policy (SPEC-mac, *Extending the set*).

// without takes the category versicherung out of the policy, which the rule r-0003 files into.
func (e *env) without(t *testing.T) {
	t.Helper()
	from := strings.Index(e.src, "  versicherung:\n")
	to := strings.Index(e.src, "  kreditauszug:\n")
	if from < 0 || to < from {
		t.Fatal("the example policy has other categories")
	}
	e.src = e.src[:from] + e.src[to:]
	e.writePolicy(e.src)
}

// editRules replaces text in rules.yaml, as an editor on the Mac does.
func (e *env) editRules(t *testing.T, old, new string) {
	t.Helper()
	p := filepath.Join(e.root, "rules", RulesFile)
	b, err := os.ReadFile(p)
	must(t, err)
	if !strings.Contains(string(b), old) {
		t.Fatalf("rules.yaml lacks %q", old)
	}
	must(t, os.WriteFile(p, []byte(strings.Replace(string(b), old, new, 1)), 0o640))
	at := time.Now().Add(-time.Hour) // another time also within one second
	must(t, os.Chtimes(p, at, at))
}

const insuranceRule, taxRule = "category: versicherung, issuer", "category: steuern, issuer"

// A rule files into it: the policy is refused, and is taken over once the rule is changed (C183).
func TestCategoryOfARuleStays(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	e.without(t)
	_, err := d.cmd(t, "reload")
	if err == nil || !strings.Contains(err.Error(), "r-0003") || !strings.Contains(err.Error(), `"versicherung"`) {
		t.Fatalf("reload: %v", err)
	}
	if k := attentionKinds(statusOf(t, d)); !strings.Contains(k, "config_rejected") {
		t.Errorf("attention: %q", k)
	}
	if _, ok := d.View().Policy.Categories["versicherung"]; !ok {
		t.Error("the refused policy is in force")
	}
	e.editRules(t, insuranceRule, taxRule)
	d.do(func() { d.tick(); d.tick() })
	if _, ok := d.View().Policy.Categories["versicherung"]; ok {
		t.Error("the policy was not looked at again after the rules had changed")
	}
	if k := attentionKinds(statusOf(t, d)); strings.Contains(k, "config_rejected") {
		t.Errorf("attention afterwards: %q", k)
	}
}

// Both files are changed: the policy is accepted, and the rules that were refused with the old one, too.
func TestCategoryRenamed(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	e.editRules(t, insuranceRule, "category: vorsorge, issuer")
	d.do(d.tick)
	if n := e.count("config_rejected", nil); n != 1 {
		t.Fatalf("a rule with an unknown category: refused %d times", n)
	}
	e.src = strings.Replace(e.src, "  versicherung:\n", "  vorsorge:\n", 1)
	e.writePolicy(e.src)
	d.do(d.tick)
	v := d.View()
	if _, ok := v.Policy.Categories["vorsorge"]; !ok || v.Rules[2].Set.Category != "vorsorge" {
		t.Errorf("category known: %v, rule %+v", ok, v.Rules[2].Set)
	}
	if n := e.count("config_rejected", nil); n != 1 {
		t.Errorf("refused %d times", n)
	}
}

// Documents of the archive that have it stay where they are, and teach nothing any more: a new one of the
// sender comes to the user (C184).
func TestCategoryOfTheArchiveGoes(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	d.next(t, e, "brief1.pdf", letterOn("01.11.2026"))
	d.fileLast(t, &ResolveValues{Category: "versicherung", Issuer: "Anna Beispiel", Date: "2026-11-01"})
	e.editRules(t, insuranceRule, taxRule)
	e.without(t)
	if _, err := d.cmd(t, "reload"); err != nil {
		t.Fatal(err)
	}
	if r := d.next(t, e, "brief2.pdf", letterOn("05.11.2026", "Zweiter Brief")); r.Counts.Review != 1 || r.Counts.Errors != 0 {
		t.Errorf("the next letter: %+v", r.Counts)
	}
	if a, i := e.files("archive"), e.files("inbox"); len(a) != 1 || len(i) != 0 {
		t.Errorf("archive %v, inbox %v", a, i)
	}
}

// Documents of a category that the policy does not have any more still show that their sender sends several kinds.
// Without them, a sender with one kind left looked clear, and a letter of the other kind was filed as that
// one (C252).
func TestSenderOfARemovedCategory(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	d.next(t, e, "brief1.pdf", letterOn("01.11.2026"))
	d.fileLast(t, &ResolveValues{Category: "versicherung", Issuer: "Anna Beispiel", Date: "2026-11-01"})
	d.next(t, e, "brief2.pdf", letterOn("02.11.2026", "Steuerauszug 2025"))
	d.fileLast(t, &ResolveValues{Category: "steuern", Issuer: "Anna Beispiel", Date: "2026-11-02"})
	e.editRules(t, insuranceRule, taxRule)
	e.without(t)
	if _, err := d.cmd(t, "reload"); err != nil {
		t.Fatal(err)
	}
	if r := d.next(t, e, "brief3.pdf", letterOn("05.11.2026", "Dritter Brief")); r.Counts.Review != 1 || r.Counts.Errors != 0 {
		t.Errorf("the next letter: %+v, archive %v", r.Counts, e.files("archive"))
	}
	if p := d.proposal(t, d.lastItem(t).id); !strings.Contains(p, "/Anna Beispiel/") {
		t.Errorf("the sender is known all the same: %s", p)
	}
}
