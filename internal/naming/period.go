package naming

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/dates"
)

// Periods in learned names and folders (§11.1, C205): a day, month, quarter or year written there belongs to
// the document the scheme was learned from, and the sender's next one must not get it.

const (
	yearMark  = "\x01" // stands for {year}, and otherMark for every other placeholder, while a scheme is read
	otherMark = "\x02"
	quarters  = `(?:Quartal|Quarter|Halbjahr|Semester|Trimester)`
	ordinals  = `(?:\d|I{1,3}|IV|(?:erste|zweite|dritte|vierte)[sn]?)`
)

// periodREs find periods in numbers. What stands beside a match is part of it, because \b takes "_" for a letter.
var periodREs = []*regexp.Regexp{
	regexp.MustCompile(`(?:^|\D)(?:19|20)\d{2}(?:\D|$)`),                                              // 2025
	regexp.MustCompile(`(?:^|\D)(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])?(?:\D|$)`),     // 20260115, 202601
	regexp.MustCompile(`(?:^|\D)(?:0[1-9]|[12]\d|3[01])?(?:0[1-9]|1[0-2])(?:19|20)\d{2}(?:\D|$)`),     // 15012026, 012026
	regexp.MustCompile(`(?:^|\D)(?:0?[1-9]|[12]\d|3[01])\.\s?(?:0?[1-9]|1[0-2])\.(?:\d{2})?(?:\D|$)`), // 15.1., 15.01.26
	regexp.MustCompile(`\d\.\s?` + yearMark + `|(?:^|\D)(?:0[1-9]|[12]\d|3[01])[ _-]` + yearMark),     // 1.{year}, 01_{year}
	regexp.MustCompile(yearMark + `[ ._-]?\d{2}(?:\D|$)`),                                             // {year}_01, {year}-26
}

// quarterREs find quarters, half-years and weeks.
var quarterREs = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:^|[^\pL\d])(?:Q[1-4]|[1-4]Q|KW[ ._-]?\d{1,2})(?:[^\pL\d]|$)`),                                                      // Q1, KW 12
	regexp.MustCompile(`(?i)(?:^|[^\pL\d])HJ? ?[12][ ._-]?` + yearMark + `|` + yearMark + `[ ._-]?HJ? ?[12](?:[^\pL\d]|$)`),                       // H1 {year}
	regexp.MustCompile(`(?i)(?:^|[^\pL\d])(?:` + ordinals + `[ ._-]{0,2}` + quarters + `|` + quarters + `[ ._-]?` + ordinals + `)(?:[^\pL\d]|$)`), // 1. Quartal
}

// marked is s in NFC with one character for each placeholder.
func marked(s string) string {
	return placeholderRE.ReplaceAllStringFunc(norm.NFC.String(s), func(ph string) string {
		if ph == "{year}" {
			return yearMark
		}
		return otherMark
	})
}

// hasPeriod reports whether a name scheme shows a period outside its placeholders. A short name of a month
// counts only beside the year, because Jan and Mar can be people.
func hasPeriod(pattern string) bool {
	s := marked(pattern)
	if matchesAny(periodREs, s) || matchesAny(quarterREs, s) {
		return true
	}
	for _, m := range monthsIn(s) {
		if !m.short || m.besideYear {
			return true
		}
	}
	return false
}

func matchesAny(res []*regexp.Regexp, s string) bool {
	return slices.ContainsFunc(res, func(re *regexp.Regexp) bool { return re.MatchString(s) })
}

// monthName is the name of a month in a name or folder.
type monthName struct {
	month             int
	short, besideYear bool
}

var (
	wordRE = regexp.MustCompile(`\pL+`)
	// longMonthRE: names that also start longer words ("Oktoberabrechnung") and nothing else.
	longMonthRE = regexp.MustCompile(`^(?:januar|februar|september|oktober|november|dezember)`)
)

// monthsIn finds the names of months in a marked text.
func monthsIn(s string) []monthName {
	var out []monthName
	for _, at := range wordRE.FindAllStringIndex(s, -1) {
		w := strings.ToLower(s[at[0]:at[1]])
		m := dates.Month(w)
		if m == 0 {
			m = dates.Month(longMonthRE.FindString(w))
		}
		if m == 0 {
			continue
		}
		const sep = " ._-"
		out = append(out, monthName{month: m,
			short: w == "sept" || w != "mai" && utf8.RuneCountInString(w) <= 3,
			besideYear: strings.HasSuffix(strings.TrimRight(s[:at[0]], sep), yearMark) ||
				strings.HasPrefix(strings.TrimLeft(s[at[1]:], sep), yearMark)})
	}
	return out
}

var (
	monthDirRE  = regexp.MustCompile(`^(?:0[1-9]|1[0-2])$`)
	monthLastRE = regexp.MustCompile(`\{year\}([ ._-])(?:0[1-9]|1[0-2])($|\D)`)
	monthHeadRE = regexp.MustCompile(`^(?:0[1-9]|1[0-2])([ ._-])\{year\}`)
)

// freeMonths makes a folder scheme one for every month: a month in digits directly after the year, or beside it
// in one folder name, becomes {month}. There is no placeholder for a month's name or a quarter, so the
// scheme ends above such a folder; "" if nothing is left.
func freeMonths(segs []string, d dates.Date) string {
	afterYear := false
	for i, s := range segs {
		if i > 0 && segs[i-1] == "{year}" && monthDirRE.MatchString(s) {
			s = "{month}"
		}
		s = monthLastRE.ReplaceAllString(s, "{year}${1}{month}$2")
		s = monthHeadRE.ReplaceAllString(s, "{month}${1}{year}")
		segs[i] = s
		afterYear = afterYear || strings.Contains(s, "{year}")
		if monthFolder(s, afterYear, d) {
			return strings.Join(segs[:i], "/")
		}
	}
	return strings.Join(segs, "/")
}

// monthFolder reports whether a folder is for one month or quarter only. Without a year above it, or with a short
// name, which can be a person's, it must be the document's month and nothing else.
func monthFolder(seg string, afterYear bool, d dates.Date) bool {
	s := marked(seg)
	if afterYear && matchesAny(quarterREs, s) {
		return true
	}
	alone := len(wordRE.FindAllString(s, -1)) == 1
	for _, m := range monthsIn(s) {
		if m.besideYear || afterYear && !m.short || alone && m.month == d.M {
			return true
		}
	}
	return false
}
