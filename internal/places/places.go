// Package places finds the values of a proposal among the words on the page images of a document (SPEC-gui §18.6.3,
// C245). It only says where a value is printed; it decides nothing.
package places

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/grounding"
)

// Most places that are given for one value: a statement can print its date on every line.
const Most = 50

// Spot is a part of a page, in the units of extract.Word.
type Spot struct {
	Page                     int // from 1
	Left, Top, Right, Bottom int
}

// IBANs finds every place of these IBANs.
func IBANs(pages [][]extract.Word, ibans []string) []Spot {
	var out []Spot
	for n, words := range pages {
		t := join(words, strings.ToUpper)
		for _, p := range extract.IBANPlaces(t.text) {
			for _, iban := range ibans {
				if p.IBAN == iban {
					out = append(out, t.spots(n+1, p.Start, p.End)...)
				}
			}
		}
	}
	return atMost(out)
}

// Date finds the places of a date. With byKeyword only those where the generic extractor would take it from: behind the
// strongest keyword (§10.4); without a keyword in front of any, all of them.
func Date(pages [][]extract.Word, date dates.Date, w dates.Window, byKeyword bool) []Spot {
	type place struct {
		page, start, end, score int
	}
	var found []place
	texts := make([]joined, len(pages))
	best := 0
	for n, words := range pages {
		t := join(words, func(s string) string { return s })
		texts[n] = t
		var bytes []int // where each rune begins
		for _, c := range dates.Candidates(t.text, w, false) {
			if c.Date != date {
				continue
			}
			if bytes == nil {
				for i := range t.text {
					bytes = append(bytes, i)
				}
				bytes = append(bytes, len(t.text))
			}
			found = append(found, place{n, bytes[c.Start], bytes[c.End], c.Score})
			best = max(best, c.Score)
		}
	}
	var out []Spot
	for _, p := range found {
		if !byKeyword || p.score == best {
			out = append(out, texts[p.page].spots(p.page+1, p.start, p.end)...)
		}
	}
	return atMost(out)
}

// Sender finds the first place of the first of these phrases that stands there as whole words, in any case.
func Sender(pages [][]extract.Word, phrases ...string) []Spot {
	for _, phrase := range phrases {
		phrase = grounding.Fold(strings.Join(strings.Fields(phrase), " "))
		if phrase == "" {
			continue
		}
		for n, words := range pages {
			t := join(words, grounding.Fold)
			if i := grounding.Index(t.text, phrase); i >= 0 {
				return atMost(t.spots(n+1, i, i+len(phrase)))
			}
		}
	}
	return nil
}

func atMost(s []Spot) []Spot { return s[:min(len(s), Most)] }

// joined is the text of a page, and which bytes of it belong to which word.
type joined struct {
	text  string
	words []extract.Word
	ends  []int // of the words in text
}

// join puts the words of a page together as §9.4 does: a space between two words, none where a word is hyphenated at the
// end of a line. change is applied to each word.
func join(words []extract.Word, change func(string) string) joined {
	var b strings.Builder
	t := joined{words: words, ends: make([]int, len(words))}
	for i, w := range words {
		text := change(w.Text)
		if i+1 < len(words) && hyphenated(w, words[i+1]) {
			b.WriteString(strings.TrimSuffix(text, "-"))
			t.ends[i] = b.Len()
			continue
		}
		b.WriteString(text)
		t.ends[i] = b.Len()
		if i+1 < len(words) {
			b.WriteByte(' ')
		}
	}
	t.text = b.String()
	return t
}

// hyphenated: w goes on in the next word, at the beginning of a line below it.
func hyphenated(w, next extract.Word) bool {
	part, ok := strings.CutSuffix(w.Text, "-")
	last, _ := utf8.DecodeLastRuneInString(part)
	first, _ := utf8.DecodeRuneInString(next.Text)
	return ok && unicode.IsLetter(last) && unicode.IsLower(first) && next.Top >= (w.Top+w.Bottom)/2 && next.Left < w.Right
}

// spots are the parts of the page that the words from byte start to end take, one for each line.
func (t joined) spots(page, start, end int) []Spot {
	var out []Spot
	from := 0
	for i, w := range t.words {
		if from < end && t.ends[i] > start {
			if n := len(out) - 1; n >= 0 && sameLine(out[n], w) {
				s := &out[n]
				s.Top, s.Right, s.Bottom = min(s.Top, w.Top), max(s.Right, w.Right), max(s.Bottom, w.Bottom)
			} else {
				out = append(out, Spot{Page: page, Left: w.Left, Top: w.Top, Right: w.Right, Bottom: w.Bottom})
			}
		}
		from = t.ends[i]
	}
	return out
}

// sameLine: w goes on to the right of s, and its middle is as high as s.
func sameLine(s Spot, w extract.Word) bool {
	middle := (w.Top + w.Bottom) / 2
	return w.Left >= s.Left && middle >= s.Top && middle <= s.Bottom
}
