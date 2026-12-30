package pipeline

import (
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
		var in []placed
		for i, day := range strings.Fields(docs) {
			for _, dir := range day {
				in = append(in, placed{string(rune('z' - i)), string(dir)})
			}
		}
		if got := strings.Join(otherFolders(in), " "); got != want {
			t.Errorf("%q: %q, want %q", docs, got, want)
		}
	}
}
