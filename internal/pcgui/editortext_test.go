package pcgui

import (
	"strings"
	"testing"
)

func TestEditorText(t *testing.T) {
	// field is what a control returns for the text: \r\n everywhere.
	field := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	for _, orig := range []string{"", "a", "a\n", "a\nb", "a\r\nb\r\n", "a\r\nb\nc\r\n", "\ufeffa\nÄpfel 😀\n", "a\rb", "\n\n"} {
		e := newEditorText(orig)
		if got := e.back(field(e.shown())); got != orig {
			t.Errorf("unchanged %q came back as %q", orig, got)
		}
	}
	for _, c := range []struct{ orig, edited, want string }{
		{"a\nb\n", "a\nc\n", "a\nc\n"},
		{"a\nb\n", "a\nc", "a\nc\n"}, // the last line end stays
		{"a\nb", "a\nc", "a\nc"},     // as does a missing one
		{"a\r\nb\r\n", "x\nb", "x\r\nb\r\n"},
		{"\ufeffa\n", "b\n", "b\n"}, // no BOM
		{"a\n", "", ""},
	} {
		if got := newEditorText(c.orig).back(field(c.edited)); got != c.want {
			t.Errorf("%q edited to %q: %q, want %q", c.orig, c.edited, got, c.want)
		}
	}
}

func TestEditorPositions(t *testing.T) {
	const text = "äb\n😀c\n\nlast"
	for line, want := range map[int][2]int{1: {0, 2}, 2: {3, 6}, 3: {7, 7}, 4: {8, 12}, 9: {12, 12}} {
		if from, to := lineRange(text, line); from != want[0] || to != want[1] {
			t.Errorf("line %d: %d–%d, want %v", line, from, to, want)
		}
	}
	for pos, want := range map[int][2]int{0: {1, 1}, 2: {1, 3}, 3: {2, 1}, 7: {3, 1}, 12: {4, 5}, 99: {4, 5}} {
		if l, c := lineColumn(text, pos); l != want[0] || c != want[1] {
			t.Errorf("position %d: line %d, column %d, want %v", pos, l, c, want)
		}
	}
	for _, c := range []struct {
		what string
		from int
		back bool
		want int
	}{{"C", 0, false, 5}, {"last", 9, false, 8}, {"ÄB", 5, false, 0}, {"a", 0, true, 9}, {"c", 5, true, 5}, {"x", 0, false, -1}, {"", 0, false, -1}, {"a longer text than the whole", 0, false, -1}} {
		if at, _ := find(text, c.what, c.from, c.back); at != c.want {
			t.Errorf("find %q from %d (back %v): %d, want %d", c.what, c.from, c.back, at, c.want)
		}
	}
	if got := indent("a\r\n\r\n  b"); got != "  a\n\n    b" {
		t.Errorf("indent: %q", got)
	}
}

func TestUnits(t *testing.T) {
	const text = "a😀b\nc"
	if units(text) != 6 || unitsOf(text, 1, 4) != "😀b" || unitsOf(text, 5, 99) != "c" || unitsOf(text, 9, 99) != "" {
		t.Errorf("%d %q %q", units(text), unitsOf(text, 1, 4), unitsOf(text, 5, 99))
	}
}
