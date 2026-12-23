package view

import (
	"testing"

	"github.com/phsc84/tidysafe/internal/wire"
)

// The box "Only month and year" is not shown where it would change nothing (§18.6.3, C145).
func TestMonthBox(t *testing.T) {
	for _, c := range []struct {
		name                         string
		noDay, ticked, proposed, box bool
	}{
		{"day in the name", false, false, false, true},
		{"no day in the name", true, false, false, false},
		{"ticked", true, true, false, true},
		{"ticked in the proposal", true, false, true, true},
	} {
		w := wire.Waiting{Values: wire.Values{MonthOnly: c.proposed}}
		s := WaitingState{Values: wire.Values{MonthOnly: c.ticked}, Preview: wire.Preview{NoDay: c.noDay}}
		box := false
		for _, b := range form(w, s) {
			if f, ok := b.(Form); ok {
				for _, field := range f.Fields {
					box = box || field.ID == "month_only"
				}
			}
		}
		if box != c.box {
			t.Errorf("%s: shown %v", c.name, box)
		}
	}
}
