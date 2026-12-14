package dates

import (
	"regexp"
	"strconv"
	"unicode/utf8"
)

// The year a document is about (SPEC §11, C58): a salary certificate for 2025 is issued in 2026 but
// belongs to the tax documents of 2025.

// aboutRunes: the year stands at the beginning, in the title or the form's head.
const aboutRunes = 4000

// aboutREs are the ways a document states its year, the clearest first.
var aboutREs = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:steuerjahr|steuerperiode|bemessungsjahr|bescheinigungsjahr|kalenderjahr|abrechnungsjahr|beitragsjahr|versicherungsjahr|tax year)\b\D{0,12}\b(20\d{2})\b`),
	regexp.MustCompile(`(?i)\b(?:0?1\.\s?(?:0?1\.|januar)\s?(20\d{2}))\s*(?:-|–|—|bis(?: zum)?)\s*31\.\s?(?:12\.|dezember)\s?(20\d{2})\b`),
	regexp.MustCompile(`(?i)\b(?:(?:für|im|in) )?(?:das |dem )?(?:jahr|year)\b\D{0,8}\b(20\d{2})\b`),
	regexp.MustCompile(`(?i)\b(?:lohnausweis|steuerausweis|steuerauszug|steuererklärung|kostenzusammenstellung|kostenübersicht|bescheinigung)\b\D{0,40}\b(20\d{2})\b`),
	regexp.MustCompile(`(?i)\b(?:per|am|zum|stand|bis)\s+31\.\s?(?:12\.|dezember)\s?(20\d{2})\b`),
	regexp.MustCompile(`(?i)\b31\.\s?12\.\s?(20\d{2})\s+(?:jahr|année|year)\b`), // the official salary certificate, read line by line
}

// firstLast: the first and the last day of one year, anywhere at the beginning; forms print them in
// separate fields.
var (
	firstDayRE = regexp.MustCompile(`\b0?1\.\s?0?1\.\s?(20\d{2})\b`)
	lastDayRE  = regexp.MustCompile(`\b31\.\s?12\.\s?(20\d{2})\b`)
)

// StatedYear is the year the document says it is about; 0 if it does not, or not clearly.
func StatedYear(text string) int {
	if utf8.RuneCountInString(text) > aboutRunes {
		text = string([]rune(text)[:aboutRunes])
	}
	for i, re := range aboutREs {
		years := map[int]bool{}
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			if i == 1 && m[1] != m[2] { // a period over more than one year
				continue
			}
			if y, err := strconv.Atoi(m[1]); err == nil {
				years[y] = true
			}
		}
		if len(years) == 1 {
			for y := range years {
				return y
			}
		}
	}
	first, both := map[string]bool{}, map[string]bool{}
	for _, m := range firstDayRE.FindAllStringSubmatch(text, -1) {
		first[m[1]] = true
	}
	for _, m := range lastDayRE.FindAllStringSubmatch(text, -1) {
		if first[m[1]] {
			both[m[1]] = true
		}
	}
	if len(both) == 1 {
		for s := range both {
			y, _ := strconv.Atoi(s)
			return y
		}
	}
	return 0
}

// AboutYear is the year a document dated d belongs to: the stated one if it is the year of the date
// or the year before, else the year of the date.
func AboutYear(text string, d Date) int {
	if y := StatedYear(text); y == d.Y || y == d.Y-1 {
		return y
	}
	return d.Y
}
