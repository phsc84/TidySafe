package pcsetup

import (
	"context"
	"errors"
)

// ErrCancelled says that the user closed the page or pressed Cancel.
var ErrCancelled = errors.New("cancelled")

// UI is what a maintenance run shows and asks (§20.3.1, C136): the maintenance window in the
// program, a script in tests. Each call shows one page and returns when the user has answered.
type UI interface {
	// Password asks for a password; the caller clears the bytes.
	Password(ctx context.Context, p PasswordPage) ([]byte, error)
	// Choose shows text and buttons and returns the index of the button.
	Choose(ctx context.Context, p ChoicePage) (int, error)
	// Overview shows what an installation would do; nil means Install.
	Overview(ctx context.Context, p OverviewPage) error
	// Progress shows the steps of a run until the next page.
	Progress(p ProgressPage) Progress
	// Form asks for values. It returns them by the ID of the field; a box that is ticked is "yes".
	Form(ctx context.Context, p FormPage) (map[string]string, error)
	// Edit shows a text to edit until Save has answered Done; ErrCancelled if the user closed it. Check,
	// Save and Load are called in Edit and may show other pages: the text stays.
	Edit(ctx context.Context, p EditPage) error
	// Result shows how the run ended.
	Result(ctx context.Context, p ResultPage) (Action, error)
}

// PasswordPage asks for a password.
type PasswordPage struct {
	Title, Text string
	Facts       []Fact // e.g. Mac, User
	Label       string // of the field
	Note        string // below the field
	Problem     string // why it is asked again
	Button      string
}

// Fact is a name with its value.
type Fact struct{ Name, Value string }

// BlockKind is how a part of a page's text looks.
type BlockKind int

const (
	BlockText    BlockKind = iota
	BlockWarning           // with the warning sign
	BlockStep              // a numbered step
	BlockCode              // monospaced, with Copy
	BlockFact              // Name and Text
	BlockBullet            // an item of a list
	BlockMono              // monospaced, on lines of its own
)

// Block is a part of a page's text.
type Block struct {
	Kind BlockKind
	Name string // BlockFact
	Text string
}

// ChoicePage shows text and asks for a button.
type ChoicePage struct {
	Title   string
	Blocks  []Block
	Buttons []string // from left to right
	// Primary is the index of the primary button, which Enter presses; -1: none, and Enter does
	// nothing until the user has moved to a button.
	Primary int
	// Cancel is the index of the button that Esc and the close button stand for; -1: none, they end the
	// run (ErrCancelled).
	Cancel int
}

// FormPage asks for values.
type FormPage struct {
	Title, Text string
	Blocks      []Block
	Fields      []FormField
	Note        string // below the fields
	Button      string
	// Careful: Enter does nothing until the user has moved to a button.
	Careful bool
}

// FormField is a text field or, with Box, a check box.
type FormField struct {
	ID, Label string
	Value     string // "yes" for a box that is ticked
	Hint      string // below the field
	Box       bool
	// Check says what is wrong with a value, "" if nothing. The button works only without problems.
	Check func(value string) string
}

// EditPage is a text to edit.
type EditPage struct {
	Title, Text string
	Above       string // directly above the text
	Content     string
	Button      string // Save or Next
	Check       func(ctx context.Context, text string) EditAnswer
	Save        func(ctx context.Context, text string) EditAnswer
	// Load reads the text again after a conflict; nil: there is no such button.
	Load func(ctx context.Context) (string, EditAnswer)
	// Stay: Save keeps the editor open, and closing it with changes asks whether to save them.
	Stay bool
}

// Problem is something wrong with an edited text; Line is 0 if it belongs to no line.
type Problem struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// EditAnswer is what Check, Save and Load found.
type EditAnswer struct {
	Done     bool // the editor closes
	Saved    bool // of Save: the text is on the Mac, and the editor stays open
	Problems []Problem
	Text     string
	Good     bool   // Text is good news
	Warn     bool   // Text is a warning
	Above    string // the new text directly above the edited one, "": as it was
	Conflict bool   // changed meanwhile: Load again is offered
	Loaded   bool   // of Load: the text is new
}

// OverviewPage is what an installation would do (§20.3.1).
type OverviewPage struct {
	Title   string
	Facts   []Fact   // the versions
	Warning string   // e.g. an older app
	New     []string // what changes
	Same    []string // already set up, only checked
	Names   []string // from the settings
	Notes   []string // warnings of the Mac
	Text    string   // below
	Button  string
	Careful bool // the button is not the primary one, and Enter does nothing until the user has moved to it
}

// ProgressPage starts a run's progress.
type ProgressPage struct {
	Title string
	Steps []InstallStep
	// Groups are headings, by the ID of the step below them.
	Groups map[string]string
	// Stop is called on the window's thread once the user has confirmed Stop; nil: no Stop button.
	Stop func()
	// StopText is what the question before Stop says.
	StopText string
	// StopTitle is that question; "" = Stop the installation?
	StopTitle string
	// Details returns the raw output; nil: none.
	Details func() string
}

// Progress is a progress page that is open. Its methods may be called from any goroutine.
type Progress interface {
	Begin(id string) // the step before is done; a step that begins again starts afresh
	OK(text string)  // belongs to the running step
	Warn(text string)
	Info(text string) // beside the running step
	End()             // the running step is done, the next one has not begun
	Fail()            // the running step failed
	Done()            // all steps are done
}

// ResultKind is how a run ended.
type ResultKind int

const (
	ResultDone       ResultKind = iota // everything as wanted
	ResultNotes                        // done, with warnings
	ResultUnchanged                    // refused before anything changed
	ResultIncomplete                   // stopped on the way
	ResultLost                         // the connection was lost
)

// ResultPage says how a run ended.
type ResultPage struct {
	Kind    ResultKind
	Title   string
	Done    []string // what works now, each with a check mark (C142)
	Text    []string // paragraphs; the first one has the sign of Kind
	Notes   []string // warnings with what to do
	Kept    []string // what stays on purpose (§20.3.3)
	Todo    []string // numbered steps the user can do
	Save    string   // the page as text, for Save as text…; "" = no such button
	Details string   // for Copy details
	Again   string   // text of the button that runs it again; "" = none
	Close   string   // text of the other button; "" = Close
	Open    bool     // Open TidySafe instead of Close
	Track   *Track   // the steps of the run; nil: none
}

// Track is the list of steps of a run that has ended (C140); the result stands below it (C142).
type Track struct {
	Title  string // of the run
	Steps  []InstallStep
	Groups map[string]string
	// Show repeats what happened.
	Show func(p Progress)
}

// Action is what the user chose on the result page.
type Action int

const (
	ActionClose Action = iota
	ActionAgain
	ActionOpen
)
