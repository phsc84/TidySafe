package dates

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type keyword struct {
	word   []rune
	weight int
}

// Keyword weights of §10.4 (matched case-insensitively as whole words).
var keywords = []keyword{
	{[]rune("rechnungsdatum"), 100}, {[]rune("invoice date"), 100},
	{[]rune("belegdatum"), 90}, {[]rune("auszugsdatum"), 90}, {[]rune("abrechnungsdatum"), 90}, {[]rune("statement date"), 90},
	{[]rune("stichtag"), 60}, {[]rune("datum der rechnung"), 60},
	{[]rune("datum"), 50}, {[]rune("date"), 50},
	{[]rune("per"), 30}, {[]rune("vom"), 30},
}

// dueKeywords announce the date an invoice is due or charged (C44), see Printed.
var dueKeywords = []keyword{
	{[]rune("zahlbar bis"), 100}, {[]rune("fällig am"), 100}, {[]rune("fällig"), 90}, {[]rune("zahlungstermin"), 100},
	{[]rune("belastet am"), 100}, {[]rune("abgebucht am"), 100}, {[]rune("belastung"), 80}, {[]rune("abbuchung"), 80},
	{[]rune("lastschrift"), 80}, {[]rune("bezahlt am"), 100}, {[]rune("zahlungsdatum"), 100}, {[]rune("valuta"), 80},
	{[]rune("due date"), 100}, {[]rune("payment due"), 100}, {[]rune("date paid"), 100}, {[]rune("paid on"), 100}, {[]rune("charged on"), 100},
}

// startKeywords announce the day from which a contract or a policy is valid (C266), see Start.
var startKeywords = []keyword{
	{[]rune("gültig ab"), 100}, {[]rune("gültig vom"), 100}, {[]rune("valid from"), 100}, {[]rune("in kraft ab"), 100},
	{[]rune("vertragsbeginn"), 100}, {[]rune("versicherungsbeginn"), 100}, {[]rune("beginn"), 80}, {[]rune("ab"), 40},
}

// StartDays is how many days ahead a start date may lie: a policy for the next year comes in the autumn.
const StartDays = 400

// Start finds the day from which the document says it is valid. The window is the usual one, but reaches StartDays ahead.
func Start(text string, w Window) Result {
	w.FutureDays = max(w.FutureDays, StartDays)
	return certain(text, w, startKeywords, pick(candidates(text, w, 0, startKeywords)))
}

// Printed finds the dates printed on an invoice that say something about its payment: the date
// it is due or charged, and the invoice date.
func Printed(text string, w Window) (due, invoice Result) {
	return certain(text, w, dueKeywords, pick(candidates(text, w, 0, dueKeywords))), Generic(text, w, false)
}

// MaxKeywordDistance is how many runes before the date a keyword must end at most (§10.4).
const MaxKeywordDistance = 30

// Period end scores (§10.4).
const (
	PeriodEndStatement = 85
	PeriodEndOther     = 70
)

var months = map[string]int{
	"januar": 1, "jänner": 1, "jan": 1, "january": 1,
	"februar": 2, "feb": 2, "february": 2,
	"märz": 3, "maerz": 3, "mär": 3, "mrz": 3, "mar": 3, "march": 3,
	"april": 4, "apr": 4,
	"mai": 5, "may": 5,
	"juni": 6, "jun": 6, "june": 6,
	"juli": 7, "jul": 7, "july": 7,
	"august": 8, "aug": 8,
	"september": 9, "sept": 9, "sep": 9,
	"oktober": 10, "okt": 10, "october": 10, "oct": 10,
	"november": 11, "nov": 11,
	"dezember": 12, "dez": 12, "december": 12, "dec": 12,
}

var (
	// "3.11.2026", "03.11.26", and with a space after the dots only with the full year ("3. 11. 2026"),
	// because "1. 2. 30" may be a list (C122).
	numericRE = regexp.MustCompile(`\b(\d{1,2})\.(?:(\d{1,2})\.(\d{4}|\d{2})|\s?(\d{1,2})\.\s?(\d{4}))\b`)
	isoRE     = regexp.MustCompile(`\b(\d{4})-(\d{2})-(\d{2})\b`)
	monthRE   = regexp.MustCompile(`(?i)\b(\d{1,2})\.?\s+(` + monthAlternatives() + `)\.?\s+(\d{4})\b`)
	periodSep = map[string]bool{"bis": true, "to": true, "-": true, "–": true}
)

// Month is the number of a month by its German or English name, also shortened; 0 if it is none.
func Month(name string) int { return months[strings.ToLower(name)] }

func monthAlternatives() string {
	names := make([]string, 0, len(months))
	for m := range months {
		names = append(names, regexp.QuoteMeta(m))
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) }) // longest first
	return strings.Join(names, "|")
}

// Candidate is a date found in the text with its score (§10.4).
type Candidate struct {
	Date    Date
	Score   int    // weight − distance of the best keyword; 0 without keyword
	Keyword string // "" without keyword
	Start   int    // rune offset in the text
	End     int    // the rune after it
}

// Result of the generic extractor.
type Result struct {
	Date       Date
	Found      bool
	Ambiguous  bool        // several top-scored candidates with different dates → date_ambiguous
	Candidates []Candidate // in text order, inside the window
}

// Candidates finds all dates in the normalized text that lie inside the window, scored by the
// keyword rules of §10.4, in text order. statement selects the period-end score for statement
// templates.
func Candidates(text string, w Window, statement bool) []Candidate {
	score := PeriodEndOther
	if statement {
		score = PeriodEndStatement
	}
	return dropForeign(text, candidates(text, w, score, keywords))
}

func candidates(text string, w Window, periodScore int, keywords []keyword) []Candidate {
	runes := []rune(text)
	lower := []rune(lowerRunes(runes))
	// Byte offset → rune offset, for the regexp positions.
	byteToRune := make(map[int]int, len(text)+1)
	ri := 0
	for bi := range text {
		byteToRune[bi] = ri
		ri++
	}
	byteToRune[len(text)] = ri

	var cs []Candidate
	add := func(d Date, start, end int) {
		if !w.Contains(d) {
			return // outside the window or not a real date: discarded (§10.4)
		}
		c := Candidate{Date: d, Start: byteToRune[start], End: byteToRune[end]}
		c.Score, c.Keyword = bestKeyword(lower, c.Start, keywords)
		cs = append(cs, c)
	}
	for _, m := range numericRE.FindAllStringSubmatchIndex(text, -1) {
		if m[4] < 0 { // the form with spaces
			m = append(m[:4:4], m[8:12]...)
		}
		d, _ := strconv.Atoi(text[m[2]:m[3]])
		mo, _ := strconv.Atoi(text[m[4]:m[5]])
		y, _ := strconv.Atoi(text[m[6]:m[7]])
		if m[7]-m[6] == 2 {
			y = expandYear(y, w.Today.Y)
		}
		add(Date{y, mo, d}, m[0], m[1])
	}
	for _, m := range isoRE.FindAllStringSubmatchIndex(text, -1) {
		y, _ := strconv.Atoi(text[m[2]:m[3]])
		mo, _ := strconv.Atoi(text[m[4]:m[5]])
		d, _ := strconv.Atoi(text[m[6]:m[7]])
		add(Date{y, mo, d}, m[0], m[1])
	}
	for _, m := range monthRE.FindAllStringSubmatchIndex(text, -1) {
		d, _ := strconv.Atoi(text[m[2]:m[3]])
		mo := months[strings.ToLower(text[m[4]:m[5]])]
		y, _ := strconv.Atoi(text[m[6]:m[7]])
		add(Date{y, mo, d}, m[0], m[1])
	}
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].Start < cs[j].Start })

	// Periods: "(vom|from) D1 (bis|to|-) D2" → D2 gets the period-end score (§10.4).
	for i := 0; i+1 < len(cs); i++ {
		a, b := cs[i], cs[i+1]
		before := strings.TrimSpace(string(lower[max(0, a.Start-6):a.Start]))
		between := strings.TrimSpace(string(lower[a.End:b.Start]))
		if (strings.HasSuffix(before, "vom") || strings.HasSuffix(before, "from")) && periodSep[between] && periodScore > b.Score {
			cs[i+1].Score, cs[i+1].Keyword = periodScore, "period_end"
		}
	}
	return cs
}

// lowerRunes is the text in lower case, rune by rune, so that the positions stay.
func lowerRunes(runes []rune) string {
	lower := make([]rune, len(runes))
	for i, r := range runes {
		lower[i] = unicode.ToLower(r)
	}
	return string(lower)
}

// expandYear maps a two-digit year: yy ≤ current yy + 1 → 2000+yy, else 1900+yy (§10.4).
func expandYear(yy, currentYear int) int {
	if yy <= currentYear%100+1 {
		return 2000 + yy
	}
	return 1900 + yy
}

// bestKeyword returns the highest weight − distance of a keyword that ends at most 30 runes
// before start, and that keyword. Keywords must stand as whole words.
func bestKeyword(lower []rune, start int, keywords []keyword) (int, string) {
	best, word := 0, ""
	from := max(0, start-MaxKeywordDistance-20) // 20 = longest keyword
	for _, kw := range keywords {
		n := len(kw.word)
		for end := start; end >= from+n && end >= n; end-- {
			dist := start - end
			if dist > MaxKeywordDistance {
				break
			}
			if !equalRunes(lower[end-n:end], kw.word) || !boundary(lower, end-n-1) || !boundary(lower, end) {
				continue
			}
			if score := kw.weight - dist; score > best {
				best, word = score, string(kw.word)
			}
			break // the nearest occurrence of this keyword scores highest
		}
	}
	return best, word
}

func equalRunes(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// boundary reports whether position i is outside the text or not a letter.
func boundary(r []rune, i int) bool { return i < 0 || i >= len(r) || !unicode.IsLetter(r[i]) }

// Generic is the generic extractor (§10.4): only candidates with a keyword count; the top score
// wins; several top-scored candidates with different dates are ambiguous, and so is a date that the
// letterhead contradicts (C220) or that has a weaker keyword than one that was not read (C222).
func Generic(text string, w Window, statement bool) Result {
	res := pick(Candidates(text, w, statement))
	if res.Found && contradicted(text, res) {
		return unclear(res)
	}
	return certain(text, w, keywords, res)
}

// certain makes a date ambiguous if a stronger keyword stands in front of one that was not read (C222).
func certain(text string, w Window, keywords []keyword, res Result) Result {
	top := 0
	for _, c := range res.Candidates {
		top = max(top, c.Score)
	}
	if res.Found && unread(text, w, keywords, res.Date, top) {
		return unclear(res)
	}
	return res
}

func unclear(res Result) Result {
	res.Date, res.Found, res.Ambiguous = Date{}, false, true
	return res
}

func pick(cs []Candidate) Result {
	res := Result{Candidates: cs}
	top := 0
	for _, c := range res.Candidates {
		if c.Score > top {
			top = c.Score
		}
	}
	if top == 0 {
		return res // candidates without a keyword are never chosen
	}
	for _, c := range res.Candidates {
		if c.Score != top {
			continue
		}
		switch {
		case !res.Found:
			res.Date, res.Found = c.Date, true
		case c.Date != res.Date:
			res.Ambiguous = true
		}
	}
	if res.Ambiguous {
		res.Found = false
		res.Date = Date{}
	}
	return res
}
