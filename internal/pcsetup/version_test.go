package pcsetup

import (
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// The version Go records in a build is the one build.ps1 gives it (§4.4, C152).
func TestBuildVersion(t *testing.T) {
	const commit = "fe5b3a4c51ba9be2d8b2a101d3769097786b63aa"
	for _, c := range []struct{ main, time, commit, modified, want string }{
		{"v0.0.0-20261222210130-fe5b3a4c51ba", "2026-12-22T21:01:30Z", commit, "false", "20261222T2101Z.fe5b3a4"},
		{"v1.0.0", "2026-12-22T22:01:30+01:00", commit, "false", "v1.0.0+20261222T2101Z.fe5b3a4"},
		{"v1.0.0+dirty", "2026-12-22T21:01:30Z", commit, "true", "20261222T2101Z.fe5b3a4-dirty"},
		{"(devel)", "", "", "", ""},
		{"(devel)", "2026-12-22T21:01:30Z", "", "", ""},
	} {
		bi := &debug.BuildInfo{Main: debug.Module{Version: c.main}, Settings: []debug.BuildSetting{
			{Key: "vcs.time", Value: c.time}, {Key: "vcs.revision", Value: c.commit}, {Key: "vcs.modified", Value: c.modified}}}
		if got := buildVersion(bi); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

func TestProgramVersion(t *testing.T) {
	if _, err := programVersion(filepath.Join(t.TempDir(), "none")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no file: %v", err)
	}
	other := filepath.Join(t.TempDir(), pcapp.ExeName)
	os.WriteFile(other, []byte("not a program"), 0o755)
	if _, err := programVersion(other); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Errorf("not a program: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := programVersion(self); err != nil { // a Go program; a test binary may have no commit
		t.Errorf("this program: %v", err)
	}
}

// The page Update shows the installed version and the new one (§20.3, C152).
func TestUpdatePageVersions(t *testing.T) {
	p := ready(t)
	os.WriteFile(p.env.Self, []byte("newer exe"), 0o755)
	p.env.Zone, p.env.Version = time.FixedZone("CET", 3600), "20261224T0308Z.54c5b6b"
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
	const now = "New version: 24 December 2026, 04:08"
	p.env.ProgramVersion = func(exe string) (string, error) {
		if exe != p.env.exe() {
			t.Errorf("asked for %s", exe)
		}
		return "20261223T2136Z.dbdff2a", nil
	}
	check("Current version: 23 December 2026, 22:36", now)
	p.env.ProgramVersion = nil // reads the file, which is no program here
	check("Current version: unknown", now)
	os.Remove(p.env.exe())
	check(now)
}
