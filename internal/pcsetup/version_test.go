package pcsetup

import (
	"errors"
	"os"
	"slices"
	"testing"
	"time"
)

// The page Update shows the installed version and the new one (§20.3, C152).
func TestUpdatePageVersions(t *testing.T) {
	p := ready(t)
	os.WriteFile(p.env.Self, []byte("newer exe"), 0o755)
	p.env.Zone, p.env.Version = time.FixedZone("CET", 3600), "0.12.0+dev.20261224T0308Z.54c5b6b"
	check := func(want ...string) {
		t.Helper()
		p.setup(Options{}, scriptUI{choices: []int{-1}})
		if len(p.ui.choice) != 1 || p.ui.choice[0].Title != "Update TidySafe on this PC" {
			t.Fatalf("pages %+v", p.ui.choice)
		}
		var got []string
		for _, b := range p.ui.choice[0].Blocks {
			if b.Kind == BlockFact {
				got = append(got, b.Name+": "+b.Text)
			}
		}
		want = append([]string{"Program: " + p.env.ProgramDir, "Settings: " + p.env.Files.Dir}, want...)
		if !slices.Equal(got, want) {
			t.Errorf("\n got %q\nwant %q", got, want)
		}
	}
	const now = "New version: 0.12.0, 24 December 2026, 04:08"
	installed, readErr := "0.12.0+dev.20261223T2136Z.dbdff2a", error(nil)
	p.env.ProgramVersion = func(exe string) (string, error) {
		if exe != p.env.exe() {
			t.Errorf("asked for %s", exe)
		}
		return installed, readErr
	}
	check("Current version: 0.12.0, 23 December 2026, 22:36", now)
	installed = "0.12.0" // before C192
	check("Current version: an earlier version", now)
	readErr = errors.New("no version")
	check("Current version: unknown", now)
	readErr = os.ErrNotExist
	check(now)
}
