package config_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/config"
)

func edit(t *testing.T, pairs ...string) string {
	t.Helper()
	s := strings.ReplaceAll(string(configs.PolicyExample), "\r\n", "\n")
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(s, pairs[i]) {
			t.Fatalf("the example policy has no %q", pairs[i])
		}
		s = strings.Replace(s, pairs[i], pairs[i+1], 1)
	}
	return s
}

func TestChanged(t *testing.T) {
	base, err := config.Parse([]byte(edit(t)))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, from, to     string
		changed, installer []string
	}{
		{"comment", "# dry_run | supervised | live", "# other", []string{}, []string{}},
		{"label", "label: Rechnung", "label: Faktura", []string{"categories"}, []string{}},
		{"mode", "mode: dry_run", "mode: supervised", []string{"runtime.mode"}, []string{"runtime.mode"}},
		{"bind", "127.0.0.1:8484", "127.0.0.1:8585", []string{"ui.bind"}, []string{"ui.bind"}},
		{"model", "gemma4:12b", "gemma4:27b", []string{"classification.llm.model"}, []string{"classification.llm.model"}},
		{"folder", "review: /Volumes/Data/tidysafe/review", "review: /Volumes/Data/tidysafe/r", []string{"paths.review"}, []string{"paths.review"}},
	} {
		next, err := config.Parse([]byte(edit(t, c.from, c.to)))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		changed, installer := config.Changed(base.Policy, next.Policy)
		if !reflect.DeepEqual(changed, c.changed) || !reflect.DeepEqual(installer, c.installer) {
			t.Errorf("%s: %v %v", c.name, changed, installer)
		}
	}
	// supervised <-> live is taken over by itself.
	sup, _ := config.Parse([]byte(edit(t, "mode: dry_run", "mode: supervised")))
	live, _ := config.Parse([]byte(edit(t, "mode: dry_run", "mode: live")))
	if _, installer := config.Changed(sup.Policy, live.Policy); len(installer) != 0 {
		t.Errorf("supervised to live: %v", installer)
	}
}

func TestValue(t *testing.T) {
	// The three spellings the installer read wrongly before C136.
	for _, folders := range []string{`["10_Bank", "11_Rechnungen"]`, "\n      - '10_Bank'\n      - 11_Rechnungen # both"} {
		p, err := config.ParseLoose([]byte("paths:\n    archive_root: '/Volumes/Data/My Archive' # here\n    archive_folders: " + folders + "\naccounts: {b: Zwei, a: Eins}\n"))
		if err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string][]string{
			"paths.archive_folders":     {"10_Bank", "11_Rechnungen"},
			"paths.archive_root":        {"/Volumes/Data/My Archive"},
			"accounts":                  {"Eins", "Zwei"},
			"runtime.mode":              {"dry_run"},
			"runtime.scan_interval":     {"10s"},
			"control.allowed_uids":      nil,
			"classification.llm.seed":   {"42"},
			"runtime.max_files_per_run": {"50"},
		} {
			if got, err := p.Value(key); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %q %v", key, got, err)
			}
		}
		for _, key := range []string{"", "paths", "categories", "paths.nothing"} {
			if _, err := p.Value(key); err == nil {
				t.Errorf("%q is not a setting", key)
			}
		}
	}
}

func TestCheckLines(t *testing.T) {
	line := func(s, part string) int { return strings.Count(s[:strings.Index(s, part)], "\n") + 1 }
	for _, c := range []struct{ name, from, to, at, key, text string }{
		{"mode", "mode: dry_run", "mode: supervized", "mode: supervized", "runtime.mode", "Possible: dry_run, supervised, live"},
		{"range", "max_files_per_run: 50", "max_files_per_run: 0", "max_files_per_run", "runtime.max_files_per_run", "outside"},
		{"deep", "template: statement\n    label: Kreditauszug", "template: nothing\n    label: Kreditauszug", "template: nothing", "categories.kreditauszug.template", "name_templates"},
		{"unknown key", "min_free_disk_mb: 2048", "min_free_disk: 2048", "min_free_disk", "", "not found"},
		{"syntax", "languages: [deu, eng]", "languages: [deu, eng", "languages: [deu, eng", "", "did not find expected"},
		{"wrong type", "max_files_per_run: 50", "max_files_per_run: many", "max_files_per_run", "", "cannot construct"},
		{"duration", "scan_interval: 10s", "scan_interval: 10", "scan_interval", "", "duration must be"},
		{"stray <<", "max_files_per_run: 50", "max_files_per_run: <<", "max_files_per_run", "", "<< is not a value"},
		{"missing", "  inbox: /Volumes/Data/tidysafe/inbox\n", "", "", "paths.inbox", "required"},
	} {
		s := edit(t, c.from, c.to)
		_, probs := config.Check([]byte(s))
		if len(probs) == 0 {
			t.Errorf("%s: no problem", c.name)
			continue
		}
		if want := 0; c.at != "" {
			want = line(s, c.at)
			if probs[0].Line != want {
				t.Errorf("%s: line %d, want %d", c.name, probs[0].Line, want)
			}
		}
		if probs[0].Key != c.key || !strings.Contains(probs[0].Text, c.text) {
			t.Errorf("%s: %+v", c.name, probs)
		}
	}
	if p, probs := config.Check([]byte(edit(t))); p == nil || len(probs) != 0 {
		t.Errorf("the example policy: %v", probs)
	}
	for _, s := range []string{"", "version: 3\n---\nversion: 3\n", "- a\n", "\t"} {
		if _, probs := config.Check([]byte(s)); len(probs) == 0 {
			t.Errorf("%q passed", s)
		}
	}
}
