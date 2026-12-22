// Package version reads the version of a build (SPEC §4.4, C134): the time and the commit it was made
// from, so that people see a date and the PC app knows which of two versions is newer. It is pure and
// shared by the Mac program and the PC app.
package version

import (
	"regexp"
	"strings"
	"time"
)

// [v1.0.0+]20261222T2123Z.fe5b3a4[-dirty]: release tag, time of the commit in UTC, commit.
var versionRE = regexp.MustCompile(`^(?:v?(\d+\.\d+(?:\.\d+)?)\+)?(\d{8}T\d{4}Z)\.([0-9a-f]{7,40})(-dirty)?$`)

const timeLayout = "20060102T1504Z"

// Info is a version taken apart. OK is false for one without a date, e.g. from before C134.
type Info struct {
	Release string // "1.0.0", "" between releases
	Time    time.Time
	Commit  string
	Test    bool // built with uncommitted changes
	OK      bool
}

// Parse takes a version apart.
func Parse(v string) Info {
	m := versionRE.FindStringSubmatch(v)
	if m == nil {
		return Info{}
	}
	t, err := time.Parse(timeLayout, m[2])
	if err != nil {
		return Info{}
	}
	return Info{Release: m[1], Time: t, Commit: m[3], Test: m[4] != "", OK: true}
}

func text(v string, loc *time.Location, layout string) string {
	i := Parse(v)
	if !i.OK {
		return v
	}
	out := i.Time.In(loc).Format(layout)
	if i.Release != "" {
		out = i.Release + ", " + out
	}
	if i.Test {
		out += " (test build)"
	}
	return out
}

// Text is the version for people: "22 December 2026, 21:23", after a release "1.0.0, 22 December …".
// A version without a date stays as it is.
func Text(v string, loc *time.Location) string { return text(v, loc, "2 January 2006, 15:04") }

// Short is Text with the date as on the web pages: "2026-12-22 21:23".
func Short(v string, loc *time.Location) string { return text(v, loc, "2006-01-02 15:04") }

// Commit is the commit of a version, "" if it does not say.
func Commit(v string) string { return Parse(v).Commit }

// Order compares two versions.
type Order int

const (
	Same Order = iota
	Older
	Newer
	Unknown // different, but at least one has no date
)

// Compare says what v is compared with other. A version without a date is from before C134 and so older
// than one with a date.
func Compare(v, other string) Order {
	a, b := Parse(v), Parse(other)
	switch {
	case strings.TrimSpace(v) == strings.TrimSpace(other):
		return Same
	case !a.OK && !b.OK:
		return Unknown
	case !a.OK:
		return Older
	case !b.OK:
		return Newer
	case a.Time.Before(b.Time):
		return Older
	case a.Time.After(b.Time):
		return Newer
	}
	return Unknown
}
