package pcgui

import (
	"strings"
	"unicode"
	"unicode/utf16"
)

// The text of the editor (§20.3.1): the field has its own line ends; what the user did not change comes
// back byte for byte. Positions are UTF-16 units with one unit per line end, as the rich edit counts.

// editorText is a text as it came from the Mac. held is what the control made of it, with \n: it takes
// some characters, e.g. U+2028, for line ends.
type editorText struct{ orig, held string }

func newEditorText(orig string) editorText {
	t := editorText{orig: orig}
	t.held = t.shown()
	return t
}

var lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// shown is the text with \n as line end and without a BOM.
func (t editorText) shown() string { return lineEnds.Replace(strings.TrimPrefix(t.orig, "\ufeff")) }

// back is the text for the Mac: field is what the control holds.
func (t editorText) back(field string) string {
	field = lineEnds.Replace(field)
	shown := t.shown()
	if field == t.held {
		return t.orig
	}
	if strings.HasSuffix(shown, "\n") && field != "" && !strings.HasSuffix(field, "\n") {
		field += "\n"
	}
	if crlf := strings.Count(t.orig, "\r\n"); crlf > 0 && crlf*2 >= strings.Count(shown, "\n") {
		field = strings.ReplaceAll(field, "\n", "\r\n")
	}
	return field
}

// lineRange returns where line (from 1) of a text with \n begins and ends.
func lineRange(text string, line int) (from, to int) {
	for n, l := range strings.Split(text, "\n") {
		size := len(utf16.Encode([]rune(l)))
		if n+1 >= line {
			return from, from + size
		}
		from += size + 1
	}
	return from - 1, from - 1 // behind the end: the last line
}

// lineColumn returns the line and column (from 1) of a position.
func lineColumn(text string, pos int) (line, col int) {
	line, col = 1, 1
	for _, u := range utf16.Encode([]rune(text)) {
		if pos--; pos < 0 {
			break
		}
		if col++; u == '\n' {
			line, col = line+1, 1
		}
	}
	return line, col
}

// find returns the next place of what behind from (or before it), without regard to case; it goes on at
// the other end. -1: nowhere.
func find(text, what string, from int, back bool) (at, size int) {
	fold := func(s string) []uint16 {
		r := []rune(s)
		for i := range r {
			if l := unicode.ToLower(r[i]); utf16.RuneLen(l) == utf16.RuneLen(r[i]) {
				r[i] = l
			}
		}
		return utf16.Encode(r)
	}
	t, w := fold(text), fold(what)
	n := len(t) - len(w) + 1
	if len(w) == 0 || n <= 0 {
		return -1, 0
	}
	step := 1
	if back {
		step = n - 1
	}
	i := min(max(from, 0), n)
	if back {
		i += n - 1
	}
	for range n {
		i %= n
		if string(utf16.Decode(t[i:i+len(w)])) == string(utf16.Decode(w)) {
			return i, len(w)
		}
		i += step
	}
	return -1, 0
}

// indent puts two spaces in front of every line that has something; the text is the selection.
func indent(text string) string {
	lines := strings.Split(lineEnds.Replace(text), "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = "  " + l
		}
	}
	return strings.Join(lines, "\n")
}

// units is the length of a text as the rich edit counts it.
func units(text string) int { return len(utf16.Encode([]rune(text))) }

// unitsOf cuts a part out of a text.
func unitsOf(text string, from, to int) string {
	u := utf16.Encode([]rune(text))
	return string(utf16.Decode(u[min(from, len(u)):min(to, len(u))]))
}
