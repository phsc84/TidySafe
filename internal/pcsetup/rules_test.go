package pcsetup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Edit rules… (§20.3.1, C132): Notepad, then the daemon checks and saves; no installer, no sudo.
func TestEditRules(t *testing.T) {
	p := newPC(t)
	if err := p.setup(Options{}, fresh("yes")...); err != nil {
		t.Fatal(err)
	}
	const old = "version: 1\nrules: []\n"
	p.mac.rules = old
	edit := func(answers ...string) error {
		p.con.Reset()
		p.mac.calls = nil
		p.con.answers = answers
		return EditRules(context.Background(), p.env)
	}
	copyDir := filepath.Join(p.env.Files.Dir, "edit")
	kept := filepath.Join(p.env.Files.Dir, "rules-not-saved.yaml")
	change := func(from, to string) func(string) {
		return func(path string) { // Notepad may save with a BOM and \r\n
			b, _ := os.ReadFile(path)
			b = bytes.ReplaceAll(bytes.Replace(b, []byte(from), []byte(to), 1), []byte("\n"), []byte("\r\n"))
			os.WriteFile(path, append([]byte("\ufeff"), b...), 0o600)
		}
	}

	if err := edit("pw", ""); err != nil || !strings.Contains(p.con.String(), "Nothing changed.") || !slices.Equal(p.mac.log(), []string{"rules get"}) {
		t.Errorf("unchanged: %v %v\n%s", err, p.mac.log(), p.con.String())
	}
	if !strings.Contains(p.con.String(), "next free rule ID is r-0008") || filepath.Base(p.editor.opened[len(p.editor.opened)-1]) != "rules.yaml" || exists(copyDir) {
		t.Errorf("copy %v, left %v\n%s", p.editor.opened, exists(copyDir), p.con.String())
	}

	// A mistake: the problems with their line; the second try starts from the edited text.
	var got []rulesFile
	p.mac.rulesPut = func(in rulesFile) (string, error) {
		got = append(got, in)
		if len(got) == 1 {
			return `{"problems":[{"line":2,"text":"field ruls not found"},{"line":0,"text":"no rules"}],"rules":0}`, nil
		}
		return `{"problems":null,"rules":1,"commit":"8e1f2a0123456789"}`, nil
	}
	n := 0
	p.editor.edit = func(path string) {
		if n++; n == 1 {
			change("rules", "ruls")(path)
		} else {
			change("ruls: []", "rules: [ ]")(path)
		}
	}
	if err := edit("pw", "", "yes", ""); err != nil {
		t.Fatalf("%v\n%s", err, p.con.String())
	}
	if len(got) != 2 || got[0] != (rulesFile{Text: "version: 1\nruls: []\n", Version: "v1"}) || got[1].Text != "version: 1\nrules: [ ]\n" {
		t.Errorf("sent %q", got)
	}
	for _, want := range []string{"Nothing was saved. rules.yaml has 2 problem(s)", "- line 2: field ruls not found", "- no rules", "Saved: 1 rules are in force, commit 8e1f2a0."} {
		if !strings.Contains(p.con.String(), want) {
			t.Errorf("console lacks %q\n%s", want, p.con.String())
		}
	}
	if !slices.Equal(p.mac.log(), []string{"rules get", "rules put", "rules put"}) || exists(copyDir) || exists(kept) {
		t.Errorf("calls %v, copy %v, kept %v", p.mac.log(), exists(copyDir), exists(kept))
	}

	// Refused by the daemon, e.g. a rule was created meanwhile: the text is kept on the PC.
	p.editor.edit = change("[]", "[ ]")
	p.mac.rulesPut = func(rulesFile) (string, error) {
		return "", errors.New("conflict: rules.yaml changed meanwhile")
	}
	if err := edit("pw", ""); err == nil || !strings.Contains(err.Error(), "changed meanwhile") || !strings.Contains(err.Error(), kept) {
		t.Errorf("conflict: %v", err)
	}
	if b, _ := os.ReadFile(kept); string(b) != "version: 1\nrules: [ ]\n" {
		t.Errorf("kept %q", b)
	}

	p.mac.rules = "" // an older TidySafe on the Mac
	if err := edit("pw"); err == nil || !strings.Contains(err.Error(), "Update the Mac") {
		t.Errorf("old version: %v", err)
	}
}
