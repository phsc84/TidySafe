package naming

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/dates"
)

// Folder and file name set by the user (§11.1).

var (
	// ErrBadOverride: a folder or name entered by the user breaks the rules of §11.1.
	ErrBadOverride = errors.New("naming: invalid folder or name")

	overrideRunesRE = regexp.MustCompile(`^[\p{L}\p{N} ._()&-]+$`)
)

// Limits of §11.1.
const (
	MaxDirSegments   = 6
	MaxSegmentRunes  = 64
	MaxOverrideBytes = MaxBaseBytes // the base name without extension
)

// CheckDirOverride validates a folder relative to archive_root and returns it in NFC: 1–6
// "/"-separated segments of 1–64 runes from [\p{L}\p{N} ._()&-], none starting with "." or "-"
// (so "." and ".." are impossible). Staying inside archive_root follows from the segment rules;
// the executor checks the folder chain for symlinks when it moves (I3).
func CheckDirOverride(dir string) (string, error) {
	dir = norm.NFC.String(dir)
	segs := strings.Split(dir, "/")
	if dir == "" || len(segs) > MaxDirSegments {
		return "", fmt.Errorf("%w: 1–%d folders separated by /", ErrBadOverride, MaxDirSegments)
	}
	for _, s := range segs {
		switch {
		case s == "":
			return "", fmt.Errorf("%w: empty folder name", ErrBadOverride)
		case utf8.RuneCountInString(s) > MaxSegmentRunes:
			return "", fmt.Errorf("%w: folder %q is longer than %d characters", ErrBadOverride, s, MaxSegmentRunes)
		case !overrideRunesRE.MatchString(s):
			return "", fmt.Errorf("%w: folder %q may contain letters, digits, space and . _ ( ) & - only", ErrBadOverride, s)
		case strings.HasPrefix(s, ".") || strings.HasPrefix(s, "-"):
			return "", fmt.Errorf("%w: folder %q must not start with . or -", ErrBadOverride, s)
		}
	}
	return dir, nil
}

// CheckNameOverride validates a base name without extension and returns it in NFC: 1–110
// bytes from [\p{L}\p{N} ._()&-], not starting with "." (§11.1).
func CheckNameOverride(name string) (string, error) {
	name = norm.NFC.String(name)
	switch {
	case name == "" || len(name) > MaxOverrideBytes:
		return "", fmt.Errorf("%w: the name must have 1–%d bytes", ErrBadOverride, MaxOverrideBytes)
	case !overrideRunesRE.MatchString(name):
		return "", fmt.Errorf("%w: the name may contain letters, digits, space and . _ ( ) & - only", ErrBadOverride)
	case strings.HasPrefix(name, "."):
		return "", fmt.Errorf("%w: the name must not start with a dot", ErrBadOverride)
	}
	return name, nil
}

// OverrideNames returns the collision candidates name, name_2 … name_99 for a user-set base
// name; candidates whose base would exceed 110 bytes are left out (§11).
func OverrideNames(base, ext string) []string {
	var out []string
	for i := 1; i <= 99; i++ {
		suffix := ""
		if i > 1 {
			suffix = fmt.Sprintf("_%d", i)
		}
		if len(base)+len(suffix) <= MaxBaseBytes {
			out = append(out, base+suffix+"."+ext)
		}
	}
	return out
}

// SchemeParams are the document values a learned scheme abstracts from (§11.1).
type SchemeParams struct {
	Date         dates.Date
	Issuer       string // issuer label (sanitized for the name)
	Label        string // category label
	AccountLabel string // own account label, "" if none
	Payment      string // payment method, "" if none
}

// DirPattern turns a user-set folder into a pattern: the document year becomes {year} wherever it
// stands alone in a segment ("2026", "Strom 2026"); a two-digit segment equal to the month directly
// after a year segment becomes {month}. If the document year does not occur, a segment that is the
// year before or after it becomes {year}: a letter of January is often filed under the old year,
// and a fixed year would send every later document of the sender there. It leaves a pattern as it is.
func DirPattern(dir string, d dates.Date) string {
	month := fmt.Sprintf("%02d", d.M)
	segs := strings.Split(dir, "/")
	found := strings.Contains(dir, "{year}")
	for i, s := range segs {
		segs[i] = yearPattern(s, d.Y)
		found = found || segs[i] != s
		if segs[i] == "{year}" && s != "{year}" && i+1 < len(segs) && segs[i+1] == month {
			segs[i+1] = "{month}"
		}
	}
	for i, s := range segs {
		if !found && (s == fmt.Sprintf("%04d", d.Y-1) || s == fmt.Sprintf("%04d", d.Y+1)) {
			segs[i] = "{year}"
		}
	}
	return strings.Join(segs, "/")
}

// yearPattern replaces the year in a folder name where no digit stands directly beside it.
func yearPattern(seg string, year int) string {
	y := fmt.Sprintf("%04d", year)
	digit := func(i int) bool { return i >= 0 && i < len(seg) && seg[i] >= '0' && seg[i] <= '9' }
	for i := 0; i+len(y) <= len(seg); i++ {
		if seg[i:i+len(y)] == y && !digit(i-1) && !digit(i+len(y)) {
			return seg[:i] + "{year}" + seg[i+len(y):]
		}
	}
	return seg
}

// datePattern replaces the document date in a name: YYYY-MM-DD becomes {date}; without one,
// YYYY-MM becomes {year}-{month}, and without that, YYYY alone {year}. Each stands by itself, so
// that the year in another month ("2026-12") or a longer number stays as it is. A date without a day
// is always {year}-{month} (C133).
func datePattern(name string, d dates.Date) string {
	if s := d.String(); !d.MonthOnly() && strings.Contains(name, s) {
		return strings.Replace(name, s, "{date}", 1)
	}
	digit := func(b byte) bool { return b >= '0' && b <= '9' }
	for _, c := range []struct{ old, ph string }{
		{fmt.Sprintf("%04d-%02d", d.Y, d.M), "{year}-{month}"}, {fmt.Sprintf("%04d", d.Y), "{year}"},
	} {
		for from := 0; ; {
			i := strings.Index(name[from:], c.old)
			if i < 0 {
				break
			}
			i += from
			end := i + len(c.old)
			before := i > 0 && (digit(name[i-1]) || (i > 1 && name[i-1] == '-' && digit(name[i-2])))
			after := end < len(name) && (digit(name[end]) || (end+1 < len(name) && name[end] == '-' && digit(name[end+1])))
			if !before && !after {
				return name[:i] + c.ph + name[end:]
			}
			from = i + 1
		}
	}
	return name
}

// NamePattern turns a user-set base name into a pattern: the document date becomes {date},
// {year}-{month} or {year} (datePattern), "_" + the sanitized account label {account?}, the sanitized
// issuer {issuer} and the category label {label}.
func NamePattern(name string, p SchemeParams) string {
	replace := func(s, old, ph string) string {
		if old == "" || strings.Contains(old, "{") {
			return s
		}
		from := 0
		for _, m := range append(placeholderRE.FindAllStringIndex(s, -1), []int{len(s), len(s)}) { // never inside one (C167)
			if i := strings.Index(s[from:m[0]], old); i >= 0 {
				return s[:from+i] + ph + s[from+i+len(old):]
			}
			from = m[1]
		}
		return s
	}
	name = datePattern(name, p.Date)
	if acc, err := Sanitize(p.AccountLabel); err == nil {
		name = replace(name, "_"+acc, "{account?}")
	}
	if p.Payment != "" {
		name = replace(name, p.Payment, "{payment}")
		name = replace(name, p.Issuer, "{sender}")
	}
	if iss, err := Sanitize(p.Issuer); err == nil {
		name = replace(name, iss, "{issuer}")
	}
	return replace(name, p.Label, "{label}")
}

var fixedDateRE = regexp.MustCompile(`\d{4}-\d{2}(?:-\d{2})?`)

// fixedDates finds the dates, also without a day, that stand by themselves in a name or a pattern.
func fixedDates(s string) (at [][]int, found []dates.Date) {
	joined := func(b byte) bool { return b == '-' || b >= '0' && b <= '9' }
	for _, m := range fixedDateRE.FindAllStringIndex(s, -1) {
		if m[0] > 0 && joined(s[m[0]-1]) || m[1] < len(s) && joined(s[m[1]]) {
			continue // part of a longer number
		}
		if d, err := dates.Parse(s[m[0]:m[1]]); err == nil && d.Y >= 1900 && d.Y < 2100 {
			at, found = append(at, m), append(found, d)
		}
	}
	return at, found
}

// DateIn is the date a base name shows; ok is false if it shows none, or several.
func DateIn(name string) (d dates.Date, ok bool) {
	if _, found := fixedDates(name); len(found) == 1 {
		return found[0], true
	}
	return dates.Date{}, false
}

// FreeDate reads a name scheme with a fixed date as one for every document (§11.1, C204): the date
// belongs to the document it was learned from, and the next one has its own. If the scheme shows the
// document's date as well, or several fixed ones, there is no scheme ("").
func FreeDate(pattern string) string {
	at, found := fixedDates(pattern)
	switch {
	case len(found) == 0:
		return pattern
	case len(found) > 1 || strings.Contains(pattern, "{date}") || strings.Contains(pattern, "{year}"):
		return ""
	case found[0].MonthOnly():
		return pattern[:at[0][0]] + "{year}-{month}" + pattern[at[0][1]:]
	}
	return pattern[:at[0][0]] + "{date}" + pattern[at[0][1]:]
}
