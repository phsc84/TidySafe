package pcsetup

import (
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
