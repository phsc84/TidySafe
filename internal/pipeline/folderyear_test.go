package pipeline

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// moveInArchive moves an archived file like the user does over SMB, and lets TidySafe notice it.
func (r *running) moveInArchive(t *testing.T, e *env, from, to string) {
	t.Helper()
	a := filepath.Join(e.root, "archive")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(a, to)), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(a, from), filepath.Join(a, to)); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(time.Hour)
	r.do(r.syncTick)
}

// A folder scheme follows the year also where the year is part of a folder name, and where the
// first document was filed under the year before (§11.1, C115).
func TestLearnedFolderFollowsYear(t *testing.T) {
	for _, c := range []struct{ to, want string }{
		{"Wohnen/Strom 2026", "Wohnen/Strom 2027"},
		{"Wohnen/Strom/2025", "Wohnen/Strom/2027"},
	} {
		e := newEnv(t)
		e.setPolicy("mode: dry_run", "mode: live")
		d := e.startProcessing(t)
		d.next(t, e, "a.pdf", docgen.TextPDF("Gartenbau Muster GmbH\nBeleg 1\nDatum: 03.01.2026"))
		d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Gartenbau Muster", Date: "2026-01-03"})
		d.moveInArchive(t, e, e.files("archive")[0], c.to+"/2026-01-03_Gartenbau-Muster_Rechnung.pdf")
		e.clk.Advance(60 * 24 * time.Hour)
		d.next(t, e, "b.pdf", docgen.TextPDF("Gartenbau Muster GmbH\nBeleg 2\nDatum: 04.01.2027"))
		if _, err := os.Stat(filepath.Join(e.root, "archive", c.want, "2027-01-04_Gartenbau-Muster_Rechnung.pdf")); err != nil {
			t.Errorf("%s: the next year is not in %s: %v", c.to, c.want, e.files("archive"))
		}
		d.stop()
	}
}

// A folder learned with a fixed year by an earlier version is read as one for every year.
func TestYearlyDir(t *testing.T) {
	for _, c := range [][3]string{{"Wohnen/Strom 2026", "2026-05-01", "Wohnen/Strom {year}"}, {"Wohnen/{year}", "2026-05-01", "Wohnen/{year}"},
		{"Wohnen/Strom", "2026-05-01", "Wohnen/Strom"}, {"", "2026-05-01", ""}, {"Wohnen/2026", "", "Wohnen/2026"}} {
		if got := yearlyDir(c[0], c[1]); got != c[2] {
			t.Errorf("%q of %s: %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
