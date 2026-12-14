package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/rules"
)

// evalModel answers by the first word of the document.
type evalModel map[string]llm.Output

func (m evalModel) Propose(_ context.Context, in llm.Input) (llm.Result, error) {
	word, _, _ := strings.Cut(in.Text, " ")
	o, ok := m[word]
	if !ok {
		return llm.Result{Duration: 3 * time.Second}, llm.ErrInvalidOutput
	}
	return llm.Result{Output: o, Duration: time.Second}, nil
}

func TestEvalReport(t *testing.T) {
	l, err := config.Parse(configs.PolicyExample)
	if err != nil {
		t.Fatal(err)
	}
	p := l.Policy
	known := map[string]bool{}
	for id := range p.Categories {
		known[id] = true
	}
	rs, err := rules.Parse(configs.RulesExample, known)
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{
		"right":   "Gut Gartenbau Muster GmbH Rechnung Datum: 12.11.2026",
		"wrong":   "Schlecht Amt Muster Veranlagung Datum: 13.11.2026",
		"none":    "Nichts Einladung zum Fest",
		"invalid": "Kaputt",
		"rule":    "Musterwerk Energie AG Rechnung Rechnungsdatum: 03.11.2026",
	}
	m := evalModel{
		"Gut":      {Category: "rechnung", Issuer: "Gartenbau Muster GmbH", DocumentDate: "2026-11-12", ConfidencePM: 950},
		"Schlecht": {Category: "rechnung", Issuer: "Amt Muster", ConfidencePM: 1000},
		"Nichts":   {Category: "unknown", Issuer: "Erfunden", ConfidencePM: 900},
	}
	labels := []evalLabel{{File: "right", Category: "rechnung", Issuer: "Gartenbau Muster", Date: "2026-11-12"}, {File: "wrong", Category: "steuern", Issuer: "Amt Muster", Date: "2026-11-14"},
		{File: "none", Category: "unknown"}, {File: "invalid", Category: "steuern"}, {File: "rule", Category: "rechnung"}, {File: "missing", Category: "rechnung"}}
	r := evalReport{Documents: len(labels), Confusion: map[string]map[string]int{}}
	read := func(_ context.Context, f string) (string, error) {
		if s, ok := texts[f]; ok {
			return s, nil
		}
		return "", errors.New("gone")
	}
	if err := r.run(context.Background(), p, rs, m, read, labels, time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), io.Discard); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r.print(&out)
	for _, want := range []string{"documents     6, not readable 1", "by rule       1, wrong 0", "valid answers 3 of 4 (75 %), timeouts 0", "category      2 of 4", "unknown       1 of 1", "sender        2 of 2",
		"printed in the document 2 of 3", "date          1 of 2", "2 would pass the gate, critical errors 1, minor 0", "median 1.0 s, p95 3.0 s", "steuern          → (no answer) 1, rechnung 1"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "Muster") || len(r.wrong) != 2 {
		t.Errorf("the report names a document, or: %v", r.wrong)
	}
}

func TestEvalLabels(t *testing.T) {
	l, _ := config.Parse(configs.PolicyExample)
	dir := t.TempDir()
	write := func(s string) { os.WriteFile(filepath.Join(dir, "labels.yaml"), []byte(s), 0o600) }
	write("- { file: a.pdf, category: rechnung, issuer: X, date: 2026-11-03 }\n- { file: b.pdf, category: unknown }\n")
	if got, err := readLabels(dir, l.Policy); err != nil || len(got) != 2 || got[0].File != filepath.Join(dir, "a.pdf") || got[0].Date != "2026-11-03" {
		t.Errorf("%+v %v", got, err)
	}
	for _, bad := range []string{"", "- { file: a, category: nix }", "- { file: a, category: rechnung, date: 3.11.2026 }", "- { file: a, kategorie: x }"} {
		write(bad)
		if _, err := readLabels(dir, l.Policy); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
