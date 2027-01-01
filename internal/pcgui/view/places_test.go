package view

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/phsc84/tidysafe/internal/wire"
	"github.com/phsc84/tidysafe/internal/wire/testdata"
)

// marksOf are the frames of the page images, the lines below them, and the signs in the form.
func marksOf(p Page) (frames []Mark, legend []LegendRow, signs map[string]bool) {
	signs = map[string]bool{}
	Walkthrough(p.Blocks, func(b Block) {
		switch b := b.(type) {
		case Images:
			for _, f := range b.Frames {
				frames = append(frames, f.Mark)
			}
		case Legend:
			legend = b.Rows
		case Form:
			for _, f := range b.Fields {
				if f.Mark != NoMark {
					signs[f.ID] = f.Framed
				}
			}
		}
	})
	return frames, legend, signs
}

// load reads the page of an example both programs share.
func load[T any](t *testing.T, name string, page *T) {
	t.Helper()
	b, err := testdata.Files.ReadFile(name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var e wire.Envelope[T]
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatal(err)
	}
	*page = e.Page
}

func TestPlaces(t *testing.T) {
	var w wire.Waiting
	var p wire.Places
	load(t, "waiting", &w)
	load(t, "places", &p)
	state := func() WaitingState { return WaitingState{Values: w.Values, Preview: w.Preview, Places: &p} }
	check := func(what string, w wire.Waiting, s WaitingState, frames []Mark, signs map[string]bool, lines ...string) {
		t.Helper()
		f, l, g := marksOf(Waiting(w, wire.Shell{}, s))
		var got []string
		for _, r := range l {
			got = append(got, r.Name+": "+r.Text)
			if r.Framed != (len(frames) > 0 && slices.Contains(f, r.Mark)) {
				t.Errorf("%s: the sign of %q", what, r.Name)
			}
		}
		if !reflect.DeepEqual(f, frames) || !reflect.DeepEqual(g, signs) || !reflect.DeepEqual(got, lines) {
			t.Errorf("%s:\n%v %v %q, want\n%v %v %q", what, f, g, got, frames, signs, lines)
		}
	}
	all := []Mark{MarkSender, MarkAccount, MarkAccount, MarkDate}
	check("found", w, state(), all, map[string]bool{"account": true, "date": true, "sender": true}, "Sender: Page 1", "Account: Pages 1 and 2", "Date: Page 1")

	none := map[string]bool{"account": false, "date": false, "sender": false}
	s := state()
	s.Places = nil
	check("not answered yet", w, s, nil, none, "Sender: Looking for it…", "Account: Looking for it…", "Date: Looking for it…")
	s.PlacesFailed = true
	check("failed", w, s, nil, none, "Sender: Could not be looked for", "Account: Could not be looked for", "Date: Could not be looked for")

	s = state()
	s.Values.Date = "2026-11-04"
	check("another date", w, s, []Mark{MarkSender, MarkAccount, MarkAccount}, map[string]bool{"account": true, "date": false, "sender": true},
		"Sender: Page 1", "Account: Pages 1 and 2", "Date: Changed by you")
	s = state()
	s.Values.Sender, s.Values.Category = "", "steuern"
	check("sender removed", w, s, []Mark{MarkAccount, MarkAccount, MarkDate}, map[string]bool{"account": true, "date": true, "sender": false},
		"Sender: Changed by you", "Account: Pages 1 and 2", "Date: Page 1")

	other := w
	other.Account = nil
	check("no accounts in the settings", other, state(), []Mark{MarkSender, MarkDate}, map[string]bool{"date": true, "sender": true}, "Sender: Page 1", "Date: Page 1")
	other = w
	other.Values.Date = ""
	s = state()
	s.Places = &wire.Places{Account: p.Account, Date: wire.Found{Text: "Nothing proposed"}, Sender: p.Sender}
	check("a date the Mac did not propose", other, s, []Mark{MarkSender, MarkAccount, MarkAccount}, map[string]bool{"account": true, "date": false, "sender": true},
		"Sender: Page 1", "Account: Pages 1 and 2", "Date: Nothing proposed")
	s = state()
	s.Preview.Paid = true
	check("an invoice named by payment", w, s, all, map[string]bool{"account": true, "date": true, "sender": true}, "Sender: Page 1", "Account: Pages 1 and 2", "Paid on: Page 1")

	other = w
	other.Images.Pages = 0
	check("no page images", other, state(), nil, none)
	other = w
	other.CanFile = false
	if f, l, g := marksOf(Waiting(other, wire.Shell{}, state())); f != nil || l != nil || len(g) != 0 || HasPlaces(other) {
		t.Errorf("without a form: %v %v %v", f, l, g)
	}
	if f, l, _ := marksOf(Document(wire.Document{FileID: "a", Images: wire.Images{Pages: 2}}, wire.Shell{}, DocumentState{})); f != nil || l != nil {
		t.Errorf("the page of a document: %v %v", f, l)
	}
}
