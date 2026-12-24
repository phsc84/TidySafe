package naming

import (
	"regexp"
	"strings"
	"sync"

	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/dates"
)

// Reading existing archive names back (§10.8 Existing archive): the inverse of Target.

// Parsed are the values a file name gives for an imported reference.
type Parsed struct {
	Issuer string // the sanitized issuer label as it stands in the name
	Date   dates.Date
}

// DirMatches reports whether dir (relative to archive_root) is a rendering of the folder
// template tpl for any year and month, or a pattern of such a folder (DirPattern, C164). The comparison is
// NFC and case-insensitive, like APFS.
func DirMatches(tpl, dir string) bool {
	re, ok := templateRE(tpl, map[string]string{"{year}": `(?:\d{4}|\{year\})`, "{month}": `(?:0[1-9]|1[0-2]|\{month\})`}, "(?i)", "")
	return ok && re.MatchString(norm.NFC.String(dir))
}

// ParseName reads issuer and date from a base name without extension if the whole name is a
// rendering of tpl for the category, with an optional collision suffix _2 … _99 (§11). A
// template without {date} or {issuer} cannot be read back. A date that is not a calendar date,
// or differs from {year}/{month} in the same name, does not parse.
func ParseName(tpl, category, label string, accounts map[string]string, base string) (Parsed, bool) {
	account := make([]string, 0, len(accounts))
	for _, l := range accounts {
		if s, err := Sanitize(l); err == nil {
			account = append(account, regexp.QuoteMeta(s))
		}
	}
	accountRE := ""
	if len(account) > 0 {
		accountRE = `(?:_(?:` + strings.Join(account, "|") + `))?`
	}
	re, ok := templateRE(tpl, map[string]string{
		"{date}": `(\d{4}-\d{2}(?:-\d{2})?)`, "{year}": `(\d{4})`, "{month}": `(\d{2})`,
		"{issuer}": `([\p{L}\p{N}-]+)`, "{category}": regexp.QuoteMeta(category), "{label}": regexp.QuoteMeta(label),
		"{account?}": accountRE,
	}, "", `(?:_(?:[2-9]|[1-9][0-9]))?`)
	if !ok {
		return Parsed{}, false
	}
	m := re.FindStringSubmatch(norm.NFC.String(base))
	if m == nil {
		return Parsed{}, false
	}
	// The groups come in the order of the placeholders that have one; repeated placeholders
	// must agree.
	vals := map[string]string{}
	i := 1
	for _, ph := range placeholderRE.FindAllString(tpl, -1) {
		switch ph {
		case "{date}", "{year}", "{month}", "{issuer}":
			if v, seen := vals[ph]; seen && v != m[i] {
				return Parsed{}, false
			}
			vals[ph] = m[i]
			i++
		}
	}
	d, issuer := vals["{date}"], vals["{issuer}"]
	date, err := dates.Parse(d) // also a month (C133)
	if err != nil {
		return Parsed{}, false
	}
	p := Parsed{Issuer: issuer, Date: date}
	if s, err := Sanitize(issuer); err != nil || s != issuer || !p.Date.Valid() {
		return Parsed{}, false
	}
	for ph, want := range dirValues(p.Date) {
		if v, seen := vals[ph]; seen && v != want {
			return Parsed{}, false
		}
	}
	return p, true
}

// templateRE turns a template into an anchored expression: literals quoted, placeholders
// replaced by their pattern. ok is false for an unknown placeholder.
func templateRE(tpl string, patterns map[string]string, flags, tail string) (*regexp.Regexp, bool) {
	tpl = norm.NFC.String(tpl)
	var b strings.Builder
	b.WriteString(flags + "^")
	last := 0
	for _, loc := range placeholderRE.FindAllStringIndex(tpl, -1) {
		pat, ok := patterns[tpl[loc[0]:loc[1]]]
		if !ok {
			return nil, false
		}
		b.WriteString(regexp.QuoteMeta(tpl[last:loc[0]]) + pat)
		last = loc[1]
	}
	b.WriteString(regexp.QuoteMeta(tpl[last:]) + tail + "$")
	return compiled(b.String())
}

// maxCompiled bounds the kept expressions; a policy and its learned schemes need some hundreds.
const maxCompiled = 4096

var (
	compiledMu sync.Mutex
	compiledRE = map[string]*regexp.Regexp{}
)

// compiled keeps the expressions: the archive check compares every document with every learned scheme,
// and compiling takes nearly all of the time (C153).
func compiled(expr string) (*regexp.Regexp, bool) {
	compiledMu.Lock()
	defer compiledMu.Unlock()
	if re, ok := compiledRE[expr]; ok {
		return re, true
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, false
	}
	if len(compiledRE) >= maxCompiled {
		clear(compiledRE)
	}
	compiledRE[expr] = re
	return re, true
}
