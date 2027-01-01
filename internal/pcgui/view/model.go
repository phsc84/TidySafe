// Package view turns the answers of the Mac and the user's input into what each page of the window
// shows (SPEC-gui §18.2). It is pure: no Windows, no I/O, no clock. pcgui draws the result and brings
// back the actions; it decides nothing.
package view

import "github.com/phsc84/tidysafe/internal/wire"

// Page is one page of the window.
type Page struct {
	Title, Desc string
	Crumbs      []Crumb // what stands before the title in the breadcrumb
	Walk        *Walk   // Previous, n of m, Next
	Focus       string  // the control that gets the focus when the page opens
	CtrlEnter   string  // the button of Ctrl+Enter
	Blocks      []Block
}

// Crumb is a place above the page.
type Crumb struct {
	Text string
	To   wire.Target
}

// Walk goes through the waiting documents.
type Walk struct {
	Prev, Next *wire.Target
	Text       string
}

// Act is what a control asks for. The name decides; the rest are its arguments.
type Act struct {
	Name string
	To   *wire.Target
	Arg  string
	Root string
}

// Actions every page knows. The others stand beside the page that handles them.
const (
	ActGo         = "go"          // To
	ActCopy       = "copy"        // Arg
	ActOpenFolder = "open_folder" // Arg: the full path, Root: the folder of the archive
	ActReload     = "reload"
	ActReconnect  = "reconnect"
	ActSetup      = "setup"
	ActMacUpdate  = "mac_update"
	ActCloseBar   = "close_bar"
	ActFold       = "fold" // Arg: the fold's ID
)

// Go leads to a place in the window.
func Go(t wire.Target) Act { return Act{Name: ActGo, To: &t} }

// Block is a part of a page. IDs are unique on a page; a page with the same blocks and IDs is changed
// in place, so that what the user types or has selected stays.
type Block interface{ block() }

// Style is how a text looks.
type Style int

const (
	Body Style = iota
	Small
	Strong
	Mono
)

// Text is a paragraph. With a tone it has a sign in front.
type Text struct {
	ID    string
	Text  string
	Style Style
	Tone  wire.Tone
	Quiet bool // secondary color
}

// Card is a framed part with a title.
type Card struct {
	ID     string
	Title  string
	Count  int // beside the title, 0 = none
	Quiet  string
	Blocks []Block
}

// Fact is a line of Facts.
type Fact struct {
	Name, Text string
	Tone       wire.Tone
	Strong     bool
	Buttons    []Button // after the text, in link style
}

// Facts are names and values in two columns.
type Facts struct {
	ID   string
	Rows []Fact
}

// Button is a push button, or in link style a place in the window. Label makes it a plain text.
type Button struct {
	ID       string
	Text     string
	Tip      string
	Act      Act
	Primary  bool
	Disabled bool
	Link     bool
	Label    bool
	Offline  bool // works without the Mac
}

// Row is a line of buttons and texts; those of Right stand at the right edge.
type Row struct {
	ID    string
	Items []Button
	Right []Button
}

// Kind of a field.
type Kind int

const (
	Edit    Kind = iota
	Choice       // a drop-down list
	Check        // a check box; Value is "" or "1"
	Date         // an edit field with a calendar
	Suggest      // an edit field with a list below it
	Fixed        // only shown
)

// Field is something to fill in. Its value is what the window keeps for it; a change comes back as
// input (ID, value).
type Field struct {
	ID       string
	Label    string
	Kind     Kind
	Value    string
	Cue      string
	Options  []wire.Option // Choice
	Suggest  []string
	Error    string
	Note     string
	Disabled bool
	Tip      string
	Width    int       // in DIPs, 0 = the whole line
	Weight   int       // in a line with other fields
	Max      int       // characters
	Whole    bool      // a check box over the whole line, without the column of the labels
	Tone     wire.Tone // Fixed
	Mark     Mark      // the sign beside the label, shown while Framed
	Framed   bool
}

// Form are fields below each other, labels at the left.
type Form struct {
	ID     string
	Fields []Field
}

// Filters are fields beside each other, labels in front, with buttons at the end.
type Filters struct {
	ID    string
	Lines [][]Field
	Clear *Button
}

// Fold is a part that opens and closes.
type Fold struct {
	ID, Title string
	Open      bool
	Blocks    []Block
}

// Column of a table. Fill shares the width the others leave.
type Column struct {
	ID, Title string
	Width     int // in DIPs
	Fill      int
	Right     bool
	Sort      string // the Mac's name for it; "" = not sortable
}

// Cell is a value in a table.
type Cell struct {
	Text   string
	Tip    string // if it says more than the text
	Tone   wire.Tone
	Strong bool
	Quiet  bool
}

// Line is a row of a table.
type Line struct {
	Key       string
	Cells     []Cell
	Open      *Act
	Place     *wire.Place
	Checkable bool
	Checked   bool
}

// Table is a list. Fill makes it as high as the window allows; otherwise it shows its rows, at most
// Max of them at once.
type Table struct {
	ID, Name string
	Columns  []Column
	Rows     []Line
	Sort     string // the column it is sorted by
	Desc     bool
	Checks   bool
	Fill     bool
	Max      int
	Selected string // key
	NoOpen   bool   // rows lead nowhere
}

// Images are the pages of a document, below each other.
type Images struct {
	ID     string
	Paths  []string // of the API
	More   string
	Frames []Frame
}

// Split puts two columns beside each other; Left gets Share percent. A window that is too narrow
// shows them below each other.
type Split struct {
	Left, Right []Block
	Share       int
}

// Editor is a text of many lines.
type Editor struct {
	ID       string
	Value    string
	ReadOnly bool
	Lines    int
}

func (Text) block()    {}
func (Card) block()    {}
func (Facts) block()   {}
func (Row) block()     {}
func (Form) block()    {}
func (Filters) block() {}
func (Fold) block()    {}
func (Table) block()   {}
func (Images) block()  {}
func (Split) block()   {}
func (Editor) block()  {}

// Walkthrough calls f for every block of the page, outer ones first.
func Walkthrough(blocks []Block, f func(Block)) {
	for _, b := range blocks {
		f(b)
		switch b := b.(type) {
		case Card:
			Walkthrough(b.Blocks, f)
		case Fold:
			if b.Open {
				Walkthrough(b.Blocks, f)
			}
		case Split:
			Walkthrough(b.Left, f)
			Walkthrough(b.Right, f)
		}
	}
}

// ButtonsOf returns all buttons of a page.
func ButtonsOf(blocks []Block) []Button {
	var out []Button
	Walkthrough(blocks, func(b Block) {
		switch b := b.(type) {
		case Row:
			out = append(append(out, b.Items...), b.Right...)
		case Facts:
			for _, r := range b.Rows {
				out = append(out, r.Buttons...)
			}
		case Filters:
			if b.Clear != nil {
				out = append(out, *b.Clear)
			}
		}
	})
	return out
}
