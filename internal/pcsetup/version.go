package pcsetup

import (
	"errors"
	"io/fs"
	"time"

	"github.com/phsc84/tidysafe/internal/version"
)

// versionText shows a version with a date instead of a commit (SPEC §20.3.1, C134).
func (e *Env) versionText(v string) string {
	loc := e.Zone
	if loc == nil {
		loc = time.Local
	}
	return version.Text(v, loc)
}

// Every program from before C192 has this version in its properties, whatever it was built from. A
// release never has it, because the first one is 1.0.0.
const beforeC192 = "0.12.0"

const earlierVersion = "an earlier version"

// installedVersion is the version of the program in the install folder for the page Update (§20.3, C152),
// "" if there is no program.
func (e *Env) installedVersion() string {
	v, err := e.ProgramVersion(e.exe())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return ""
	case err != nil || v == "":
		return "unknown"
	case v == beforeC192:
		return earlierVersion
	}
	return e.versionText(v)
}
