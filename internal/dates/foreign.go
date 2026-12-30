package dates

import (
	"regexp"
)

// Dates that belong to something else than the document (§10.4, C220).

// foreignRE: the words in front of a date (lower case) that say it is the date of another letter, of a
// payment, a delivery or a birth, although a general keyword stands there: "Ihr Schreiben vom",
// "zahlbar per", "due date".
var foreignRE = regexp.MustCompile(`(?:^|[^\p{L}])(?:` +
	`\p{L}*(?:schreiben|schreibens|brief|briefes|mail|nachricht|anfrage|telefonat|gespräch|antrag|bestellung|auftrag|vertrag|vertrages|gesetz|gesetzes) vom` +
	`|(?:zahlbar|fällig)(?: netto)? per` +
	`|(?:due|order|delivery|birth) date|date (?:due|of birth|of delivery)|date of (?:the|your) (?:order|delivery)` +
	`|datum der (?:lieferung|bestellung|leistung|geburt|zahlung)` +
	`)[ :.]*$`)

// foreignRunes is how far in front of a date foreignRE looks.
const foreignRunes = 60

// weekdayRE: "Montag, 3. November 2026" is no place.
var weekdayRE = regexp.MustCompile(`(?i)(?:montag|dienstag|mittwoch|donnerstag|freitag|samstag|sonnabend|sonntag|monday|tuesday|wednesday|thursday|friday|saturday|sunday), ?(?:den |the )?$`)

// letterRunes: a letterhead stands at the beginning of the text.
const letterRunes = 2000

// general are the keywords that also stand in front of the dates of other things.
var general = map[string]bool{"datum": true, "date": true, "per": true, "vom": true}

// dropForeign takes the keyword from the dates that belong to something else.
func dropForeign(text string, cs []Candidate) []Candidate {
	runes := []rune(text)
	for i, c := range cs {
		if general[c.Keyword] && foreignRE.MatchString(lowerRunes(runes[max(0, c.Start-foreignRunes):c.Start])) {
			cs[i].Score, cs[i].Keyword = 0, ""
		}
	}
	return cs
}

// contradicted reports whether a letterhead ("Musterdorf, 3. November 2026") gives another date than
// the one chosen by a general keyword. A date much older than the chosen one is no letterhead but, for
// example, a date of birth.
func contradicted(text string, r Result) bool {
	for _, c := range r.Candidates {
		if c.Date == r.Date && c.Score > 0 && !general[c.Keyword] {
			return false
		}
	}
	runes := []rune(text)
	oldest := r.Date.AddDays(-letterheadDays).String()
	for _, c := range r.Candidates {
		if c.Date == r.Date || c.Start > letterRunes || c.Date.String() < oldest {
			continue
		}
		before := string(runes[max(0, c.Start-40):c.Start])
		if placeRE.MatchString(before) && !weekdayRE.MatchString(before) {
			return true
		}
	}
	return false
}
