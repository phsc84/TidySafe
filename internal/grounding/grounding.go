// Package grounding checks that what the language model says stands in the document (SPEC §10.5).
// It is pure (§5.1). Texts are normalized (§9.4) by the caller.
package grounding

import (
	_ "embed"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"

	"github.com/phsc84/tidysafe/internal/dates"
)

//go:embed stopwords.txt
var stopwordsFile string

var fold = cases.Fold()

var stopwords = func() map[string]bool {
	out := map[string]bool{}
	for _, l := range strings.Split(stopwordsFile, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out[fold.String(l)] = true
		}
	}
	return out
}()

const minIssuerRunes = 3

// Issuer reports whether the issuer stands in the text as whole words and is not only a generic
// word. also lists further words that are no sender: the category IDs and labels.
func Issuer(text, issuer string, also ...string) bool {
	i := fold.String(strings.Join(strings.Fields(issuer), " "))
	if utf8.RuneCountInString(i) < minIssuerRunes || stopwords[i] || !strings.ContainsFunc(i, unicode.IsLetter) ||
		strings.ContainsAny(i, `/\<>{}|`) || strings.Contains(i, "..") { // a path or a command, not a name
		return false
	}
	for _, w := range also {
		if fold.String(w) == i {
			return false
		}
	}
	return Index(fold.String(text), i) >= 0
}

// Fold makes upper and lower case the same, for Index.
func Fold(s string) string { return fold.String(s) }

// Index is where needle stands first in hay with no letter or digit directly before or after it, -1 if nowhere. Both
// are folded.
func Index(hay, needle string) int {
	word := func(r rune) bool { return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r)) }
	for from := 0; from < len(hay); {
		j := strings.Index(hay[from:], needle)
		if j < 0 {
			return -1
		}
		start := from + j
		before, _ := utf8.DecodeLastRuneInString(hay[:start])
		after, _ := utf8.DecodeRuneInString(hay[start+len(needle):])
		if !word(before) && !word(after) {
			return start
		}
		_, n := utf8.DecodeRuneInString(hay[start:])
		from = start + n
	}
	return -1
}

// Date reports whether the date is printed in one of the forms of §10.4.
func Date(text string, d dates.Date, w dates.Window) bool {
	for _, c := range dates.Candidates(text, w, false) {
		if c.Date == d {
			return true
		}
	}
	return false
}

// Amount reports whether a decimal amount ("1234.50") is printed, with or without grouping of the
// thousands; whole amounts also as "40", "40.–" or "40.-".
func Amount(text, value string) bool {
	whole, cents, _ := strings.Cut(strings.TrimPrefix(value, "-"), ".")
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	for len(cents) < 2 {
		cents += "0"
	}
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteString(`['’. ,]?`)
		}
		b.WriteRune(r)
	}
	end := `[.,]` + cents + `(?:\D|$)`
	if cents == "00" {
		end = `(?:[.,]00(?:\D|$)|[.,][–—-]|[^\d.,]|[.,](?:\D|$)|$)`
	}
	re, err := regexp.Compile(`(?:^|[^\d.,'’]|[^\d][.,'’])` + b.String() + end)
	return err == nil && re.MatchString(text)
}
