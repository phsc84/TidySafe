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
	before, _, _ := strings.Cut(text, "mode: dry_run")
	ans, err := e.put([]byte(strings.Replace(text, "mode: dry_run", "mode: supervized", 1)), version)
	if err != nil || len(ans.Problems) != 1 || ans.Problems[0].Line != strings.Count(before, "\n")+1 || ans.Saved {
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

// longer is a valid policy that does not fit on the full disk of the tests below.
func longer(text string) []byte {
	return []byte(strings.Replace(text, "label: Rechnung", "label: Faktura", 1) + strings.Repeat("# a long comment\n", 2000))
}

// The drive with the settings is not there: nothing is written in its place.
func TestPolicyPutDriveMissing(t *testing.T) {
	calls := 0
	e, text := newEditor(t, func(*config.Policy) error { calls++; return nil })
	dir := filepath.Dir(e.path)
	if err := os.Rename(dir, dir+" away"); err != nil {
		t.Fatal(err)
	}
	ans, err := e.put(longer(text), textVersion([]byte(text)))
	if err == nil || ans.Saved || calls != 0 {
		t.Errorf("saved: %+v %v", ans, err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("something was created: %v", err)
	}
	if err := os.Rename(dir+" away", dir); err != nil {
		t.Fatal(err)
	}
	if now, others := files(t, e); now != text || len(others) != 0 {
		t.Errorf("the settings have %d bytes, others %v", len(now), others)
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
		next := strings.Replace(text, "scan_interval: 10s", "scan_interval: 90s", 1)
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
	// What a save would change, without saving.
	for change, want := range map[string]policyAnswer{
		"mode: live":       {Mode: "live", Changed: []string{"runtime.mode"}, NeedsInstaller: []string{"runtime.mode"}},
		"mode: dry_run ":   {Mode: "dry_run"},
		"mode: supervized": {},
	} {
		in, _ := json.Marshal(policyText{Text: strings.Replace(text, "mode: dry_run", change, 1)})
		rc, out, _ := do(string(in), "check")
		var ans policyAnswer
		if err := json.Unmarshal([]byte(out), &ans); rc != exitOK || err != nil || ans.Mode != want.Mode || !reflect.DeepEqual(ans.Changed, want.Changed) || !reflect.DeepEqual(ans.NeedsInstaller, want.NeedsInstaller) || (want.Mode == "") != (len(ans.Problems) > 0) || ans.Saved {
			t.Errorf("check of %q: %d %v %s", change, rc, err, out)
		}
	}
	if b, _ := os.ReadFile(e.path); string(b) != text {
		t.Error("policy check wrote the file")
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

// Check in the editor of the rules saves nothing and names the lines (§17.2, C136).
func TestRulesCheckJSON(t *testing.T) {
	p, err := config.ParseLoose(configs.PolicyExample)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		text string
		rc   int
		want string
	}{
		{string(configs.RulesExample), exitOK, `{"problems":[],"rules":`},
		{"version: 1\nruls: []\n", exitOK, `"line":2`},
	} {
		in, _ := json.Marshal(policyText{Text: c.text})
		var out, errb bytes.Buffer
		if rc := rulesCheckJSON(p, bytes.NewReader(in), &out, &errb); rc != c.rc || !strings.Contains(out.String(), c.want) || !strings.Contains(out.String(), `"next_id":"r-`) {
			t.Errorf("%.20q: %d %s %s", c.text, rc, out.String(), errb.String())
		}
	}
	var out, errb bytes.Buffer
	if rc := rulesCheckJSON(p, strings.NewReader(`{"text":"","x":1}`), &out, &errb); rc != exitUsage {
		t.Errorf("unknown field: %d", rc)
	}
}
