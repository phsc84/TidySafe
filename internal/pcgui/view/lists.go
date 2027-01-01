package view

import (
	"fmt"
	"slices"

	"github.com/phsc84/tidysafe/internal/wire"
)

// Actions of the Dashboard and the lists.
const (
	ActSeen    = "seen"    // Arg: the seq
	ActLook    = "look"    // the Mac looks into the upload folder now (C236)
	ActApprove = "approve" // the checked documents
	ActClear   = "clear"   // the filters
	ActCSV     = "csv"
)

// ListState is what the user has chosen in the tables of a page.
type ListState struct {
	Looking  bool              // the Dashboard waits for an upload (C236)
	Selected map[string]string // table → key
	Checked  map[string]bool   // review ID
	Running  string            // the action that runs
}

func (s ListState) selected(table string, rows []Line) *Line { return find(rows, s.Selected[table]) }

const dashboardDesc = "What needs you, and what is new."

// Dashboard is §18.6.1.
func Dashboard(d wire.Dashboard, sh wire.Shell, s ListState) Page {
	p := Page{Title: "Dashboard", Desc: dashboardDesc}
	if len(d.Attention) > 0 {
		c := Card{ID: "attention", Title: "Needs your attention"}
		for i, a := range d.Attention {
			f := Fact{Name: map[string]string{"critical": "Critical", "warning": "Warning", "info": "Info"}[a.Severity], Text: a.Text, Tone: wire.Tone(a.Severity)}
			if a.Since != "" {
				f.Text += " — since " + a.Since
			}
			if a.To != nil && a.To.Valid() {
				f.Buttons = []Button{{ID: fmt.Sprintf("attention_%d", i), Text: "Open", Link: true, Act: Go(*a.To)}}
			}
			c.Blocks = append(c.Blocks, Facts{ID: fmt.Sprintf("attention_%d", i), Rows: []Fact{f}})
		}
		p.Blocks = append(p.Blocks, c)
	}
	p.Blocks = append(p.Blocks, waitingCard(d, sh, s), newCard(d, s))
	return p
}

func waitingCard(d wire.Dashboard, sh wire.Shell, s ListState) Card {
	c := Card{ID: "waiting", Title: "Waiting for you", Count: d.WaitingAt.Total}
	if len(d.Waiting) == 0 {
		c.Blocks = []Block{Text{ID: "waiting_none", Text: "Nothing is waiting for you.", Quiet: true}, lookRow(s)}
		return c
	}
	t := Table{ID: "waiting", Name: "Waiting for you", Checks: d.Bulk, Max: 12, Selected: s.Selected["waiting"], Columns: []Column{
		{ID: "name", Title: "Original name", Fill: 3}, {ID: "reason", Title: "To check", Width: 120}, {ID: "folder", Title: "Folder", Fill: 3},
		{ID: "file", Title: "File name", Fill: 4}, {ID: "open", Title: "Please add", Width: 92}, {ID: "age", Title: "Age", Width: 56}}}
	can, checked := 0, 0
	for _, w := range d.Waiting {
		to := Go(wire.Target{Page: wire.PageWaiting, ID: w.ID})
		add := join(w.Open)
		l := Line{Key: w.ID, Open: &to, Place: &w.Place, Checkable: w.Selectable && sh.Stopped == nil, Cells: []Cell{
			{Text: w.Name}, {Text: w.Reason, Tip: w.Why}, {Text: w.Place.Folder, Tone: open(w.Place.Folder)},
			{Text: w.Place.File, Tone: open(w.Place.File)}, {Text: add}, {Text: w.Age, Quiet: true}}}
		if w.Selectable {
			can++
			if l.Checked = s.Checked[w.ID] && l.Checkable; l.Checked {
				checked++
			}
		}
		t.Rows = append(t.Rows, l)
	}
	var first []Button
	if d.Bulk {
		if can == 0 {
			c.Blocks = append(c.Blocks, Text{ID: "waiting_why", Quiet: true,
				Text: "Nothing can be approved from the list: every document here still lacks something. Open it to add that."})
		}
		b := Button{ID: "approve", Text: "Approve selected", Tip: "Files the selected documents exactly as proposed", Act: Act{Name: ActApprove},
			Primary: checked > 0, Disabled: checked == 0 || s.Running != ""}
		if checked > 0 {
			b.Text = fmt.Sprintf("Approve %d selected", checked)
		}
		if s.Running == ActApprove {
			b.Text = "Filing…"
		}
		first = []Button{b}
	}
	c.Blocks = append(c.Blocks, t, rowButtons("waiting", s.selected("waiting", t.Rows), first...))
	c.Blocks = append(c.Blocks, pager("waiting_page", d.WaitingAt, "")...)
	c.Blocks = append(c.Blocks, lookRow(s))
	return c
}

// lookRow is for a user who waits for an upload (C236).
func lookRow(s ListState) Row {
	b := Button{ID: "look", Text: "Check for uploads", Tip: "The Mac looks into the upload folder of iCloud Drive now", Act: Act{Name: ActLook}, Disabled: s.Running != "" || s.Looking}
	if s.Looking {
		b.Text = "Checking…"
	}
	return Row{ID: "look", Items: []Button{b}}
}

func newCard(d wire.Dashboard, s ListState) Card {
	c := Card{ID: "new", Title: "New since your last visit", Count: d.NewAt.Total}
	if d.Since != "" {
		c.Quiet = "— " + d.Since
	}
	if len(d.New) > 0 {
		t := Table{ID: "new", Name: "New since your last visit", Max: 12, Selected: s.Selected["new"], Columns: []Column{
			{ID: "time", Title: "Time", Width: 112}, {ID: "name", Title: "Original name", Fill: 3}, {ID: "result", Title: "Result", Width: 116},
			{ID: "sender", Title: "Sender", Fill: 2}, {ID: "folder", Title: "Folder", Fill: 3}, {ID: "file", Title: "File name", Fill: 4}}}
		for _, r := range d.New {
			t.Rows = append(t.Rows, documentLine(r, func(p wire.Place) []Cell {
				return []Cell{{Text: r.Time, Quiet: true}, {Text: r.Name}, {Text: r.Result, Strong: r.Waiting}, {Text: Dash(r.Sender)},
					{Text: Dash(p.Folder), Tone: open(p.Folder)}, {Text: Dash(p.File), Tone: open(p.File)}}
			}))
		}
		c.Blocks = append(c.Blocks, t, rowButtons("new", s.selected("new", t.Rows)))
	}
	nothing := len(d.New) == 0 && d.Changes == 0 && d.FoundInArchive == 0
	if nothing {
		text := "Nothing has happened yet."
		if d.Since != "" {
			text = "Nothing new."
		}
		c.Blocks = append(c.Blocks, Text{ID: "new_none", Text: text, Quiet: true})
	}
	var more Row
	more.ID = "new_more"
	if d.Changes > 0 {
		more.Items = append(more.Items, Button{ID: "new_changes", Text: plural(d.Changes, "change", "changes") + " in the Log", Link: true,
			Act: Go(wire.Target{Page: wire.PageLog, With: map[string]string{"category": ""}})}) // without the filters of an earlier visit
	}
	if d.FoundInArchive > 0 {
		more.Items = append(more.Items, Button{ID: "new_found", Text: plural(d.FoundInArchive, "file", "files") + " found in the archive", Link: true,
			Act: Go(wire.Target{Page: wire.PageTechnical, With: map[string]string{"event": "archive_added"}})})
	}
	if len(more.Items) > 0 {
		c.Blocks = append(c.Blocks, more)
	}
	c.Blocks = append(c.Blocks, pager("new_page", d.NewAt, "")...)
	if !nothing {
		c.Blocks = append(c.Blocks, Row{ID: "seen", Items: []Button{{ID: "seen", Text: "Mark as seen", Tip: "What arrives after you opened this page stays new",
			Primary: d.WaitingAt.Total == 0, Act: Act{Name: ActSeen, Arg: fmt.Sprint(d.To)}, Disabled: s.Running != ""}}})
	}
	return c
}

// documentLine is a document in a list.
func documentLine(r wire.DocumentRow, cells func(wire.Place) []Cell) Line {
	l := Line{Key: r.FileID, Place: r.Place}
	if r.To.Valid() {
		a := Go(r.To)
		l.Open = &a
	}
	var p wire.Place
	if r.Place != nil {
		p = *r.Place
	}
	l.Cells = cells(p)
	return l
}

func join(list []string) string {
	out := ""
	for i, s := range list {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}

// DateFilters are the first two filters of every list.
func dateFilters(f wire.ListFilter) []Field {
	return []Field{{ID: "from", Label: "From", Kind: Date, Value: f.From, Cue: "YYYY-MM-DD", Width: 136, Max: 10},
		{ID: "to", Label: "To", Kind: Date, Value: f.To, Cue: "YYYY-MM-DD", Width: 136, Max: 10}}
}

func filters(lines [][]Field, set bool) Filters {
	f := Filters{ID: "filters", Lines: lines}
	if set {
		f.Clear = &Button{ID: "clear", Text: "Clear", Link: true, Act: Act{Name: ActClear}}
	}
	return f
}

// FilterSet reports whether a filter other than order and page is set.
func FilterSet(f wire.ListFilter) bool {
	f.Sort, f.Desc = "", false
	return f != wire.ListFilter{}
}

// Documents is §18.6.2. f are the filters as the user has them now.
func Documents(d wire.Documents, f wire.ListFilter, s ListState) Page {
	p := Page{Title: "Documents", Desc: "Every document that came in through the inbox or was found in the archive."}
	p.Blocks = append(p.Blocks, filters([][]Field{
		append(dateFilters(f), Field{ID: "result", Label: "Result", Kind: Choice, Value: f.Result, Options: d.Results, Weight: 1},
			Field{ID: "method", Label: "Decided by", Kind: Choice, Value: f.Method, Options: d.Methods, Weight: 1}),
		{{ID: "category", Label: "Category", Kind: Choice, Value: f.Category, Options: d.Categories, Weight: 2},
			{ID: "q", Label: "Text", Value: f.Q, Cue: "Name, sender, folder or file ID", Weight: 3, Max: 100, Tip: "Press / to go here"}},
	}, FilterSet(f)))
	if d.Problem != "" {
		p.Blocks = append(p.Blocks, Text{ID: "problem", Text: d.Problem, Tone: wire.ToneCritical})
		return p
	}
	if len(d.Rows) == 0 {
		text := "No document has come in through the inbox yet."
		if d.Filtered {
			text = "No document matches."
		}
		p.Blocks = append(p.Blocks, Text{ID: "none", Text: text, Quiet: true})
		return p
	}
	t := Table{ID: "documents", Name: "Documents", Fill: true, Sort: d.Filter.Sort, Desc: d.Filter.Desc, Selected: s.Selected["documents"], Columns: []Column{
		{ID: "time", Title: "Arrived", Width: 112, Sort: "arrived"}, {ID: "name", Title: "Original name", Fill: 3, Sort: "name"},
		{ID: "category", Title: "Category", Width: 96, Sort: "category"}, {ID: "sender", Title: "Sender", Fill: 2, Sort: "sender"},
		{ID: "date", Title: "Date", Width: 78, Sort: "date"}, {ID: "decided", Title: "Decided by", Width: 80, Sort: "method"},
		{ID: "result", Title: "Result", Width: 116, Sort: "result"}, {ID: "place", Title: "Folder and file name", Fill: 4, Sort: "place"}}}
	for _, r := range d.Rows {
		t.Rows = append(t.Rows, documentLine(r, func(pl wire.Place) []Cell {
			place := pl.Folder
			if pl.File != "" {
				if place != "" {
					place += separator(pl)
				}
				place += pl.File
			}
			return []Cell{{Text: r.Time, Quiet: true}, {Text: r.Name}, {Text: Dash(r.Category)}, {Text: Dash(r.Sender)}, {Text: Dash(r.Date)},
				{Text: Dash(r.Decided)}, {Text: r.Result, Strong: r.Waiting}, {Text: Dash(place), Tone: open(place)}}
		}))
	}
	p.Blocks = append(p.Blocks, t, rowButtons("documents", s.selected("documents", t.Rows)))
	csv := Button{ID: "csv", Text: "Save as CSV…", Tip: "All documents that match, not only this page", Act: Act{Name: ActCSV}, Disabled: s.Running != ""}
	p.Blocks = append(p.Blocks, pager("documents_page", d.At, plural(d.At.Total, "document", "documents"), csv)...)
	return p
}

// separator is the one the path uses.
func separator(p wire.Place) string {
	if i := len(p.Full) - len(p.File) - 1; i >= 0 && i < len(p.Full) && p.Full[i] == '\\' {
		return `\`
	}
	return "/"
}

// CheckedItems are the documents Approve sends, in the order of the list.
func CheckedItems(d wire.Dashboard, checked map[string]bool) []wire.ItemVersion {
	var out []wire.ItemVersion
	for _, w := range d.Waiting {
		if w.Selectable && checked[w.ID] {
			out = append(out, wire.ItemVersion{ID: w.ID, Version: w.Version, Expect: w.Place.Full})
		}
	}
	return slices.Clip(out)
}
