package naming

import (
	"regexp"
	"strings"
)

// Numbers in learned names (§11.1, C219): that of an invoice belongs to the document the name was learned from,
// that of a contract to all of the sender's, and that of the user's own filing system to none.

const (
	checkedDigits = 3 // a shorter number stands in nearly every text by chance
	spacedDigits  = 5 // from here on, a text may write it with other separators than the name

	beforeANumber = `(?:^|[^\d.,]|(?:^|\D)[.,])`
	afterANumber  = `(?:$|[^\d.,]|[.,](?:$|\D))`
)

var (
	numberRE     = regexp.MustCompile(`\d+(?:[ .-]\d+)*`)
	noSeparators = strings.NewReplacer(" ", "", ".", "", "-", "")
)

// ForeignNumber reports whether a name scheme has a number that stands in learned, the text of the document
// the scheme comes from, but not in text, that of the next one. If learned is not known (""), it counts as one that
// has the number.
func ForeignNumber(pattern, learned, text string) bool {
	for _, n := range numberRE.FindAllString(marked(pattern), -1) {
		if len(noSeparators.Replace(n)) >= checkedDigits && (learned == "" || showsNumber(learned, n)) && !showsNumber(text, n) {
			return true
		}
	}
	return false
}

// showsNumber reports whether text has the number n, not as a part of a longer one or of a date.
func showsNumber(text, n string) bool {
	digits := noSeparators.Replace(n)
	expr := regexp.QuoteMeta(n) + "|" + digits
	if len(digits) >= spacedDigits {
		expr = strings.Join(strings.Split(digits, ""), `[ .\-/'’]?`)
	}
	re, ok := compiled(beforeANumber + "(?:" + expr + ")" + afterANumber)
	return ok && re.MatchString(text)
}
