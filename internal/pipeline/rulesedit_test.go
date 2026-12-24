package pipeline

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
)

// The check of edited rules (§14.5): as strict as a reload, with lines.
func TestCheckRulesText(t *testing.T) {
	p := &config.Policy{Categories: map[string]config.Category{}}
	for _, c := range []string{"rechnung", "kontoauszug", "versicherung", "steuern", "lohn"} {
		p.Categories[c] = config.Category{}
	}
	ok := CheckRulesText(p, configs.RulesExample)
	if len(ok.Problems) > 0 || ok.Rules == 0 || ok.NextID <= "r-0003" {
		t.Fatalf("example: %+v", ok)
	}
	typo := strings.Replace(string(configs.RulesExample), "    priority: 50\n", "    priority: 50\n    prority: 5\n", 1)
	c := CheckRulesText(p, []byte(typo))
	line := 1 + strings.Count(typo[:strings.Index(typo, "prority")], "\n")
	if len(c.Problems) != 1 || c.Problems[0].Line != line || !strings.Contains(c.Problems[0].Text, "prority") || c.NextID != ok.NextID {
		t.Errorf("unknown field: %+v (line %d)", c, line)
	}
	dup := strings.Replace(string(configs.RulesExample), "id: r-0002", "id: r-0001", 1)
	c = CheckRulesText(p, []byte(dup))
	second := 1 + strings.Count(dup[:strings.Index(dup, "- id: r-0001\n    enabled: true\n    priority: 100\n    match:\n      all:\n        - { field: ibans")], "\n")
	if len(c.Problems) != 1 || c.Problems[0].Line != second || !strings.Contains(c.Problems[0].Text, "duplicate id") {
		t.Errorf("duplicate: %+v (line %d)", c, second)
	}
	if c := CheckRulesText(p, []byte("version: 1\nrules: [\n")); len(c.Problems) != 1 || c.Problems[0].Line == 0 || c.NextID != "r-0001" {
		t.Errorf("syntax: %+v", c)
	}
	if c := CheckRulesText(p, []byte("")); len(c.Problems) != 1 {
		t.Errorf("empty: %+v", c)
	}
	if c := CheckRulesText(p, []byte(strings.Repeat("#", MaxRulesText+1))); len(c.Problems) != 1 || !strings.Contains(c.Problems[0].Text, "KiB") {
		t.Errorf("too large: %+v", c)
	}
	if got := string(NormalizeRulesText("a\r\nb")); got != "a\nb\n" {
		t.Errorf("normalize: %q", got)
	}
	added, removed, changed := ruleDiff(configs.RulesExample, []byte(strings.Replace(strings.Replace(dup, "id: r-0001", "id: r-0009", 1), "priority: 50", "priority: 51", 1)))
	if strings.Join(added, ",") != "r-0009" || strings.Join(removed, ",") != "r-0002" || strings.Join(changed, ",") != "r-0001,r-0003" {
		t.Errorf("diff: %v %v %v", added, removed, changed)
	}
}

// Save writes, commits and logs; it refuses a faulty text, a changed file and a stopped daemon.
func TestSaveRules(t *testing.T) {
	e := newEnv(t)
	e.realRulesRepo(t)
	e.writePolicy(e.src) // with the real git
	d := e.start(func(o *Options) { o.SkipChecks = true })
	ctx := context.Background()
	path := filepath.Join(e.root, "rules", RulesFile)
	old, _ := os.ReadFile(path)
	version := rulesVersion(old)
	save := func(text []byte, version string) (RulesSaved, error) { // as the PC app does (C132)
		v, err := d.Handle(ctx, control.Command{Name: "rules_save", Args: &control.RulesSaveArgs{Text: string(text), Version: version}, Peer: control.Peer{UID: 501}})
		s, _ := v.(RulesSaved)
		return s, err
	}
	if v, err := d.Handle(ctx, control.Command{Name: "rules_read"}); err != nil || v != any(RulesRead{Text: string(old), Version: version, NextID: CheckRulesText(d.cfg.Policy, old).NextID}) {
		t.Errorf("rules_read: %+v %v", v, err)
	}
	next := strings.Replace(string(old), "priority: 50", "priority: 40", 1)

	if s, err := save([]byte(strings.Replace(next, "enabled: true", "enabled: maybe", 1)), version); err != nil || len(s.Problems) == 0 || s.Problems[0].Line == 0 {
		t.Errorf("faulty: %+v %v", s, err)
	}
	if _, err := save([]byte(next), strings.Repeat("0", 64)); code(err) != control.CodeConflict {
		t.Errorf("changed meanwhile: %v", err)
	}
	if s, err := save(old, version); err != nil || !s.Unchanged {
		t.Errorf("unchanged: %+v %v", s, err)
	}
	if b, _ := os.ReadFile(path); string(b) != string(old) || e.count("rules_edited", nil) != 0 {
		t.Fatal("a refused save changed something")
	}

	s, err := save([]byte(strings.ReplaceAll(next, "\n", "\r\n")), version) // as Windows writes it
	if err != nil || s.Unchanged || len(s.Commit) < 40 || strings.Join(s.Changed, ",") != "r-0003" || len(s.Added)+len(s.Removed) != 0 {
		t.Fatalf("save: %+v %v", s, err)
	}
	if b, _ := os.ReadFile(path); string(b) != next {
		t.Error("rules.yaml not written as edited")
	}
	if log, _ := exec.Command("/usr/bin/git", "-C", filepath.Dir(path), "log", "-1", "--format=%an %s").Output(); strings.TrimSpace(string(log)) != "tidysafe rules edited by the user" {
		t.Errorf("commit: %s", log)
	}
	ev := eventsNamed(e.events(), "rules_edited")
	if len(ev) != 1 || ev[0].Actor != "user" || ev[0].ActorID == nil || *ev[0].ActorID != "uid:501" || ev[0].Data["commit"] != s.Commit || ev[0].Data["rules_sha256_before"] != version ||
		ev[0].Data["rules_sha256"] != rulesVersion([]byte(next)) || mustJSON(t, ev[0].Data["changed"]) != `["r-0003"]` {
		t.Errorf("rules_edited: %v", ev)
	}
	if n := e.count("config_loaded", dataIs("trigger", "rules_edited")); n != 1 {
		t.Errorf("%d times in force", n)
	}
	if d.rulesSHA256 != rulesVersion([]byte(next)) {
		t.Error("the edited rules are not in force")
	}

	e.setKillSwitch(true)
	if _, err := save([]byte(next+"# x\n"), rulesVersion([]byte(next))); code(err) != control.CodeKillSwitch {
		t.Errorf("kill switch: %v", err)
	}
}
