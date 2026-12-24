package pcsetup

import (
	"debug/buildinfo"
	"errors"
	"io/fs"
	"regexp"
	"runtime/debug"
	"time"

	"github.com/phsc84/tidysafe/internal/version"
)

// versionText shows a version as a date instead of a commit (SPEC §20.3.1, C134).
func (e *Env) versionText(v string) string {
	loc := e.Zone
	if loc == nil {
		loc = time.Local
	}
	return version.Text(v, loc)
}

// installedVersion is the version of the program in the install folder for the page Update (§20.3, C152),
// "" if there is no program.
func (e *Env) installedVersion() string {
	read := e.ProgramVersion
	if read == nil {
		read = programVersion
	}
	v, err := read(e.exe())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return ""
	case err != nil || v == "":
		return "unknown"
	}
	return e.versionText(v)
}

// programVersion reads the version from the program file, without starting it.
func programVersion(exe string) (string, error) {
	bi, err := buildinfo.ReadFile(exe)
	if err != nil {
		return "", err
	}
	return buildVersion(bi), nil
}

var releaseRE = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// buildVersion makes the version of SPEC §4.4 from what Go records in each build, "" if it recorded no
// commit. For a test build the time is that of the commit, not of the build.
func buildVersion(bi *debug.BuildInfo) string {
	s := map[string]string{}
	for _, b := range bi.Settings {
		s[b.Key] = b.Value
	}
	t, err := time.Parse(time.RFC3339, s["vcs.time"])
	if err != nil || len(s["vcs.revision"]) < 7 {
		return ""
	}
	v := t.UTC().Format("20060102T1504Z") + "." + s["vcs.revision"][:7]
	if s["vcs.modified"] == "true" {
		return v + "-dirty"
	}
	if releaseRE.MatchString(bi.Main.Version) {
		v = bi.Main.Version + "+" + v
	}
	return v
}
