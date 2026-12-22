package llm

import (
	"math"
	"testing"
)

func TestMarginPM(t *testing.T) {
	ids := []string{"rechnung", "reise", "versicherung", "unknown"}
	tok := func(text string, top ...any) Token {
		out := Token{Text: text}
		for i := 0; i < len(top); i += 2 {
			out.Top = append(out.Top, TokenProb{top[i].(string), math.Log(top[i+1].(float64))})
		}
		return out
	}
	sure := func(text string) Token { return tok(text, text, 1.0) }
	for _, c := range []struct {
		name   string
		tokens []Token
		want   int
		ok     bool
	}{
		{"decided at the first piece", []Token{sure(`{"category": "`), tok("re", "re", 0.6, "vers", 0.2, "x", 0.2), sure(`chnung`), sure(`","issuer":""}`)}, 500, true}, // x is no category
		{"decided at the second piece", []Token{sure(`{"category":"`), sure("re"), tok("chnung", "chnung", 0.7, "ise", 0.3), sure(`"}`)}, 400, true},
		{"two places", []Token{sure(`{"category":"`), tok("re", "re", 0.8, "versicherung", 0.2), tok("chnung", "chnung", 0.5, "ise", 0.5), sure(`"`)}, 0, true},
		{"the quote belongs to the piece", []Token{sure(`{"category":`), tok(` "re`, ` "re`, 0.9, ` "un`, 0.1), sure(`chnung"`)}, 800, true},
		{"no probabilities", []Token{{Text: `{"category":"rechnung"}`}}, 0, false},
		{"no category", []Token{sure(`{"issuer":"x"}`)}, 0, false},
		{"cut off", []Token{sure(`{"category":"`), sure("re")}, 0, false},
	} {
		if got, ok := marginPM(c.tokens, "rechnung", ids); got != c.want || ok != c.ok {
			t.Errorf("%s: %d %v, want %d %v", c.name, got, ok, c.want, c.ok)
		}
	}
}
