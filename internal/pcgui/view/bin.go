package view

import (
	"strconv"

	"github.com/phsc84/tidysafe/internal/wire"
)

// ActEmpty removes everything from the bin.
const ActEmpty = "empty"

// Bin is §18.6.7.
func Bin(d wire.Bin, sh wire.Shell, s ListState) Page {
	p := Page{Title: "Bin", Desc: "What you deleted or moved back to Downloads. After 30 days it is removed for good. Uploaded originals are in the Mac's Trash; empty that on the Mac."}
	if len(d.Rows) == 0 {
		p.Blocks = []Block{Text{ID: "none", Text: "The bin is empty.", Quiet: true}}
		return p
	}
	t := Table{ID: "bin", Name: "Bin", Fill: true, Selected: s.Selected["bin"], Columns: []Column{{ID: "time", Title: "Put here", Width: 112},
		{ID: "name", Title: "Original name", Fill: 3}, {ID: "why", Title: "Why", Width: 140}, {ID: "until", Title: "Kept until", Width: 90}}}
	for _, r := range d.Rows {
		to := Go(wire.Target{Page: wire.PageDocument, ID: r.FileID})
		t.Rows = append(t.Rows, Line{Key: BinKey(r), Open: &to, Cells: []Cell{{Text: r.Time, Quiet: true}, {Text: r.Name}, {Text: r.Why}, {Text: r.Until}}})
	}
	off := s.Running != "" || sh.Stopped != nil
	open := Button{ID: "bin_open", Text: "Open", Disabled: true}
	restore := Button{ID: "restore", Text: "Restore", Disabled: true, Tip: "The document waits for you again", Act: Act{Name: ActRestore}}
	if l := s.selected("bin", t.Rows); l != nil {
		open.Disabled, open.Act = false, *l.Open
		r := BinSelected(d, l.Key)
		restore.Disabled = off || !r.CanRestore
		restore.Act.Arg = l.Key
	}
	empty := Button{ID: "empty", Text: "Empty bin…", Act: Act{Name: ActEmpty}, Disabled: off || !d.CanEmpty, Tip: "Removes every document in the bin for good"}
	if s.Running == ActEmpty {
		empty.Text = "Emptying…"
	}
	p.Blocks = append(p.Blocks, t, Row{ID: "bin_do", Items: []Button{restore, open}, Right: []Button{empty}})
	p.Blocks = append(p.Blocks, pager("bin_page", d.At, plural(d.At.Total, "document", "documents"))...)
	return p
}

// BinKey names a row.
func BinKey(r wire.BinRow) string { return strconv.FormatInt(r.Key, 10) }

// BinSelected is the row with the key, or nil.
func BinSelected(d wire.Bin, key string) *wire.BinRow {
	for i := range d.Rows {
		if BinKey(d.Rows[i]) == key {
			return &d.Rows[i]
		}
	}
	return nil
}
