package pipeline

import (
	"fmt"
	"strings"
	"testing"
)

// When the latest document does not tell the folder of the next one (§10.8, C213, C216). Each letter is the
// folder of a document, the latest first; a space begins an earlier date.
func TestOtherFolders(t *testing.T) {
	for docs, want := range map[string]string{
		"":          "",
		"A":         "",
		"A A B":     "", // moved once
		"A B B B":   "",
		"A B":       "",
		"AB":        "B", // one day, two folders
		"ABAC A":    "B C",
		"AAAB":      "B", // three on that day do not settle it
		"A B A":     "B", // to and fro
		"A B C":     "",  // moved twice
		"A B C A":   "B C",
		"A A B A":   "B",
		"A B a":     "B", // the same folder for the disk
		"A A A B A": "",  // settled again
		"A AB":      "",  // the other one is of an earlier day, on which this one was used, too
		"A AB A":    "",
		"A B AB":    "B",
	} {
		if got := strings.Join(otherFolders(placedOn(docs), ""), " "); got != want {
			t.Errorf("%q: %q, want %q", docs, got, want)
		}
	}
}

// placedOn reads such a description. The latest date is z, the one before it y.
func placedOn(docs string) (out []placed) {
	for i, day := range strings.Fields(docs) {
		for _, dir := range day {
			out = append(out, placed{date: string(rune('z' - i)), dir: string(dir)})
		}
	}
	return out
}

// An old document that comes late (C256): the folder of the documents next to it is as likely as the latest one.
// It lies between two dates ("yx" is after x and before y).
func TestFolderOfItsTime(t *testing.T) {
	for _, c := range []struct{ docs, date, want string }{
		{"A B", "z", ""}, {"A B", "zz", ""}, {"A B", "", ""},
		{"A B", "yy", "B"}, // between them
		{"A B", "y", "B"},
		{"A B", "a", "B"}, // before all
		{"A A B", "yy", ""},
		{"A A A B C", "ww", "B"}, {"A A A B C", "vv", "C"}, // settled for a new one
		{"A BC", "yy", "B C"},
		{"A B A", "xx", "B"}, // not clear anyway
		{"A a", "a", ""},
		{"", "a", ""},
	} {
		if got := strings.Join(otherFolders(placedOn(c.docs), c.date), " "); got != c.want {
			t.Errorf("%q, a document of %q: %q, want %q", c.docs, c.date, got, c.want)
		}
	}
	undated := append(placedOn("A"), placed{dir: "B"})
	if got := otherFolders(undated, "a"); got != nil {
		t.Errorf("one without a date: %v", got)
	}
	for lies, want := range map[string]string{"Strom/2020": "[]", "Strom/2020/März": "[]", "Alt/2020": "[Alt/{year}]"} { // where the neighbour really is
		docs := []placed{{"2026-01-01", "Strom/{year}", "Strom/2026"}, {"2020-03-01", "Strom/{year}", lies}}
		if got := fmt.Sprint(otherFolders(docs, "2020-04-01")); got != want {
			t.Errorf("a neighbour in %s: %s, want %s", lies, got, want)
		}
	}
}
