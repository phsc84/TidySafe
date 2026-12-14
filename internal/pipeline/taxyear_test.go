package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Folders by tax year (C58): a certificate about 2025, dated January 2026, goes into 2025, and what
// it teaches works next year, too.
func TestTaxYear(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("    dir: \"Steuern/{year}\"\n", "    dir: \"Steuern/{year}\"\n    tax_year: true\n")
	m, opt := e.withModel(t, "supervised")
	m.set(says("steuern", "Arbeitgeber Muster AG", ""))
	d := e.startProcessing(t, opt)
	cert := func(about, dated string) []byte {
		return docgen.TextPDF("Arbeitgeber Muster AG\nLohnausweis\nJahr " + about + "\nvon 01.01." + about + " bis 31.12." + about + "\nDatum: " + dated)
	}
	e.inbox("a.pdf", cert("2025", "20.01.2026"))
	d.settle(t, e)
	it := d.lastItem(t)
	res, err := d.resolve(t, it.id, ActionFile, &ResolveValues{Category: "steuern", Issuer: "Arbeitgeber", Date: "2026-01-20", Dir: "Steuern/Anna/2025", LearnScheme: true}, 1)
	if err != nil || !strings.HasPrefix(res.Target, "Steuern/Anna/2025/2026-01-20_") {
		t.Fatalf("%+v %v", res, err)
	}
	if p := d.fileRow(t, it.fileID)["dir_pattern"]; p != "Steuern/Anna/{year}" {
		t.Errorf("learned %q", p)
	}
	// The next one, about 2026 and dated in the same year, and one of the category's own folder.
	e.inbox("b.pdf", cert("2026", "05.12.2026"))
	d.settle(t, e)
	if res, err = d.resolve(t, d.lastItem(t).id, ActionApprove, nil, 1); err != nil || !strings.HasPrefix(res.Target, "Steuern/Anna/2026/") {
		t.Errorf("%+v %v", res, err)
	}
	m.set(says("steuern", "Andere Firma AG", ""))
	e.inbox("c.pdf", docgen.TextPDF("Andere Firma AG\nLohnausweis für das Jahr 2025\nDatum: 31.01.2026"))
	d.settle(t, e)
	if res, err = d.resolve(t, d.lastItem(t).id, ActionApprove, nil, 1); err != nil || !strings.HasPrefix(res.Target, "Steuern/2025/2026-01-31_") {
		t.Errorf("%+v %v", res, err)
	}
	// A document moved by the user teaches the folder in the same way.
	if err := os.MkdirAll(filepath.Join(e.root, "archive", "Steuern", "Firma", "2025"), 0o750); err != nil {
		t.Fatal(err)
	}
	e.userMove(res.Target, "Steuern/Firma/2025/"+filepath.Base(res.Target))
	d.sync(t, e)
	if p := d.fileRow(t, d.lastItem(t).fileID)["dir_pattern"]; p != "Steuern/Firma/{year}" {
		t.Errorf("learned from the move: %q", p)
	}
}
