package view

import (
	"fmt"
	"slices"
	"strings"

	"github.com/phsc84/tidysafe/internal/wire"
)

// PageNewRule is a rule being made for a waiting document. The Mac never names it as a target.
const PageNewRule = "new_rule"

// Actions of the rules and settings.
const (
	ActCheckRule    = "check_rule"
	ActCreateRule   = "create_rule"
	ActEditRules    = "edit_rules"
	ActEditSettings = "edit_settings"
	ActRemove       = "remove"
	// The folder for documents moved back (C231).
	ActMoveBackTo      = "move_back_to"
	ActMoveBackDefault = "move_back_default"
)

// Inputs of a new rule beside category, sender and order.
const (
	InputUse    = "use:"    // with the key of a condition
	InputPhrase = "phrase:" // with its number
	InputAccept = "accept"
)

// NewRuleState is what the window keeps for a new rule.
type NewRuleState struct {
	Values  wire.RuleValues
	Order   string // as typed
	Stale   bool   // the left side has changed since the check
	Accept  bool
	More    bool
	Errors  map[string]string
	Running string
}

// CanCreate reports whether exactly the rule on the left was checked, decides the document, and what would change was looked at.
func (s NewRuleState) CanCreate(d wire.RuleDraft, sh wire.Shell) bool {
	return d.Check != nil && d.Check.OK && !s.Stale && s.Running == "" && sh.Stopped == nil && (d.Check.Changed == 0 || s.Accept)
}

// NewRule is §18.6.4.
func NewRule(d wire.RuleDraft, sh wire.Shell, s NewRuleState) Page {
	p := Page{Title: "Create a rule", Desc: "For " + d.Name, Crumbs: []Crumb{{Text: "Dashboard", To: wire.Target{Page: wire.PageDashboard}},
		{Text: d.Name, To: wire.Target{Page: wire.PageWaiting, ID: d.ID}}}}
	text := "Usually you need no rule: TidySafe files the next documents of a sender like the last one. A rule helps if a sender sends different kinds of documents, or to teach TidySafe a sender during the dry run."
	if d.Suggested {
		text = "This sender sends documents of several kinds. A rule can tell them apart: name a word that only this kind of document has."
	}
	left := Card{ID: "says", Title: "What the rule says", Blocks: []Block{Text{ID: "says", Text: text, Quiet: true}, Text{ID: "if", Text: "If all of this applies:", Style: Strong},
		Text{ID: "conditions", Text: s.Errors["conditions"], Tone: wire.ToneCritical}}}
	var use Form
	use.ID = "use"
	for _, c := range d.Conditions {
		use.Fields = append(use.Fields, Field{ID: InputUse + c.Key, Label: c.Text, Kind: Check, Value: flag(slices.Contains(s.Values.Use, c.Key)), Whole: true})
	}
	if len(use.Fields) > 0 {
		left.Blocks = append(left.Blocks, use)
	}
	words := Form{ID: "words"}
	filled := 0
	for i, ph := range s.Values.Phrases {
		if strings.TrimSpace(ph) != "" {
			filled = i + 1
		}
	}
	n := min(max(filled+1, 1), max(d.MaxPhrases, 1))
	for i := range n {
		f := Field{ID: fmt.Sprint(InputPhrase, i), Max: 200, Error: s.Errors[fmt.Sprintf("phrase%d", i)]}
		if i < len(s.Values.Phrases) {
			f.Value = s.Values.Phrases[i]
		}
		if i == 0 {
			f.Label = "It contains"
		}
		if i == n-1 {
			f.Note = "Words or names at the beginning of the document (about the first page), exactly as they stand there. Each line has to occur."
		}
		words.Fields = append(words.Fields, f)
	}
	again := s.Stale || d.Check == nil || !d.Check.OK
	check := Button{ID: "check", Text: "Check", Primary: again, Act: Act{Name: ActCheckRule}, Disabled: s.Running != "" || s.Values.Category == "" || strings.TrimSpace(s.Values.Sender) == ""}
	if s.Running == ActCheckRule {
		check.Text = "Checking…"
	}
	row := Row{ID: "check", Items: []Button{check}}
	if d.Masked {
		row.Right = []Button{{ID: "reveal", Text: "Show the full IBAN", Link: true, Act: Act{Name: ActReveal}}}
	}
	left.Blocks = append(left.Blocks, words, Text{ID: "then", Text: "then it is:", Style: Strong}, Form{ID: "then", Fields: []Field{
		{ID: "category", Label: "Category", Kind: Choice, Value: s.Values.Category, Options: choose(d.Categories), Error: s.Errors["category"]},
		{ID: "sender", Label: "Sender", Value: s.Values.Sender, Max: 40, Error: s.Errors["sender"], Note: "As it shall stand in file names."}}},
		Fold{ID: "order", Title: "Order", Open: s.More || s.Errors["order"] != "", Blocks: []Block{Form{ID: "order", Fields: []Field{
			{ID: "order", Label: "Order", Value: s.Order, Width: 100, Max: 5, Error: s.Errors["order"], Note: "If several rules apply, the lowest number decides."}}}}}, row)
	p.Blocks = []Block{Split{Share: 50, Left: []Block{left}, Right: []Block{wouldDo(d, sh, s)}}}
	return p
}

func wouldDo(d wire.RuleDraft, sh wire.Shell, s NewRuleState) Card {
	c := Card{ID: "would", Title: "What it would do"}
	k := d.Check
	if k == nil {
		text := "Complete the rule and press Check."
		if s.Stale {
			text = "Changed. Check again."
		}
		c.Blocks = []Block{Text{ID: "unchecked", Text: text, Quiet: true}}
		return c
	}
	if s.Stale {
		c.Blocks = append(c.Blocks, Text{ID: "stale", Text: "Changed. Check again.", Tone: wire.ToneWarning})
	}
	if k.OK {
		c.Blocks = append(c.Blocks, Text{ID: "decides", Text: "It decides this document.", Tone: wire.ToneOK})
	} else {
		c.Blocks = append(c.Blocks, Text{ID: "decides_not", Text: "It does not decide this document: " + strings.TrimSuffix(k.Problem, ".") + ".", Tone: wire.ToneCritical})
	}
	if k.DateOpen {
		c.Blocks = append(c.Blocks, Text{ID: "date", Text: "This document has no clear date, so you will be asked for it.", Tone: wire.ToneInfo})
	}
	text, tone := "It applies to no other document in your archive.", wire.ToneOK
	if k.Matches > 0 {
		text = "It also applies to " + plural(k.Matches, "document", "documents") + " in your archive."
	}
	if k.Changed > 0 {
		text += fmt.Sprintf(" %d of your archived documents would be treated differently than now. They stay where they are, but the rule may be too general.", k.Changed)
		tone = wire.ToneWarning
	} else {
		text += " None of them is filed differently."
	}
	c.Blocks = append(c.Blocks, Text{ID: "matches", Text: text, Tone: tone})
	if len(k.Changes) > 0 {
		t := Table{ID: "changes", Name: "Documents that would be treated differently", Max: 10, Columns: []Column{{ID: "name", Title: "Document", Fill: 2},
			{ID: "category", Title: "Filed as", Width: 110}, {ID: "sender", Title: "Sender", Fill: 1}}}
		for _, r := range k.Changes {
			l := Line{Key: r.FileID, Cells: []Cell{{Text: r.Name}, {Text: Dash(r.Category)}, {Text: Dash(r.Sender)}}}
			if wire.FileID(r.FileID) {
				a := Go(wire.Target{Page: wire.PageDocument, ID: r.FileID})
				l.Open = &a
			}
			t.Rows = append(t.Rows, l)
		}
		c.Blocks = append(c.Blocks, t)
	}
	if !k.OK {
		return c
	}
	if k.Changed > 0 {
		c.Blocks = append(c.Blocks, Form{ID: "accept", Fields: []Field{{ID: InputAccept, Label: "I have looked at them, the rule is right", Kind: Check, Value: flag(s.Accept), Whole: true, Disabled: s.Stale}}})
	}
	can := s.CanCreate(d, sh)
	b := Button{ID: "create", Text: "Create rule " + k.RuleID, Act: Act{Name: ActCreateRule}, Primary: can, Disabled: !can}
	if s.Running == ActCreateRule {
		b.Text = "Creating…"
	}
	c.Blocks = append(c.Blocks, Row{ID: "create", Items: []Button{b}}, Text{ID: "create", Text: "It is added to rules.yaml and works at once, also in dry run.", Quiet: true, Style: Small})
	return c
}

// editCard starts the maintenance window. refused is why the Mac did not take over the last change.
func editCard(id, title, text, refused, before, path string, b Button) []Block {
	var out []Block
	if refused != "" {
		out = append(out, Text{ID: "refused", Text: before + " " + refused, Tone: wire.ToneCritical})
	}
	b.Primary = true
	return append(out, Card{ID: id, Title: title, Blocks: []Block{Text{ID: id, Text: text, Quiet: true}, Row{ID: id, Items: []Button{b}}, pathOnMac(path)}})
}

func pathOnMac(path string) Facts {
	return Facts{ID: "path", Rows: []Fact{{Name: "File on the Mac", Text: path, Buttons: []Button{{ID: "copy_path", Text: "Copy", Link: true, Offline: true, Act: Act{Name: ActCopy, Arg: path}}}}}}
}

func editRules() Button {
	return Button{ID: "edit", Text: "Edit rules…", Act: Act{Name: ActEditRules}, Tip: "Opens another window. The Mac asks for your password there."}
}

// Rules are the rules in force (§18.6.6).
func Rules(d wire.Rules, s ListState) Page {
	p := Page{Title: "Rules", Desc: "What TidySafe decides by a rule. Without a rule it files a document like the last one of the same sender."}
	p.Blocks = editCard("edit", "Change the rules", "A window asks for the Mac password and shows the rules in force. TidySafe checks your changes; until they are right, the old rules stay in force. Every saved version is recorded.",
		d.Refused, "The changed rules.yaml was refused; the rules below stay in force.", d.Path, editRules())
	if len(d.Rows) == 0 {
		p.Blocks = append(p.Blocks, Text{ID: "none", Text: "There are no rules. TidySafe files documents like the earlier ones of the same sender.", Quiet: true})
		return p
	}
	t := Table{ID: "rules", Name: "Rules", Fill: true, Sort: d.Sort, Desc: d.Desc, Selected: s.Selected["rules"], Columns: []Column{
		{ID: "id", Title: "ID", Width: 60, Sort: "id"}, {ID: "active", Title: "Active", Width: 64, Sort: "active"},
		{ID: "order", Title: "Order", Width: 62, Right: true, Sort: "order"}, {ID: "category", Title: "Category", Width: 100, Sort: "category"},
		{ID: "sender", Title: "Sender", Fill: 2, Sort: "sender"}, {ID: "conditions", Title: "Conditions", Fill: 4, Sort: "conditions"},
		{ID: "used", Title: "Used", Width: 58, Right: true, Sort: "used"}, {ID: "last", Title: "Last used", Width: 112, Sort: "last_used"},
		{ID: "origin", Title: "Origin", Width: 76, Sort: "origin"}}}
	for _, r := range d.Rows {
		active := "no"
		if r.Active {
			active = "yes"
		}
		l := Line{Key: r.ID, Cells: []Cell{{Text: r.ID}, {Text: active}, {Text: fmt.Sprint(r.Order)}, {Text: r.Category}, {Text: r.Sender}, {Text: r.Conditions},
			{Text: fmt.Sprint(r.Used)}, {Text: r.LastUsed, Quiet: true}, {Text: Dash(r.Origin), Quiet: true}}}
		if !r.Active {
			for i := range l.Cells {
				l.Cells[i].Quiet = true
			}
		}
		if wire.RuleID(r.ID) {
			a := Go(wire.Target{Page: wire.PageRule, ID: r.ID})
			l.Open = &a
		}
		t.Rows = append(t.Rows, l)
	}
	o := openRow("rules", s.selected("rules", t.Rows))
	p.Blocks = append(p.Blocks, t, o)
	return p
}

// openRow opens the selected row.
func openRow(id string, sel *Line) Row {
	o := Button{ID: id + "_open", Text: "Open", Disabled: true}
	if sel != nil && sel.Open != nil {
		o.Disabled, o.Act = false, *sel.Open
	}
	return Row{ID: id + "_do", Items: []Button{o}}
}

// Rule is the page of a rule.
func Rule(d wire.Rule, s ListState) Page {
	p := Page{Title: "Rule " + d.ID, Crumbs: []Crumb{{Text: "Rules", To: wire.Target{Page: wire.PageRules}}}}
	b := editRules()
	r := Row{ID: "rule", Items: []Button{b}}
	if d.Masked {
		r.Items = append(r.Items, Button{ID: "reveal", Text: "Show the full IBAN", Link: true, Act: Act{Name: ActReveal}})
	}
	p.Blocks = []Block{Card{ID: "rule", Title: "Rule", Blocks: []Block{factsOf("facts", wire.Fact{}, d.Facts), r}}}
	c := Card{ID: "recent", Title: "Last documents it matched"}
	if len(d.Recent) == 0 {
		c.Blocks = []Block{Text{ID: "recent", Text: "None yet.", Quiet: true}}
	} else {
		t := Table{ID: "recent", Name: c.Title, Max: 10, Selected: s.Selected["recent"], Columns: []Column{{ID: "time", Title: "Time", Width: 112}, {ID: "name", Title: "Document", Fill: 1}}}
		for _, r := range d.Recent {
			t.Rows = append(t.Rows, documentLine(r, func(wire.Place) []Cell { return []Cell{{Text: r.Time, Quiet: true}, {Text: r.Name}} }))
		}
		c.Blocks = []Block{t, openRow("recent", s.selected("recent", t.Rows))}
	}
	p.Blocks = append(p.Blocks, c)
	return p
}

// Settings are the settings in force, read only (§18.6.6, I6).
// moveBack is the folder of this PC for documents moved back, chosen by the user or Downloads.
func Settings(d wire.Settings, moveBack string, chosen bool) Page {
	p := Page{Title: "Settings", Desc: "The settings in force on the Mac. They can only be changed with the Mac password. Those of this PC are at the end."}
	modes := Facts{ID: "modes"}
	for _, m := range d.Modes {
		f := Fact{Name: m.ID, Text: m.What + " Archive: " + m.Access + "."}
		if m.Current {
			f.Text, f.Strong = "In force. "+f.Text, true
		}
		modes.Rows = append(modes.Rows, f)
	}
	p.Blocks = editCard("edit", "Mode", "To change the mode or another setting: a window asks for the Mac password, shows the settings and checks your changes. It also gives TidySafe write access to the archive, or takes it away again. Within about a minute this page shows the new settings. Before supervised: GUIDE-install, B5.",
		d.Refused, "The changed settings were refused; the ones below stay in force.", d.Path, Button{ID: "edit", Text: "Edit settings…", Act: Act{Name: ActEditSettings}, Tip: "Opens another window. The Mac asks for your password there."})
	card := p.Blocks[len(p.Blocks)-1].(Card)
	card.Blocks = append([]Block{modes}, card.Blocks[:len(card.Blocks)-1]...)
	p.Blocks[len(p.Blocks)-1] = card
	t := Table{ID: "categories", Name: "Categories", Max: 14, NoOpen: true, Sort: d.Sort, Desc: d.Desc, Columns: []Column{
		{ID: "order", Title: "Order", Width: 62, Right: true, Sort: "order"}, {ID: "id", Title: "ID", Width: 100, Sort: "id"},
		{ID: "label", Title: "Label", Width: 110, Sort: "label"}, {ID: "folder", Title: "Folder", Fill: 2, Sort: "folder"},
		{ID: "file", Title: "File name", Fill: 3, Sort: "file"}, {ID: "signals", Title: "Signal terms", Fill: 3, Sort: "signals"}}}
	for _, c := range d.Categories {
		t.Rows = append(t.Rows, Line{Key: c.ID, Cells: []Cell{{Text: fmt.Sprint(c.Order)}, {Text: c.ID}, {Text: c.Label}, {Text: c.Folder}, {Text: c.File}, {Text: Dash(strings.Join(c.Signals, ", "))}}})
	}
	p.Blocks = append(p.Blocks, Card{ID: "categories", Title: "Categories", Quiet: "The lower number wins if a document fits several.", Blocks: []Block{t}})
	var cols [2][]Block
	var high [2]int
	for _, s := range d.Sections {
		f, h := Facts{ID: "s_" + s.ID}, 3
		for _, r := range s.Rows {
			f.Rows = append(f.Rows, Fact{Name: r.Name, Text: strings.ReplaceAll(strings.ReplaceAll(r.Text, "\r", ""), "\n", "\r\n"), Tone: r.Tone})
			h += 1 + strings.Count(r.Text, "\n") + len(r.Text)/40
		}
		i := 0
		if high[1] < high[0] {
			i = 1
		}
		cols[i], high[i] = append(cols[i], Card{ID: "s_" + s.ID, Title: s.Title, Blocks: []Block{f}}), high[i]+h
	}
	p.Blocks = append(p.Blocks, Split{Share: 50, Left: cols[0], Right: cols[1]}, pathOnMac(d.Path))
	if d.Masked {
		p.Blocks = append(p.Blocks, Row{ID: "reveal", Items: []Button{{ID: "reveal", Text: "Show the full IBANs", Link: true, Act: Act{Name: ActReveal}}}})
	}
	pc := []Button{{ID: "move_back", Text: "Change folder…", Offline: true, Act: Act{Name: ActMoveBackTo}}}
	if chosen {
		pc = append(pc, Button{ID: "move_back_default", Text: "Use the Downloads folder of Windows", Link: true, Offline: true, Act: Act{Name: ActMoveBackDefault}})
	}
	p.Blocks = append(p.Blocks, Card{ID: "pc", Title: "This PC", Blocks: []Block{
		Facts{ID: "pc", Rows: []Fact{{Name: "Move back to", Text: moveBack}}},
		Text{ID: "pc", Text: "Documents you move back out of TidySafe are saved in this folder.", Quiet: true}, Row{ID: "pc", Items: pc}}})
	p.Blocks = append(p.Blocks, Card{ID: "remove", Title: "Remove TidySafe", Blocks: []Block{
		Text{ID: "remove", Text: "From this PC, or from the Mac and this PC. Another window says what goes and what stays, and asks before anything is removed. Your documents are not deleted.", Quiet: true},
		Row{ID: "remove", Items: []Button{{ID: "remove", Text: "Remove TidySafe…", Offline: true, Act: Act{Name: ActRemove}}}}}})
	return p
}

// logViews switches between the two views of the log.
func logViews(technical bool) Row {
	return Row{ID: "views", Items: []Button{{ID: "overview", Text: "Overview", Disabled: !technical, Act: Go(wire.Target{Page: wire.PageLog})},
		{ID: "technical", Text: "Technical", Disabled: technical, Act: Go(wire.Target{Page: wire.PageTechnical})}}}
}

const logDesc = "What TidySafe did, and how it is."

// Log is §18.6.6, Overview.
func Log(d wire.Log, f wire.ListFilter, s ListState) Page {
	p := Page{Title: "Log", Desc: logDesc, Blocks: []Block{logViews(false)}}
	last := d.LastCheck
	if last == "" {
		last = "None yet."
	}
	p.Blocks = append(p.Blocks, Split{Share: 60, Left: []Block{Card{ID: "health", Title: "Health now", Blocks: []Block{factsOf("health", wire.Fact{}, d.Health)}}},
		Right: []Block{Card{ID: "last", Title: "Last check of the inbox", Blocks: []Block{Text{ID: "last", Text: last}}}}},
		filters([][]Field{append(dateFilters(f), Field{ID: "category", Label: "Category", Kind: Choice, Value: f.Category, Options: d.Categories, Weight: 1}),
			{{ID: "q", Label: "Text", Value: f.Q, Cue: "Part of what happened", Weight: 1, Max: 100, Tip: "Press / to go here"}}}, FilterSet(f)))
	if d.Problem != "" {
		p.Blocks = append(p.Blocks, Text{ID: "problem", Text: d.Problem, Tone: wire.ToneCritical})
		return p
	}
	if len(d.Rows) == 0 {
		return nothing(p, d.Filtered, "Nothing matches.")
	}
	t := Table{ID: "log", Name: "Log", Fill: true, NoOpen: true, Sort: d.Filter.Sort, Desc: d.Filter.Desc, Selected: s.Selected["log"], Columns: []Column{
		{ID: "time", Title: "Time", Width: 112, Sort: "time"}, {ID: "category", Title: "Category", Width: 80, Sort: "category"}, {ID: "text", Title: "What happened", Fill: 1}, {ID: "by", Title: "By", Width: 90}}}
	for _, r := range d.Rows {
		t.Rows = append(t.Rows, Line{Key: fmt.Sprint(r.Seq), Cells: []Cell{{Text: r.Time, Quiet: true}, {Text: r.Category}, {Text: r.Text}, {Text: r.By, Quiet: true}}})
	}
	p.Blocks = append(append(p.Blocks, t), pager("log_page", d.At, plural(d.At.Total, "entry", "entries"))...)
	return p
}

func nothing(p Page, filtered bool, none string) Page {
	text := "Nothing happened yet."
	if filtered {
		text = none
	}
	p.Blocks = append(p.Blocks, Text{ID: "none", Text: text, Quiet: true})
	return p
}

// Technical is §18.6.6, Technical: every event.
func Technical(d wire.Technical, f wire.ListFilter, s ListState) Page {
	p := Page{Title: "Log", Desc: logDesc, Blocks: []Block{logViews(true),
		filters([][]Field{append(dateFilters(f), Field{ID: "event", Label: "Event", Kind: Choice, Value: f.Event, Options: d.Events, Weight: 1}),
			{{ID: "file", Label: "Document", Value: f.File, Cue: "Name, folder or file ID", Weight: 1, Max: 100, Tip: "Press / to go here"}}}, FilterSet(f))}}
	if d.Problem != "" {
		p.Blocks = append(p.Blocks, Text{ID: "problem", Text: d.Problem, Tone: wire.ToneCritical})
		return p
	}
	if len(d.Rows) == 0 {
		return nothing(p, d.Filtered, "Nothing matches. Try a part of the name.")
	}
	t := Table{ID: "technical", Name: "Events", Fill: true, Selected: s.Selected["technical"], Columns: []Column{{ID: "seq", Title: "No.", Width: 56, Right: true},
		{ID: "time", Title: "Time", Width: 128}, {ID: "event", Title: "Event", Width: 120}, {ID: "by", Title: "By", Width: 76}, {ID: "name", Title: "Document", Fill: 2}, {ID: "text", Title: "Summary", Fill: 3}}}
	for _, r := range d.Rows {
		l := Line{Key: fmt.Sprint(r.Seq), Cells: []Cell{{Text: fmt.Sprint(r.Seq), Quiet: true}, {Text: r.Time, Quiet: true}, {Text: r.Event}, {Text: r.By, Quiet: true}, {Text: Dash(r.Name)}, {Text: r.Text}}}
		if wire.FileID(r.FileID) {
			a := Go(wire.Target{Page: wire.PageDocument, ID: r.FileID})
			l.Open = &a
		}
		t.Rows = append(t.Rows, l)
	}
	p.Blocks = append(append(p.Blocks, t, openRow("technical", s.selected("technical", t.Rows))), pager("technical_page", d.At, plural(d.At.Total, "event", "events"))...)
	return p
}
