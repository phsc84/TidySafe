package view

import (
	"fmt"
	"slices"
	"strings"

	"github.com/phsc84/tidysafe/internal/wire"
)

// Actions of a waiting document and of a document's page.
const (
	ActFile    = "file"
	ActUnfile  = "unfile"
	ActReopen  = "reopen"
	ActReset   = "reset"
	ActReveal  = "reveal"
	ActSave    = "save_original"
	ActCorrect = "correct"
	ActConfirm = "confirm"
	ActDelete  = "delete"
	ActReturn  = "return"
	ActRestore = "restore"
	ActTake    = "take" // Arg: a field of wire.Like; "" = all of them
)

// WaitingState is what the window keeps for a waiting document.
type WaitingState struct {
	Values  wire.Values
	Preview wire.Preview
	Fresh   bool              // Preview is the answer to Values
	Errors  map[string]string // of a refused action
	Changed bool              // Values are not the proposal any more
	More    bool              // the fold is open
	Running string
	Places  *wire.Places // where the values of the proposal stand; nil until the Mac has answered
	// PlacesFailed: the Mac could not say it.
	PlacesFailed bool
	// MoveBack is the folder of this PC for *Move back to Downloads* (C231).
	MoveBack string
}

const (
	nothingFiled = "Dry run: nothing is filed"
	paidOn       = "Paid on"
)

// decideText leads from the page of a document to where the user files it.
const decideText = "File this document"

// NeedsMore reports whether one of the folded fields matters, so the fold opens by itself.
func (s WaitingState) NeedsMore() bool {
	v := s.Values
	for _, f := range []string{"folder", "file", "suffix"} {
		if s.err(f) != "" {
			return true
		}
	}
	return v.Folder != "" || v.File != "" || v.Suffix != "" || s.Preview.Taken || s.Preview.OnlyUserKnows
}

func (s WaitingState) err(field string) string {
	if e := s.Errors[field]; e != "" {
		return e
	}
	return s.Preview.Fields[field]
}

// CanFile reports whether nothing is missing, no field has an error, and the result belongs to the input (§18.6.3).
func (s WaitingState) CanFile(w wire.Waiting, sh wire.Shell) bool {
	return w.CanFile && sh.Stopped == nil && s.Fresh && s.Running == "" && len(s.Preview.Open) == 0 && len(s.Preview.Fields) == 0 &&
		len(s.Errors) == 0 && s.Preview.Place.Full != "" && !strings.Contains(s.Preview.Place.Full, "‹")
}

// FieldNames are the fields of Values in the order of the form.
var FieldNames = []string{"category", "sender", "date", "payment", "folder", "file", "suffix"}

// FirstField returns the first field that has an error, or else that is empty and needed.
func FirstField(v wire.Values, p wire.Preview, errors map[string]string) string {
	for _, f := range FieldNames {
		if errors[f] != "" {
			return f
		}
	}
	switch {
	case v.Category == "":
		return "category"
	case v.Sender == "":
		return "sender"
	case v.Date == "":
		return "date"
	case p.Paid && v.Payment == "":
		return "payment"
	case p.OnlyUserKnows && v.Folder == "":
		return "folder"
	}
	return ""
}

func choose(options []wire.Option) []wire.Option {
	return append([]wire.Option{{Label: "Choose…"}}, options...)
}

func flag(b bool) string {
	if b {
		return "1"
	}
	return ""
}

// Waiting is §18.6.3.
func Waiting(w wire.Waiting, sh wire.Shell, s WaitingState) Page {
	p := Page{Title: w.Name, Desc: w.Status, Crumbs: []Crumb{{Text: "Dashboard", To: wire.Target{Page: wire.PageDashboard}}}, CtrlEnter: "file",
		Focus: FirstField(s.Values, s.Preview, s.Errors)}
	if w.Position > 0 && w.Total > 1 {
		p.Walk = &Walk{Text: fmt.Sprintf("%d of %d", w.Position, w.Total)}
		for id, to := range map[string]**wire.Target{w.Prev: &p.Walk.Prev, w.Next: &p.Walk.Next} {
			if wire.ReviewID(id) {
				*to = &wire.Target{Page: wire.PageWaiting, ID: id}
			}
		}
	}
	right := []Block{fileCard(w, sh, s)}
	if c := likeCard(w, s); c != nil {
		right = append(right, *c)
	}
	right = append(right, knownCard(w))
	if w.CanDelete {
		right = append(right, removeCard(sh, s))
	}
	if w.CanRule {
		text, label := "TidySafe learns from what you file. A rule is only needed for special cases.", "Create a rule"
		if w.SeveralKinds {
			text, label = "This sender sends documents of several kinds. A rule can tell them apart.", "Create a rule (recommended)"
		}
		right = append(right, Card{ID: "rule", Title: "Always the same?", Blocks: []Block{Text{ID: "rule", Text: text, Quiet: true},
			Row{ID: "rule", Items: []Button{{ID: "rule", Text: label, Link: true, Act: Go(wire.Target{Page: PageNewRule, ID: w.ID})}}}}})
	}
	p.Blocks = []Block{Split{Share: 44, Left: []Block{marked(previewCard(w.FileID, w.Images, true, s.Running), foundValues(w, s))}, Right: right}}
	return p
}

// previewCard has the page images and the original.
func previewCard(file string, im wire.Images, available bool, running string) Card {
	c := Card{ID: "preview", Title: "Preview"}
	if im.Pages > 0 {
		v := Images{ID: "images", More: im.More}
		for i := 1; i <= min(im.Pages, 5); i++ {
			v.Paths = append(v.Paths, fmt.Sprintf("/v1/documents/%s/pages/%d", file, i))
		}
		c.Blocks = append(c.Blocks, v)
	} else {
		c.Blocks = append(c.Blocks, Text{ID: "no_images", Text: "There is no preview for this file.", Quiet: true})
	}
	if available {
		r := Row{ID: "original", Items: []Button{{ID: "save", Text: "Save original…", Act: Act{Name: ActSave}, Disabled: running != ""}}}
		if im.More != "" {
			r.Right = []Button{{ID: "more_pages", Text: im.More, Label: true}}
		}
		c.Blocks = append(c.Blocks, r)
	}
	return c
}

func fileCard(w wire.Waiting, sh wire.Shell, s WaitingState) Card {
	c := Card{ID: "file", Title: "Status"}
	switch {
	case w.CanFile:
		c.Title = "File this document"
	case w.CanTry:
		c.Title = "What TidySafe would do"
	}
	reason := strings.TrimSpace(w.ReasonText)
	if w.Reason != "" {
		reason = strings.TrimSpace(w.Reason + ". " + reason)
	}
	if len(w.Check) > 0 {
		reason += " Please check: " + strings.Join(w.Check, ", ") + "."
	}
	if reason != "" {
		c.Blocks = append(c.Blocks, Text{ID: "reason", Text: reason})
	}
	if w.Note != "" {
		c.Blocks = append(c.Blocks, Text{ID: "note", Text: w.Note, Quiet: true})
	}
	if w.CanFile || w.CanTry {
		c.Blocks = append(c.Blocks, form(w, s)...)
		c.Blocks = append(c.Blocks, fileButtons(w, sh, s))
	}
	if w.CanReopen {
		c.Blocks = append(c.Blocks, Row{ID: "reopen", Items: []Button{{ID: "reopen", Text: "Reopen", Primary: true, Act: Act{Name: ActReopen},
			Disabled: s.Running != "" || sh.Stopped != nil}}})
	}
	return c
}

// Taken returns the values of the similar document the form can take over, by field in the order of the form.
func Taken(w wire.Waiting, s WaitingState) (out []Field) {
	if w.Like == nil {
		return nil
	}
	v := s.Values
	add := func(id, label, like, now string) {
		if like != "" {
			out = append(out, Field{ID: id, Label: label, Value: like, Cue: now})
		}
	}
	add("sender", "Sender", w.Like.Sender, v.Sender)
	if s.Preview.Paid {
		add("payment", "Paid with", w.Like.Payment, v.Payment)
	}
	add("suffix", "Suffix", w.Like.Suffix, v.Suffix)
	return out
}

// likeCard offers the values of the similar document one by one (C215). nil if it has none.
func likeCard(w wire.Waiting, s WaitingState) *Card {
	values := Taken(w, s)
	if len(values) == 0 || !w.CanFile && !w.CanTry {
		return nil
	}
	f, open := Facts{ID: "like"}, false
	for _, v := range values {
		b := Button{ID: "take_" + v.ID, Text: "Take over", Link: true, Act: Act{Name: ActTake, Arg: v.ID}, Disabled: s.Running != ""}
		if v.Value == v.Cue {
			b.Text, b.Disabled = "Taken over", true
		} else {
			open = true
		}
		f.Rows = append(f.Rows, Fact{Name: v.Label, Text: v.Value, Buttons: []Button{b}})
	}
	return &Card{ID: "like", Title: "From the similar document", Blocks: []Block{f,
		Row{ID: "like", Items: []Button{{ID: "take", Text: "Take over all", Act: Act{Name: ActTake}, Disabled: !open || s.Running != ""}}}}}
}

// removeCard is for a document that should not have been taken in (C143).
func removeCard(sh wire.Shell, s WaitingState) Card {
	off := s.Running != "" || sh.Stopped != nil
	back := Button{ID: "return", Text: "Move back to Downloads", Act: Act{Name: ActReturn}, Disabled: off, Tip: "Saves the document in " + s.MoveBack + " and takes it out of TidySafe. The folder can be changed in Settings."}
	del := Button{ID: "delete", Text: "Delete…", Act: Act{Name: ActDelete}, Disabled: off, Tip: "Puts the document into the bin; it can be restored for 30 days"}
	switch s.Running {
	case ActReturn:
		back.Text = "Moving…"
	case ActDelete:
		del.Text = "Deleting…"
	}
	return Card{ID: "remove", Title: "Does not belong here?", Blocks: []Block{
		Text{ID: "remove", Quiet: true, Text: "Both take the document out of TidySafe. Its original in iCloud goes to the Mac's Trash. TidySafe learns nothing from it."},
		Row{ID: "remove", Items: []Button{back, del}}}}
}

func form(w wire.Waiting, s WaitingState) []Block {
	pl := s.Preview.Place
	add, tone := "Nothing, this is complete.", wire.ToneNone
	if len(s.Preview.Open) > 0 {
		add, tone = strings.Join(s.Preview.Open, ", "), wire.ToneWarning
	} else if len(s.Preview.Fields)+len(s.Errors) > 0 {
		add, tone = "Please correct the marked fields.", wire.ToneWarning
	}
	path, _, _ := cutLast(pl.Full, pl.File)
	result := Facts{ID: "result", Rows: []Fact{{Name: "Full path", Text: path, Tone: open(path)}, {Name: "File name", Text: pl.File, Tone: open(pl.File), Strong: true},
		{Name: "Please add", Text: add, Tone: tone}}}
	taken := Text{ID: "taken", Tone: wire.ToneWarning}
	if s.Preview.Taken {
		taken.Text = "There is already a document with this name. Add a suffix to tell them apart; otherwise TidySafe adds _2."
	}
	v := s.Values
	senders := slices.Clone(w.Senders)
	for _, k := range w.Known {
		if !slices.Contains(senders, k) {
			senders = append(senders, k)
		}
	}
	date := Field{ID: "date", Label: "Date", Kind: Date, Value: v.Date, Cue: "YYYY-MM-DD", Error: s.err("date"), Note: w.Printed, Width: 180, Max: 40, Mark: MarkDate}
	f := Form{ID: "values", Fields: []Field{
		{ID: "category", Label: "Category", Kind: Choice, Value: v.Category, Options: choose(w.Categories), Error: s.err("category")},
		{ID: "sender", Label: "Sender", Kind: Suggest, Value: v.Sender, Suggest: senders, Max: 40, Error: s.err("sender"), Mark: MarkSender}}}
	if w.Account != nil {
		f.Fields = append(f.Fields, Field{ID: "account", Label: "Account", Kind: Fixed, Value: w.Account.Text, Tone: w.Account.Tone, Mark: MarkAccount})
	}
	if s.Preview.Paid {
		date.Label = paidOn
		date.Note = strings.TrimSpace("The day it was paid. " + w.Printed)
		f.Fields = append(f.Fields, date, Field{ID: "payment", Label: "Paid with", Kind: Choice, Value: v.Payment, Options: choose(w.Payments), Error: s.err("payment")})
	} else {
		f.Fields = append(f.Fields, date)
		if !s.Preview.NoDay || v.MonthOnly || w.Values.MonthOnly { // else it would change nothing (C145)
			f.Fields = append(f.Fields, Field{ID: "month_only", Label: "Only month and year", Kind: Check, Value: flag(v.MonthOnly)})
		}
	}
	ext := ""
	if w.Ext != "" {
		ext = " Without ." + w.Ext + "."
	}
	more := Form{ID: "more", Fields: []Field{
		{ID: "folder", Label: "Folder", Kind: Suggest, Value: v.Folder, Cue: s.Preview.Folder, Suggest: w.Folders, Error: s.err("folder")},
		{ID: "file", Label: "File name", Value: v.File, Cue: s.Preview.File, Error: s.err("file"), Note: "Leave folder and file name empty to use the ones above." + ext},
		{ID: "suffix", Label: "Suffix", Value: v.Suffix, Error: s.err("suffix"), Note: "Optional, added to the name, e.g. bezahlt-CHF-99.00. For a contract, TidySafe fills in the one its latest three invoices have."}}}
	if w.CanFile {
		more.Fields = append(more.Fields, Field{ID: "learn", Label: "Use this folder and name scheme for future documents from this sender", Kind: Check, Value: flag(v.Learn), Tip: "Only if you changed them"})
	}
	return []Block{result, taken, markFields(f, foundValues(w, s)), Fold{ID: "more", Title: "Other folder or file name, suffix", Open: s.More, Blocks: []Block{more}}}
}

func fileButtons(w wire.Waiting, sh wire.Shell, s WaitingState) Row {
	b := Button{ID: "file", Text: "File now", Primary: true, Act: Act{Name: ActFile}, Disabled: !s.CanFile(w, sh), Tip: "Files the document exactly as Full path and File name show (Ctrl+Enter)"}
	if s.Running == ActFile {
		b.Text = "Filing…"
	}
	r := Row{ID: "file", Items: []Button{b}}
	if w.CanTry {
		r.Items[0].Tip = nothingFiled
		r.Items = append(r.Items, Button{ID: "dry", Text: nothingFiled, Label: true})
	} else {
		r.Items = append(r.Items, Button{ID: "unfile", Text: "Leave unfiled", Act: Act{Name: ActUnfile}, Disabled: s.Running != "" || sh.Stopped != nil,
			Tip: "The file stays in the review folder; it can be opened again later."})
	}
	if s.Changed {
		r.Right = []Button{{ID: "reset", Text: "Reset to proposal", Link: true, Act: Act{Name: ActReset}, Disabled: s.Running != "", Offline: true}}
	}
	return r
}

// factOf shows a fact of the Mac; one that leads somewhere gets a button.
func factOf(f wire.Fact, id string) Fact {
	out := Fact{Name: f.Name, Text: f.Text, Tone: f.Tone}
	if f.Link != "" {
		out.Text = strings.TrimPrefix(out.Text+": "+f.Link, ": ")
	}
	if f.To != nil && f.To.Valid() {
		out.Buttons = []Button{{ID: id, Text: "Open", Link: true, Act: Go(*f.To)}}
	}
	return out
}

func factsOf(id string, first wire.Fact, list []wire.Fact) Facts {
	out := Facts{ID: id}
	if first.Name != "" {
		out.Rows = append(out.Rows, factOf(first, id+"_first"))
	}
	for i, f := range list {
		out.Rows = append(out.Rows, factOf(f, fmt.Sprintf("%s_%d", id, i)))
	}
	return out
}

func knownCard(w wire.Waiting) Card {
	r := Row{ID: "known", Items: []Button{{ID: "decided", Text: "Who decided what, and why", Link: true, Act: Go(wire.Target{Page: wire.PageDocument, ID: w.FileID})}}}
	if w.Masked {
		r.Items = append(r.Items, Button{ID: "reveal", Text: "Show the full IBAN", Link: true, Act: Act{Name: ActReveal}})
	}
	return Card{ID: "known", Title: "What TidySafe knows", Blocks: []Block{factsOf("facts", w.Source, w.Facts), r}}
}

// DocumentState is what the window keeps for a document's page.
type DocumentState struct {
	ListState
	Values wire.Values // of Confirm
	Errors map[string]string
	Log    bool // the technical log is open
}

// Document is §18.6.5.
func Document(d wire.Document, sh wire.Shell, s DocumentState) Page {
	p := Page{Title: d.Name, Desc: d.Status, Crumbs: []Crumb{{Text: "Documents", To: wire.Target{Page: wire.PageDocuments}}}}
	if d.Waiting != "" && wire.ReviewID(d.Waiting) { // the way back to where it is filed (C214)
		p.Crumbs = []Crumb{{Text: "Dashboard", To: wire.Target{Page: wire.PageDashboard}}, {Text: decideText, To: wire.Target{Page: wire.PageWaiting, ID: d.Waiting}}}
	}
	right := []Block{documentCard(d)}
	busy := s.Running != "" || sh.Stopped != nil
	if d.Trash != nil {
		right = append(right, Card{ID: "trash", Title: "In the bin", Blocks: []Block{Text{ID: "trash", Text: d.Trash.Text, Quiet: true},
			Row{ID: "trash", Items: []Button{{ID: "restore", Text: "Restore", Act: Act{Name: ActRestore}, Disabled: !d.Trash.CanRestore || busy,
				Tip: "The document waits for you again"}}}}})
	}
	if d.Confirm != nil {
		right = append(right, confirmCard(*d.Confirm, busy, s))
	}
	if d.Archived {
		text := "The document goes back to review with its values filled in. What you correct there also applies to the next documents of this sender."
		if !d.CanCorrect {
			text = "Dry run: nothing moves. Documents can be corrected in supervised or live mode."
		}
		right = append(right, Card{ID: "wrong", Title: "Something is wrong?", Blocks: []Block{Text{ID: "wrong", Text: text, Quiet: true},
			Row{ID: "wrong", Items: []Button{{ID: "correct", Text: "Correct", Act: Act{Name: ActCorrect}, Disabled: !d.CanCorrect || busy}}}}})
	}
	p.Blocks = []Block{Split{Share: 44, Left: []Block{previewCard(d.FileID, d.Images, d.Available, s.Running)}, Right: right}}
	if len(d.Decided) > 0 {
		p.Blocks = append(p.Blocks, decidedCard(d.Decided, s.ListState))
	}
	if len(d.Steps) > 0 {
		f := Facts{ID: "steps"}
		for _, st := range d.Steps {
			text := st.Title
			if st.Who != "" {
				text += " (" + st.Who + ")"
			}
			for _, l := range append(slices.Clone(st.Lines), st.Repeat) {
				if l != "" {
					text += "\r\n" + l
				}
			}
			f.Rows = append(f.Rows, Fact{Name: st.Time, Text: text})
		}
		p.Blocks = append(p.Blocks, Card{ID: "steps", Title: "What happened", Blocks: []Block{f}})
	}
	p.Blocks = append(p.Blocks, logCard(d, s))
	return p
}

func documentCard(d wire.Document) Card {
	c := Card{ID: "document", Title: "Document"}
	var rows []Fact
	var do Row
	do.ID = "place"
	if d.Waiting != "" && wire.ReviewID(d.Waiting) {
		do.Items = append(do.Items, Button{ID: "decide", Text: decideText, Primary: true, Act: Go(wire.Target{Page: wire.PageWaiting, ID: d.Waiting})})
	}
	if pl := d.Place; pl != nil {
		rows = append(rows, Fact{Name: d.Label, Text: pl.Full, Tone: open(pl.Full), Strong: true})
		if len(d.Open) > 0 {
			rows = append(rows, Fact{Name: "Please add", Text: strings.Join(d.Open, ", "), Tone: wire.ToneWarning})
		}
		folder, _, _ := cutLast(pl.Full, pl.File)
		do.Items = append(do.Items, Button{ID: "open_folder", Text: "Open folder", Tip: "Show the document in Explorer", Offline: true, Disabled: !CanOpenFolder(pl),
			Act: Act{Name: ActOpenFolder, Arg: pl.Full, Root: pl.Root}}, Button{ID: "copy_folder", Text: "Copy folder", Offline: true, Act: Act{Name: ActCopy, Arg: folder}})
	}
	rows = append(rows, Fact{Name: "Status", Text: d.Status})
	facts := factsOf("facts", wire.Fact{}, d.Facts)
	facts.Rows = append(append(rows, facts.Rows...), factOf(d.Recognized, "recognized"))
	c.Blocks = append(c.Blocks, facts)
	if d.Masked {
		c.Blocks = append(c.Blocks, Row{ID: "reveal", Items: []Button{{ID: "reveal", Text: "Show the full IBAN", Link: true, Act: Act{Name: ActReveal}}}})
	}
	if len(do.Items) > 0 {
		c.Blocks = append(c.Blocks, do)
	}
	return c
}

func confirmCard(c wire.Confirm, busy bool, s DocumentState) Card {
	v := s.Values
	b := Button{ID: "confirm", Text: "Confirm", Primary: true, Act: Act{Name: ActConfirm}, Disabled: busy || v.Category == "" || v.Sender == "" || v.Date == ""}
	if s.Running == ActConfirm {
		b.Text = "Saving…"
	}
	return Card{ID: "confirm", Title: "Confirm this document", Blocks: []Block{
		Text{ID: "confirm", Quiet: true, Text: "You put this file into the archive yourself. Say what it is, and TidySafe files the next documents of this sender like it. The file stays where it is."},
		Form{ID: "confirm", Fields: []Field{
			{ID: "category", Label: "Category", Kind: Choice, Value: v.Category, Options: choose(c.Categories), Error: s.Errors["category"]},
			{ID: "sender", Label: "Sender", Value: v.Sender, Max: 40, Error: s.Errors["sender"], Note: "As it is written in the document, so that TidySafe recognizes the sender."},
			{ID: "date", Label: "Date", Kind: Date, Value: v.Date, Cue: "YYYY-MM-DD", Error: s.Errors["date"], Width: 180, Max: 40},
			{ID: "month_only", Label: "Only month and year", Kind: Check, Value: flag(v.MonthOnly)},
			{ID: "learn", Label: "Use this folder and name scheme for future documents from this sender", Kind: Check, Value: flag(v.Learn)}}},
		Row{ID: "confirm", Items: []Button{b}}}}
}

func decidedCard(list []wire.Decided, s ListState) Card {
	t := Table{ID: "decided", Name: "Who decided what", Max: 12, Selected: s.Selected["decided"], Columns: []Column{{ID: "what", Title: "What", Width: 90},
		{ID: "value", Title: "Value", Fill: 3}, {ID: "by", Title: "Decided by", Width: 160}, {ID: "why", Title: "Why", Fill: 5}}}
	for i, d := range list {
		why := d.Why
		if d.Like != "" {
			why = strings.TrimPrefix(why+", like "+d.Like, ", ")
		}
		l := Line{Key: fmt.Sprint(i), Cells: []Cell{{Text: d.What, Quiet: true}, {Text: Dash(d.Value), Tone: open(d.Value)}, {Text: d.By}, {Text: Dash(why)}}}
		if d.To != nil && d.To.Valid() {
			a := Go(*d.To)
			l.Open = &a
		}
		t.Rows = append(t.Rows, l)
	}
	o := Button{ID: "decided_open", Text: "Open", Disabled: true, Tip: "The rule or the document it was learned from"}
	if sel := s.selected("decided", t.Rows); sel != nil && sel.Open != nil {
		o.Disabled, o.Act = false, *sel.Open
	}
	return Card{ID: "decided", Title: "Who decided what", Blocks: []Block{t, Row{ID: "decided", Items: []Button{o}}}}
}

func logCard(d wire.Document, s DocumentState) Card {
	inner := []Block{Text{ID: "file_id", Text: "File ID " + d.FileID, Quiet: true, Style: Small}}
	if len(d.Events) == 0 {
		inner = append(inner, Text{ID: "no_events", Text: "No events.", Quiet: true})
	} else {
		t := Table{ID: "events", Name: "Technical log", Max: 12, NoOpen: true, Selected: s.Selected["events"], Columns: []Column{{ID: "seq", Title: "No.", Width: 56, Right: true},
			{ID: "time", Title: "Time", Width: 126}, {ID: "event", Title: "Event", Width: 130}, {ID: "text", Title: "What", Fill: 1}, {ID: "by", Title: "By", Width: 76}}}
		data := "Select an event to see its data."
		for _, e := range d.Events {
			key := fmt.Sprint(e.Seq)
			t.Rows = append(t.Rows, Line{Key: key, Cells: []Cell{{Text: key, Quiet: true}, {Text: e.Time, Quiet: true}, {Text: e.Event}, {Text: e.Text}, {Text: e.By}}})
			if key == t.Selected {
				if data = strings.ReplaceAll(strings.ReplaceAll(e.Data, "\r", ""), "\n", "\r\n"); data == "" {
					data = "This event has no data."
				}
			}
		}
		inner = append(inner, t, Editor{ID: "data", Value: data, ReadOnly: true, Lines: 10})
	}
	return Card{ID: "log", Blocks: []Block{Fold{ID: "log", Title: "Technical log", Open: s.Log, Blocks: inner}}}
}
