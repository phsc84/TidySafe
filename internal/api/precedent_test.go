package api

import (
	"slices"
	"testing"

	"github.com/phsc84/tidysafe/internal/decide"
)

// The folders of other similar documents are offered for the date of this one (§10.9, C125).
func TestSimilarFolders(t *testing.T) {
	pr := &decide.Proposal{Date: "2026-04-15", Dirs: []string{"Wohnen/{year}/{month}", "Ferienhaus"}}
	if got := similarFolders(pr); !slices.Equal(got, []string{"Wohnen/2026/04", "Ferienhaus"}) {
		t.Errorf("%v", got)
	}
	pr.Date = ""
	if got := similarFolders(pr); !slices.Equal(got, []string{"Wohnen/‹year›/‹month›", "Ferienhaus"}) {
		t.Errorf("without a date: %v", got)
	}
}
