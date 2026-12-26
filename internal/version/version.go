// Package version reads the version of a build (SPEC §4.4, C134, C192), so that people see a date
// instead of a commit and the PC app knows which of two versions is newer. It is pure and shared by
// the Mac program and the PC app.
package version

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 1.0.0 is a release; 1.0.0+dev.20261222T2123Z.fe5b3a4[.modified] was built after it: time of the
// commit in UTC, commit.
var versionRE = regexp.MustCompile(`^(\d{1,4})\.(\d{1,4})\.(\d{1,4})(?:\+dev\.(\d{8}T\d{4}Z)\.([0-9a-f]{7,40})(\.modified)?)?$`)

const timeLayout = "20060102T1504Z"

// Info is a version taken apart. OK is false for any other text, e.g. a version from before C192.
type Info struct {
	Number  [3]int
	Release bool
	Time    time.Time // of a build between releases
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
	i := Info{Release: m[4] == "", Commit: m[5], Test: m[6] != "", OK: true}
	for n := range i.Number {
		i.Number[n], _ = strconv.Atoi(m[n+1]) // at most four digits
	}
	if !i.Release {
		t, err := time.Parse(timeLayout, m[4])
		if err != nil {
			return Info{}
		}
		i.Time = t
	}
	return i
}

// Text is the version for people: "1.0.0" for a release, "1.0.0, 22 December 2026, 21:23" for a build
// after it. Any other text stays as it is.
func Text(v string, loc *time.Location) string {
	i := Parse(v)
	if !i.OK || i.Release {
		return v
	}
	number, _, _ := strings.Cut(v, "+")
	out := number + ", " + i.Time.In(loc).Format("2 January 2006, 15:04")
	if i.Test {
		out += " (test build)"
	}
	return out
}

// Order compares two versions.
type Order int

const (
	Same Order = iota
	Older
	Newer
	Unknown // different, but neither is known to be the newer one
)

// Compare says what v is compared with other: first by the number, then a build after a release is
// newer than the release, then by the time. A version of another form is from before C192 and so older.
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
	}
	order := cmp.Or(cmp.Compare(a.Number[0], b.Number[0]), cmp.Compare(a.Number[1], b.Number[1]), cmp.Compare(a.Number[2], b.Number[2]))
	if order == 0 && a.Release != b.Release {
		order = 1
		if a.Release {
			order = -1
		}
	}
	switch cmp.Or(order, a.Time.Compare(b.Time)) {
	case -1:
		return Older
	case 1:
		return Newer
	}
	return Unknown
}
