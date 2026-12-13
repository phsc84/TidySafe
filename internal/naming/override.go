package naming

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/phsc84/tidysafe/internal/dates"
	"golang.org/x/text/unicode/norm"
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

// DirPattern turns a user-set folder into a pattern: every segment equal to the document year
// becomes {year}; a two-digit segment equal to the month directly after it becomes {month}.
func DirPattern(dir string, d dates.Date) string {
	year, month := fmt.Sprintf("%04d", d.Y), fmt.Sprintf("%02d", d.M)
	segs := strings.Split(dir, "/")
	for i, s := range segs {
		if s == year {
			segs[i] = "{year}"
			if i+1 < len(segs) && segs[i+1] == month {
				segs[i+1] = "{month}"
			}
		}
	}
	return strings.Join(segs, "/")
}

// datePattern replaces the document date in a name: YYYY-MM-DD becomes {date}; without one,
// YYYY-MM becomes {year}-{month}, and without that, YYYY alone {year}. Each stands by itself, so
// that the year in another month ("2026-12") or a longer number stays as it is.
func datePattern(name string, d dates.Date) string {
	if s := d.String(); strings.Contains(name, s) {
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
		return strings.Replace(s, old, ph, 1)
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
