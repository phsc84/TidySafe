package dates

import "regexp"

// letterheadDays: a letter that waits longer than this is not filed by its letterhead.
const letterheadDays = 400

// placeRE is a place in front of a date: "Musterdorf, ", "St. Musterdorf, den ".
var placeRE = regexp.MustCompile(`(?:^|[^\p{L}])\p{Lu}[\p{L}.\-]+, ?(?:den |le |the )?$`)

// Letterhead finds the date of a letter that has no keyword, "Musterdorf, 3. November 2026", in the
// beginning of its text (§10.4, C126). It is only a hint for the user: "Muster, 05.06.2013" on a
// doctor's bill is a date of birth. So it counts only if the text has no date with a keyword, only for
// the last 400 days, and only if it is the only one.
func Letterhead(head string, w Window) Result {
	var out Result
	oldest := FromTime(w.Today.time().AddDate(0, 0, -letterheadDays))
	runes := []rune(head)
	for _, c := range Candidates(head, w, false) {
		if c.Score > 0 {
			return Result{}
		}
		if c.Date.String() < oldest.String() || c.Date.String() > w.Today.String() || !placeRE.MatchString(string(runes[max(0, c.Start-40):c.Start])) {
			continue
		}
		if out.Found && out.Date != c.Date {
			return Result{}
		}
		out.Date, out.Found = c.Date, true
	}
	return out
}
