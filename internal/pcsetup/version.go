package pcsetup

import (
	"time"

	"github.com/phsc84/tidysafe/internal/version"
)

// Versions in the setup window: dates instead of commits (SPEC §20.3.1, C134).

func (e *Env) versionText(v string) string {
	loc := e.Zone
	if loc == nil {
		loc = time.Local
	}
	return version.Text(v, loc)
}

// showUpdate says how the version on the Mac ("" if none) differs from the one this app would install,
// and returns the question for the installation.
func (e *Env) showUpdate(mac string) string {
	onMac := e.versionText(mac)
	if !version.Parse(mac).OK && version.Parse(e.Version).OK {
		onMac = "an earlier version"
	}
	both := func(head string) {
		e.done(head)
		e.done("on the Mac:  " + onMac)
		e.done("this app:    " + e.versionText(e.Version))
	}
	if mac == "" {
		e.done("TidySafe is not installed on the Mac yet. This app installs the version of " + e.versionText(e.Version) + ".")
		return "Install TidySafe on the Mac now?"
	}
	switch version.Compare(mac, e.Version) {
	case version.Same:
		e.done("The Mac is up to date: " + onMac + ". Installing it again repairs it.")
		return "Install it again now?"
	case version.Newer:
		both("WARNING: this app is older than TidySafe on the Mac. Installing would be a step back.")
		return "Install the older version anyway?"
	case version.Older:
		both("There is an update for TidySafe on the Mac.")
		return "Install the update now?"
	}
	both("The Mac has a different version of TidySafe.")
	return "Install the version of this app now?"
}
