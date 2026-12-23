package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
)

// newEditor writes the example policy into a folder of its own; rules_repo is that folder too, as far as
// the operating system has such a path.
func newEditor(t *testing.T, reload func(*config.Policy) error) (policyEditor, string) {
	t.Helper()
	dir := t.TempDir()
	text := strings.ReplaceAll(string(configs.PolicyExample), "\r\n", "\n")
	if runtime.GOOS != "windows" {
		text = strings.Replace(text, "rules_repo: /Users/tidysafe/rules", "rules_repo: "+dir, 1)
	}
	path := filepath.Join(dir, "policy.yaml")
	if err := os.WriteFile(path, []byte(text), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	return policyEditor{path: path, clk: clock.NewFake(time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)), reload: reload}, text
}

func files(t *testing.T, e policyEditor) (current string, others []string) {
	t.Helper()
	b, err := os.ReadFile(e.path)
	if err != nil {
		t.Fatal(err)
	}
	ents, err := os.ReadDir(filepath.Dir(e.path))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range ents {
		if x.Name() != "policy.yaml" && x.Name() != "rules.yaml" {
			others = append(others, x.Name())
		}
	}
	return string(b), others
}

func TestPolicyPut(t *testing.T) {
	calls := 0
	ok := func(*config.Policy) error { calls++; return nil }
	e, text := newEditor(t, ok)
	version := textVersion([]byte(text))
	label := strings.Replace(text, "label: Rechnung", "label: Faktura", 1)

	// Refused before anything is written.
	if _, err := e.put([]byte(label), "0"); exitFor(err) != exitRefused {
		t.Errorf("conflict: %v", err)
	}
	ans, err := e.put([]byte(strings.Replace(text, "mode: dry_run", "mode: supervized", 1)), version)
	if err != nil || len(ans.Problems) != 1 || ans.Problems[0].Line != 6 || ans.Saved {
		t.Errorf("typing error: %+v %v", ans, err)
	}
	ans, err = e.put([]byte(strings.Replace(text, "mode: dry_run", "mode: live", 1)), version)
	if err != nil || !reflect.DeepEqual(ans.NeedsInstaller, []string{"runtime.mode"}) || ans.Saved {
		t.Errorf("mode: %+v %v", ans, err)
	}
	ans, err = e.put([]byte(text), version)
	if err != nil || !ans.Saved || len(ans.Changed) != 0 {
		t.Errorf("unchanged: %+v %v", ans, err)
	}
	if now, others := files(t, e); now != text || len(others) != 0 || calls != 0 {
		t.Fatalf("something was written: %v, %d reloads", others, calls)
	}

	ans, err = e.put([]byte(label), version)
	if err != nil || !ans.Saved || !ans.Applied || !reflect.DeepEqual(ans.Changed, []string{"categories"}) || calls != 1 {
		t.Errorf("save: %+v %v", ans, err)
	}
	now, others := files(t, e)
	if now != label || !reflect.DeepEqual(others, []string{"policy.yaml.20261223-090000"}) {
		t.Errorf("after the save: %v", others)
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(e.path), others[0])); string(b) != text {
		t.Error("the backup is not the previous file")
	}
	if info, err := os.Stat(e.path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o640) {
		t.Errorf("mode %v %v", info.Mode(), err)
	}
	// A second save in the same second keeps both backups.
	if _, err := e.put([]byte(text), textVersion([]byte(label))); err != nil {
		t.Error(err)
	}
	if _, others := files(t, e); len(others) != 2 {
		t.Errorf("backups: %v", others)
	}
}

func TestPolicyPutDaemon(t *testing.T) {
	for _, c := range []struct {
		name    string
		err     error
		applied bool
		kept    bool
	}{
		{"refused", control.Errorf(control.CodeBadRequest, "no write access"), false, false},
		{"stopped", control.ErrUnreachable, false, true},
		{"busy", control.Errorf(control.CodeBusy, "busy"), false, true},
		{"fine", nil, true, true},
	} {
		n := 0
		e, text := newEditor(t, func(*config.Policy) error {
			if n++; n > 1 {
				return nil
			}
			return c.err
		})
		next := strings.Replace(text, "scan_interval: 60s", "scan_interval: 90s", 1)
		ans, err := e.put([]byte(next), textVersion([]byte(text)))
		if err != nil || ans.Applied != c.applied || ans.Saved != c.kept || (len(ans.Problems) > 0) == c.kept {
			t.Errorf("%s: %+v %v", c.name, ans, err)
		}
		now, others := files(t, e)
		if c.kept && (now != next || len(others) != 1) || !c.kept && (now != text || len(others) != 0 || n != 2) {
			t.Errorf("%s: wrong files %v after %d reloads", c.name, others, n)
		}
	}
}

func TestPolicyPutRules(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("rules_repo is a path of the Mac")
	}
	e, text := newEditor(t, func(*config.Policy) error { return nil })
	if err := os.WriteFile(filepath.Join(filepath.Dir(e.path), "rules.yaml"), configs.RulesExample, 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := config.ParseLoose([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if rc, _, errOut := runCLI("rules", "check", "--policy", e.path); rc != exitOK {
		t.Fatalf("the rule of this test is not valid for %v: %s", p.Paths.RulesRepo, errOut)
	}
	ans, err := e.put([]byte(strings.Replace(text, "\n  rechnung:\n", "\n  faktura:\n", 1)), textVersion([]byte(text)))
	if err != nil || len(ans.Problems) == 0 || ans.Problems[0].Key != "categories" || ans.Saved {
		t.Errorf("a rule names a removed category: %+v %v", ans, err)
	}
}

func TestPolicyCommand(t *testing.T) {
	e, text := newEditor(t, nil)
	do := func(in, verb string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		rc := cmdPolicy(append([]string{verb, "--policy", e.path}, args...), strings.NewReader(in), &out, &errb)
		return rc, out.String(), errb.String()
	}
	var got policyText
	rc, out, _ := do("", "get")
	if err := json.Unmarshal([]byte(out), &got); rc != exitOK || err != nil || got.Text != text || got.Version != textVersion([]byte(text)) {
		t.Errorf("get: %d %v", rc, err)
	}
	in, _ := json.Marshal(policyText{Text: "version: 2\n"})
	rc, out, _ = do(string(in), "check")
	var ans policyAnswer
	if err := json.Unmarshal([]byte(out), &ans); rc != exitOK || err != nil || len(ans.Problems) == 0 || ans.Problems[0].Line != 1 {
		t.Errorf("check: %d %v %s", rc, err, out)
	}
	for _, bad := range []string{"", "x", `{"text":"", "mode":"live"}`, `{"text":"` + strings.Repeat("a", control.MaxRequestBytes) + `"}`} {
		if rc, _, _ := do(bad, "put"); rc != exitUsage {
			t.Errorf("put accepted %.40q", bad)
		}
	}
	if rc, out, _ := do("", "value", "paths.inbox"); rc != exitOK || out != "/Volumes/Data/tidysafe/inbox\n" {
		t.Errorf("value: %d %q", rc, out)
	}
	if rc, _, _ := do("", "value", "paths.nothing"); rc != exitUsage {
		t.Errorf("unknown key: %d", rc)
	}
	if err := os.Remove(e.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if rc, _, _ := do("", "get"); rc != exitError {
		t.Errorf("no file: %d", rc)
	}
}
