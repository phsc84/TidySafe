package view

import "github.com/phsc84/tidysafe/internal/wire"

// Mark is the color that belongs to a value of the proposal: on the page images, in the lines below them and beside the
// field (§18.6.3, C245).
type Mark int

// The values with a mark.
const (
	NoMark Mark = iota
	MarkAccount
	MarkDate
	MarkSender
)

// Frame is a marked part of a page image, in ten-thousandths of its width and height.
type Frame struct {
	Mark Mark
	wire.Spot
}

// Legend explains the marks, a line for each.
type Legend struct {
	ID   string
	Rows []LegendRow
}

// LegendRow is the line of a mark. Framed: there is a frame, so the sign is shown.
type LegendRow struct {
	Mark       Mark
	Name, Text string
	Framed     bool
}

func (Legend) block() {}

// found are the lines of the legend with their frames.
type found struct {
	LegendRow
	at []wire.Spot
}

// HasPlaces reports whether the Mac can say where the values of this proposal stand on the page images.
func HasPlaces(w wire.Waiting) bool { return w.Images.Pages > 0 && (w.CanFile || w.CanTry) }

// foundValues says what is framed. The places belong to the proposal: a value the user has changed has none.
func foundValues(w wire.Waiting, s WaitingState) []found {
	if !HasPlaces(w) {
		return nil
	}
	var p wire.Places
	if s.Places != nil {
		p = *s.Places
	}
	value := func(m Mark, name string, f wire.Found, proposed, now string) found {
		out := found{LegendRow: LegendRow{Mark: m, Name: name, Text: f.Text}, at: f.At}
		switch {
		case proposed != "" && now != proposed:
			out.Text, out.at = "Changed by you", nil
		case s.PlacesFailed:
			out.Text, out.at = "Could not be looked for", nil
		case s.Places == nil:
			out.Text = "Looking for it…"
		}
		out.Framed = len(out.at) > 0
		return out
	}
	date := "Date"
	if s.Preview.Paid {
		date = paidOn
	}
	out := []found{value(MarkSender, "Sender", p.Sender, w.Values.Sender, s.Values.Sender)} // in the order of the form
	if w.Account != nil {
		out = append(out, value(MarkAccount, "Account", p.Account, "", ""))
	}
	return append(out, value(MarkDate, date, p.Date, w.Values.Date, s.Values.Date))
}

// marked adds to the card of the page images what is framed, and the lines that explain it.
func marked(c Card, values []found) Card {
	if len(values) == 0 {
		return c
	}
	l := Legend{ID: "legend"}
	im, ok := c.Blocks[0].(Images)
	for _, v := range values {
		l.Rows = append(l.Rows, v.LegendRow)
		for _, s := range v.at {
			im.Frames = append(im.Frames, Frame{Mark: v.Mark, Spot: s})
		}
	}
	if ok {
		c.Blocks = append([]Block{im, l}, c.Blocks[1:]...)
	}
	return c
}

// markFields gives the fields of the form the signs of their frames.
func markFields(f Form, values []found) Form {
	for _, v := range values {
		for i := range f.Fields {
			if f.Fields[i].Mark == v.Mark {
				f.Fields[i].Framed = v.Framed
			}
		}
	}
	return f
}
