package llm

import (
	"math"
	"strings"
)

// Measured confidence (§10.2, C126). What the model says about its own confidence is worthless (C56),
// but the server can say how probable each of its words was.

// Token is one piece of the answer with the pieces the model considered at this place.
type Token struct {
	Text string
	Top  []TokenProb
}

// TokenProb is a piece of text with the logarithm of its probability.
type TokenProb struct {
	Text    string
	LogProb float64
}

// marginPM is the distance in probability between the category in the answer and the next best one, in
// per mille; ok is false if the tokens do not show it. Models cut words differently ("re"+"chnung"),
// so at each place the pieces are sorted by the categories they can still become.
func marginPM(tokens []Token, category string, ids []string) (pm int, ok bool) {
	var answer strings.Builder
	for _, t := range tokens {
		answer.WriteString(t.Text)
	}
	content := answer.String()
	start, ok := categoryValue(content, category)
	if !ok {
		return 0, false
	}
	end := start + len(category) + 1 // with the closing quote

	path, at := 1.0, 0
	second := map[string]float64{}
	for _, t := range tokens {
		from, to := at, at+len(t.Text)
		at = to
		if to <= start || from >= end {
			continue
		}
		before := content[start:max(start, from)]
		lead := content[from:max(start, from)] // of the piece, in front of the value
		valid, chosen, others := weigh(t.Top, before, lead, category, ids)
		if valid == 0 || chosen == 0 {
			return 0, false
		}
		for id, p := range others {
			second[id] += path * max(p, 0) / valid
		}
		path *= chosen / valid
	}
	best := 0.0
	for _, p := range second {
		best = max(best, p)
	}
	if at < end {
		return 0, false
	}
	return int(math.Round(1000 * (path - best))), true
}

// categoryValue finds where the value of "category" starts in the answer; ok is false if it is not
// category.
func categoryValue(content, category string) (start int, ok bool) {
	const name = `"category"`
	key := strings.Index(content, name)
	if key < 0 {
		return 0, false
	}
	rest := content[key+len(name):]
	quote := strings.Index(rest, `"`)
	if quote < 0 || strings.Trim(rest[:quote], " \t\r\n:") != "" || !strings.HasPrefix(rest[quote+1:], category+`"`) {
		return 0, false
	}
	return key + len(name) + quote + 1, true
}

// weigh sums the probabilities of the pieces the model could have written at one place, after the
// text before of the value: valid of all that can still become a category, chosen of those that can
// become category, others by the other categories, without what fits category, too.
func weigh(top []TokenProb, before, lead, category string, ids []string) (valid, chosen float64, others map[string]float64) {
	others = map[string]float64{}
	for _, alt := range top {
		piece, fits := strings.CutPrefix(alt.Text, lead)
		if !fits || piece == "" {
			continue
		}
		p, any := math.Exp(alt.LogProb), false
		for _, id := range ids {
			if !canBecome(before+piece, id) {
				continue
			}
			any = true
			if id != category {
				others[id] += p
			}
		}
		if !any {
			continue
		}
		valid += p
		if canBecome(before+piece, category) {
			chosen += p
			for id := range others { // undecided between them so far
				if canBecome(before+piece, id) {
					others[id] -= p
				}
			}
		}
	}
	return valid, chosen, others
}

// canBecome reports whether text, from the start of the value on, may still become the category id.
func canBecome(text, id string) bool {
	if len(text) > len(id) {
		return strings.HasPrefix(text, id+`"`)
	}
	return strings.HasPrefix(id, text)
}
