package view

import (
	"testing"

	"github.com/phsc84/tidysafe/internal/wire"
)

// The card "New since your last visit" says the time once and nothing of the journal (§18.6.1, C229).
func TestNewCard(t *testing.T) {
	for _, c := range []struct {
		name, since string
		changes     int
		text        string
		seen        bool
	}{
		{"nothing new", "2026-12-31 12:10", 0, "Nothing new.", false},
		{"never seen", "", 0, "Nothing has happened yet.", false},
		{"a change", "2026-12-31 12:10", 1, "", true},
	} {
		card := newCard(wire.Dashboard{Since: c.since, From: 9894, To: 9895, Hash: "e4be1b7f00", Changes: c.changes}, ListState{})
		text, seen := "", false
		for _, b := range card.Blocks {
			if v, ok := b.(Text); ok {
				text += v.Text
			}
		}
		for _, b := range ButtonsOf(card.Blocks) {
			if b.ID == "seen" {
				seen = b.Act.Arg == "9895"
			} else if b.Label {
				text += b.Text
			}
		}
		if text != c.text || seen != c.seen {
			t.Errorf("%s: text %q, Mark as seen %v", c.name, text, seen)
		}
	}
}
