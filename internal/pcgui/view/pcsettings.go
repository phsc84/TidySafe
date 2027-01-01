package view

import (
	"fmt"
	"strconv"

	"github.com/phsc84/tidysafe/internal/wire"
)

// PagePC is the page of this PC's own settings (C232). The Mac never names it as a target.
const PagePC = "pc"

// Actions of the settings of this PC.
const (
	ActMoveBackTo      = "move_back_to" // the folder for documents moved back (C231)
	ActMoveBackDefault = "move_back_default"
	ActForgetArchive   = "forget_archive"
)

// Inputs of the settings of this PC: "1" or "" for the switches, seconds for the others.
const (
	InputNotifications = "notifications"
	InputAtLogon       = "at_logon"
	InputPoll          = "poll"
	InputSummary       = "summary"
	InputOffline       = "offline"
)

// PCSettings are the values of the page of this PC.
type PCSettings struct {
	MoveBack               string // the folder in force, or why there is none
	Chosen                 bool   // by the user, not the Downloads folder of Windows
	Archive                string // the folder on a server the user has agreed to open, "" = none
	Notifications, AtLogon bool
	Poll, Summary, Offline int // seconds
	Address, User, HostKey string
	UIPort                 int
	Path                   string // of config.json
}

// settingsHead switches between the settings of the Mac and those of this PC, and says what the shown ones are (C240)
// and in which file they stand (C242); path is "" before the Mac has named it.
func settingsHead(pc bool, path string) []Block {
	file, about := "File on the Mac", "Settings of TidySafe on the Mac. Changes need the Mac password."
	if pc {
		file, about = "File on this PC", "Settings of TidySafe on this PC. Changes apply at once, without a password."
	}
	out := []Block{Row{ID: "views", Items: []Button{
		{ID: "mac", Text: "Mac", Disabled: !pc, Offline: true, Act: Go(wire.Target{Page: wire.PageSettings})},
		{ID: "pc", Text: "PC", Disabled: pc, Offline: true, Act: Go(wire.Target{Page: PagePC})}}},
		Text{ID: "about", Text: about, Quiet: true}}
	if path != "" {
		out = append(out, filePath(file, path))
	}
	return out
}

// Unloaded is what a page shows before the Mac has answered: Settings leads to those of this PC all the same.
func Unloaded(page string) []Block {
	if page == wire.PageSettings {
		return settingsHead(false, "")
	}
	return nil
}

// PC is the page of this PC's settings (§18.6.6, C232).
func PC(d PCSettings) Page {
	move := []Button{{ID: "move_back", Text: "Change folder…", Offline: true, Act: Act{Name: ActMoveBackTo}}}
	if d.Chosen {
		move = append(move, Button{ID: "move_back_default", Text: "Use the Downloads folder of Windows", Link: true, Offline: true, Act: Act{Name: ActMoveBackDefault}})
	}
	archive := Fact{Name: "Archive", Text: "None. TidySafe asks before it opens a folder on a server for the first time."}
	if d.Archive != "" {
		archive.Text = d.Archive
		archive.Buttons = []Button{{ID: "forget_archive", Text: "Ask again", Link: true, Offline: true, Act: Act{Name: ActForgetArchive}}}
	}
	return Page{Title: "Settings", Blocks: append(settingsHead(true, d.Path),
		Card{ID: "folders", Title: "Move back", Blocks: []Block{
			Facts{ID: "pc", Rows: []Fact{{Name: "Move back to", Text: d.MoveBack}}},
			Text{ID: "pc", Text: "Documents you move back out of TidySafe are saved in this folder.", Quiet: true}, Row{ID: "pc", Items: move}}},
		Card{ID: "window", Title: "Window and notifications", Blocks: []Block{Form{ID: "window", Fields: []Field{
			{ID: InputAtLogon, Label: "Open window at logon", Kind: Check, Value: checked(d.AtLogon), Whole: true},
			{ID: InputNotifications, Label: "Show notifications", Kind: Check, Value: checked(d.Notifications), Whole: true},
			{ID: InputPoll, Label: "Ask the Mac", Kind: Choice, Value: strconv.Itoa(d.Poll), Width: 220, Options: intervals("Every ", d.Poll, 5, 10, 30, 60, 300, 900),
				Note: "How often this PC looks for something new."},
			{ID: InputSummary, Label: "Summaries", Kind: Choice, Value: strconv.Itoa(d.Summary), Width: 220, Options: intervals("At most every ", d.Summary, 0, 300, 600, 1800, 3600, 14400),
				Note: "How often a notification may sum up what is new."},
			{ID: InputOffline, Label: "Mac offline", Kind: Choice, Value: strconv.Itoa(d.Offline), Width: 220, Options: intervals("Notify after ", d.Offline, 60, 300, 600, 1800, 3600),
				Note: "How long the Mac may be out of reach before a notification says so."}}}}},
		Card{ID: "archive", Title: "Open folder", Blocks: []Block{Facts{ID: "archive", Rows: []Fact{archive}},
			Text{ID: "archive", Text: "The archive folder on a server that you have agreed to open from TidySafe. A drive letter needs no agreement.", Quiet: true}}},
		Card{ID: "connection", Title: "Connection", Quiet: "Set by setup.", Blocks: []Block{Facts{ID: "connection", Rows: []Fact{
			{Name: "Mac", Text: d.Address}, {Name: "Admin user", Text: Dash(d.User)}, {Name: "Port of TidySafe", Text: strconv.Itoa(d.UIPort)}, {Name: "Key of the Mac", Text: Dash(d.HostKey)}}}}},
		Card{ID: "remove", Title: "Remove TidySafe", Blocks: []Block{
			Text{ID: "remove", Text: "From this PC, or from the Mac and this PC. Another window says what goes and what stays, and asks before anything is removed. Your documents are not deleted.", Quiet: true},
			Row{ID: "remove", Items: []Button{{ID: "remove", Text: "Remove TidySafe…", Offline: true, Act: Act{Name: ActRemove}}}}}})}
}

func checked(on bool) string {
	if on {
		return "1"
	}
	return ""
}

// intervals are the times to choose from, in seconds. One set by hand in config.json is offered too.
func intervals(before string, now int, list ...int) []wire.Option {
	var out []wire.Option
	add := func(s int) {
		text := before + span(s)
		if s == 0 {
			text = "Always at once"
		}
		out = append(out, wire.Option{ID: strconv.Itoa(s), Label: text})
	}
	shown := false
	for _, s := range list {
		if !shown && now <= s {
			if shown = true; now < s {
				add(now)
			}
		}
		add(s)
	}
	if !shown {
		add(now)
	}
	return out
}

func span(s int) string {
	switch {
	case s >= 3600 && s%3600 == 0:
		return plural(s/3600, "hour", "hours")
	case s >= 60 && s%60 == 0:
		return plural(s/60, "minute", "minutes")
	}
	return fmt.Sprintf("%d seconds", s)
}
