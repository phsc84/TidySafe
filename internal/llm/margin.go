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
	key := strings.Index(content, `"category"`)
	if key < 0 {
		return 0, false
	}
	rest := content[key+len(`"category"`):]
	quote := strings.Index(rest, `"`)
	if quote < 0 || strings.Trim(rest[:quote], " \t\r\n:") != "" || !strings.HasPrefix(rest[quote+1:], category+`"`) {
		return 0, false
	}
	start := key + len(`"category"`) + quote + 1 // of the value
	end := start + len(category) + 1             // with the closing quote

	// can: the text from the start of the value may become this category.
	can := func(text, id string) bool {
		if len(text) > len(id) {
			return strings.HasPrefix(text, id+`"`)
		}
		return strings.HasPrefix(id, text)
	}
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
		var valid, chosen float64
		others := map[string]float64{}
		for _, alt := range t.Top {
			piece, fits := strings.CutPrefix(alt.Text, lead)
			if !fits || piece == "" {
				continue
			}
			p, any := math.Exp(alt.LogProb), false
			for _, id := range ids {
				if !can(before+piece, id) {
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
			if can(before+piece, category) {
				chosen += p
				for id := range others { // undecided between them so far
					if can(before+piece, id) {
						others[id] -= p
					}
				}
			}
		}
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
