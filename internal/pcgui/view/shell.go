package view

import (
	"fmt"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/wire"
)

// NavItem is an entry of the sidebar.
type NavItem struct {
	Page string
	Text string
}

// Nav is the sidebar, in the order of Alt+1 … Alt+6.
var Nav = []NavItem{{wire.PageDashboard, "Dashboard"}, {wire.PageDocuments, "Documents"}, {wire.PageBin, "Bin"}, {wire.PageRules, "Rules"},
	{wire.PageSettings, "Settings"}, {wire.PageLog, "Log"}}

// NavOf returns the entry a page belongs to.
func NavOf(page string) int {
	switch page {
	case wire.PageDocument, wire.PageDocuments:
		return 1
	case wire.PageBin:
		return 2
	case wire.PageRule, wire.PageRules:
		return 3
	case wire.PageSettings, PagePC:
		return 4
	case wire.PageLog, wire.PageTechnical:
		return 5
	}
	return 0
}

// ModeName is the mode as the badge shows it.
func ModeName(mode string) string {
	return strings.ToUpper(strings.ReplaceAll(mode, "_", " "))
}

// Short is a count that has to fit into the sidebar.
func Short(n int) string {
	switch {
	case n <= 0:
		return ""
	case n > 99:
		return "99+"
	}
	return fmt.Sprint(n)
}

// Dash shows an empty value.
func Dash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// Link is the state of the connection.
type Link int

const (
	Up Link = iota
	Connecting
	Offline
	DaemonDown
	Blocked
	Broken
	MacOlder
	MacNewer
)

// Bar is the one message above a page.
type Bar struct {
	Tone    wire.Tone
	Quiet   bool // grey: nothing is wrong with TidySafe itself
	Title   string
	Text    string
	Tip     string
	Buttons []Button
}

// Message is what an action has done, or why it was refused.
type Message struct {
	Text    string
	Tone    wire.Tone
	Details string // for Copy details
	Retry   *Act
}

// BarInput is what decides about the bar.
type BarInput struct {
	Link    Link
	Since   time.Time
	Cause   string
	Loaded  time.Time // when the page on the screen was loaded, zero = never
	Stopped *wire.Stop
	Message *Message
}

const clockForm = "15:04"

// BarOf returns the bar, nil if there is nothing to say. One at a time: what the user has just done
// comes first unless the Mac cannot be reached.
func BarOf(in BarInput) *Bar {
	seen := ""
	if !in.Loaded.IsZero() {
		seen = " What you see is from " + in.Loaded.Format(clockForm) + "."
	}
	since := ""
	if !in.Since.IsZero() {
		since = " since " + in.Since.Format(clockForm)
	}
	setup := Button{ID: "bar_setup", Text: "Run setup", Act: Act{Name: ActSetup}, Primary: true, Offline: true}
	update := Button{ID: "bar_update", Text: "Update the Mac…", Act: Act{Name: ActMacUpdate}, Primary: true, Offline: true}
	switch in.Link {
	case Offline:
		return &Bar{Quiet: true, Title: "The Mac is not reachable" + since + ".", Text: strings.TrimSpace(seen),
			Buttons: []Button{{ID: "bar_reconnect", Text: "Reconnect now", Act: Act{Name: ActReconnect}, Offline: true}}}
	case DaemonDown:
		update.Primary = false
		return &Bar{Tone: wire.ToneCritical, Title: "TidySafe is not running on the Mac.",
			Text: strings.TrimSpace(seen + " Update the Mac… repairs it."), Buttons: []Button{update}}
	case Blocked, Broken:
		title := "This PC cannot sign in to the Mac."
		if in.Link == Blocked {
			title = "TidySafe does not connect."
		}
		return &Bar{Tone: wire.ToneCritical, Title: title, Text: in.Cause, Buttons: []Button{setup}}
	case MacOlder:
		return &Bar{Tone: wire.ToneWarning, Title: "TidySafe on the Mac is older than this app.", Buttons: []Button{update}}
	case MacNewer:
		return &Bar{Tone: wire.ToneWarning, Title: "This app is older than TidySafe on the Mac.", Text: "Use the newer tidysafe-pc.exe."}
	}
	if m := in.Message; m != nil {
		b := &Bar{Tone: m.Tone, Text: m.Text}
		if b.Tone == wire.ToneNone {
			b.Tone = wire.ToneOK
		}
		if m.Retry != nil {
			b.Buttons = append(b.Buttons, Button{ID: "bar_retry", Text: "Try again", Act: *m.Retry})
		}
		if m.Details != "" {
			b.Buttons = append(b.Buttons, Button{ID: "bar_details", Text: "Copy details", Act: Act{Name: ActCopy, Arg: m.Details}, Offline: true})
		}
		b.Buttons = append(b.Buttons, Button{ID: "bar_close", Text: "×", Tip: "Close", Act: Act{Name: ActCloseBar}, Offline: true})
		return b
	}
	if s := in.Stopped; s != nil {
		return &Bar{Tone: wire.ToneCritical, Title: s.Text, Tip: s.Code,
			Text: strings.TrimSpace(s.Why + " Resume on the Mac with “tidysafe resume”.")}
	}
	return nil
}

// Middle is the page while nothing was loaded yet: the state in words.
func Middle(l Link) string {
	switch l {
	case Up:
		return "Loading…"
	case Connecting:
		return "Connecting to the Mac…"
	}
	return "Nothing was loaded yet."
}

// pager is the line under a list; to turns a page.
func pager(id string, at wire.Pages, total string, right ...Button) []Block {
	r := Row{ID: id, Right: right}
	if at.Pages > 1 {
		r.Items = append(r.Items, Button{ID: id + "_prev", Text: "‹ Previous", Link: true, Disabled: at.Page <= 1, Act: Act{Name: ActPage, Arg: fmt.Sprintf("%s:%d", id, at.Page-1)}})
	}
	text := total
	if at.Pages > 1 {
		text = fmt.Sprintf("Page %d/%d", at.Page, at.Pages)
		if total != "" {
			text += " · " + total
		}
	}
	if text != "" {
		r.Items = append(r.Items, Button{ID: id + "_at", Text: text, Label: true})
	}
	if at.Pages > 1 {
		r.Items = append(r.Items, Button{ID: id + "_next", Text: "Next ›", Link: true, Disabled: at.Page >= at.Pages, Act: Act{Name: ActPage, Arg: fmt.Sprintf("%s:%d", id, at.Page+1)}})
	}
	if len(r.Items)+len(r.Right) == 0 {
		return nil
	}
	return []Block{r}
}

// ActPage turns the page of a list: Arg is "<list>:<page>".
const ActPage = "page"

// plural returns "1 change", "3 changes".
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// open marks a value with parts that are not known yet.
func open(s string) wire.Tone {
	if strings.Contains(s, "‹") {
		return wire.ToneWarning
	}
	return wire.ToneNone
}

// rowButtons act on the selected row of a table.
func rowButtons(id string, sel *Line, first ...Button) Row {
	r := Row{ID: id + "_do", Items: first}
	o := Button{ID: id + "_open", Text: "Open", Disabled: true}
	f := Button{ID: id + "_folder", Text: "Open folder", Disabled: true, Tip: "Show the document in Explorer", Offline: true}
	c := Button{ID: id + "_copy", Text: "Copy folder", Disabled: true, Offline: true}
	if sel != nil {
		if sel.Open != nil {
			o.Disabled, o.Act = false, *sel.Open
		}
		if m := RowMenu(*sel); len(m) > 1 {
			for _, b := range m {
				switch b.ID {
				case "folder":
					f.Disabled, f.Act = b.Disabled, b.Act
				case "copy_folder":
					c.Disabled, c.Act = b.Disabled, b.Act
				}
			}
		}
	}
	r.Items = append(r.Items, o, f, c)
	return r
}

// CanOpenFolder reports whether the document is there, and the Mac says how the PC sees the archive (§18.7).
func CanOpenFolder(p *wire.Place) bool { return p != nil && p.Exists && p.Root != "" }

// RowMenu is the context menu of a row (§18.5).
func RowMenu(l Line) []Button {
	var out []Button
	if l.Open != nil {
		out = append(out, Button{ID: "open", Text: "Open", Act: *l.Open})
	}
	if p := l.Place; p != nil && p.Folder != "" {
		folder, _, _ := cutLast(p.Full, p.File)
		out = append(out,
			Button{ID: "folder", Text: "Open folder", Act: Act{Name: ActOpenFolder, Arg: p.Full, Root: p.Root}, Disabled: !CanOpenFolder(p)},
			Button{ID: "copy_folder", Text: "Copy folder", Act: Act{Name: ActCopy, Arg: folder}},
			Button{ID: "copy_name", Text: "Copy file name", Act: Act{Name: ActCopy, Arg: p.File}},
			Button{ID: "copy_path", Text: "Copy full path", Act: Act{Name: ActCopy, Arg: p.Full}})
	}
	return out
}

// cutLast splits a full path before the file name.
func cutLast(full, file string) (folder, name string, ok bool) {
	f, ok := strings.CutSuffix(full, file)
	if !ok || file == "" {
		return full, "", false
	}
	return strings.TrimRight(f, `/\`), file, true
}

func find(rows []Line, key string) *Line {
	for i := range rows {
		if rows[i].Key == key {
			return &rows[i]
		}
	}
	return nil
}
