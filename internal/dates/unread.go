package dates

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Dates that the patterns of §10.4 cannot read or that lie outside the window (§10.4, C222). They are never
// a date of the document, but they show that a weaker keyword must not decide: with "Rechnungsdatum:
// 03/11/2026 … vom 01.10.2026 bis 31.10.2026", the end of the period is not the date of the invoice.

// moreMonths are the months in French and Italian, which only show that there is a date.
const moreMonths = `janvier|février|fevrier|mars|avril|juin|juillet|août|aout|septembre|octobre|novembre|décembre|decembre|` +
	`gennaio|febbraio|marzo|aprile|maggio|giugno|luglio|agosto|settembre|ottobre|dicembre`

var (
	// "03/11/2026", "2026/11/03", "3 . 11 . 2026", "03-11-26"
	anyNumericRE = regexp.MustCompile(`\b(\d{1,4}) ?([./–-]) ?(\d{1,2}) ?[./–-] ?(\d{4}|\d{2})\b`)
	// "3.Nov.2026", "3. Nov. 26", "3 novembre 2026", "3rd November 2026"
	anyDayRE = regexp.MustCompile(`(?i)\b\d{1,2}(?:st|nd|rd|th)?[. -]{0,2}(?:of )?(?:` + monthAlternatives() + `|` + moreMonths + `)[.,]?[ -]?'?(?:\d{4}|\d{2})\b`)
	// "November 3, 2026", "Nov 3rd 2026"
	anyMonthRE = regexp.MustCompile(`(?i)\b(?:` + monthAlternatives() + `|` + moreMonths + `)\.? \d{1,2}(?:st|nd|rd|th)?,? \d{4}\b`)
)

// unread reports whether a stronger keyword than that of the chosen date stands in front of a date that was
// not read. top is the score of the chosen one.
func unread(text string, w Window, keywords []keyword, chosen Date, top int) bool {
	lower := []rune(lowerRunes([]rune(text)))
	stronger := func(at int) (keyword string, ok bool) {
		start := utf8.RuneCountInString(text[:at])
		score, keyword := bestKeyword(lower, start, keywords)
		if score <= top || general[keyword] && foreignRE.MatchString(string(lower[max(0, start-foreignRunes):start])) {
			return "", false
		}
		return keyword, true
	}
	for _, re := range []*regexp.Regexp{anyDayRE, anyMonthRE} {
		for _, m := range re.FindAllStringIndex(text, -1) {
			if _, ok := stronger(m[0]); ok {
				return true
			}
		}
	}
	for _, m := range anyNumericRE.FindAllStringSubmatchIndex(text, -1) {
		keyword, ok := stronger(m[0])
		if !ok {
			continue
		}
		can := readings(text[m[2]:m[3]], text[m[6]:m[7]], text[m[8]:m[9]], w)
		if slices.Contains(can, chosen) {
			continue // written in another way
		}
		if slices.ContainsFunc(can, w.Contains) {
			return true
		}
		// Outside the window, or misread by OCR ("33.11.2026"): only behind a keyword that means nothing else.
		if !general[keyword] && (len(can) > 0 || text[m[4]:m[5]] == "." && m[9]-m[8] == 4) {
			return true
		}
	}
	return false
}

// readings are the dates that three numbers can mean: day or month first, or the year first.
func readings(a, b, c string, w Window) (out []Date) {
	n := func(s string) int { i, _ := strconv.Atoi(strings.TrimSpace(s)); return i }
	x, y, z := n(a), n(b), n(c)
	add := func(d Date) {
		if d.Valid() && !d.MonthOnly() {
			out = append(out, d)
		}
	}
	switch {
	case len(a) == 4:
		add(Date{x, y, z})
	case len(a) <= 2:
		if len(c) == 2 {
			z = expandYear(z, w.Today.Y)
		}
		add(Date{z, y, x})
		add(Date{z, x, y})
	}
	return out
}
