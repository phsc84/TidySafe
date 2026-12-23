package pcsetup

import (
	"context"
	"errors"
)

// ErrCancelled: the user closed the page or pressed Cancel.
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
	// Cancel is the index of the button that Esc and the close button stand for.
	Cancel int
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
	Careful bool // the button is not the primary one
}

// ProgressPage starts a run's progress.
type ProgressPage struct {
	Title string
	Steps []InstallStep
	// Stop is called on the window's thread once the user has confirmed Stop; nil: no Stop button.
	Stop func()
	// StopText is what the question before Stop says.
	StopText string
	// Details returns the raw output; nil: none.
	Details func() string
}

// Progress is a progress page that is open. Its methods may be called from any goroutine.
type Progress interface {
	Begin(id string) // the step before is done
	OK(text string)  // belongs to the running step
	Warn(text string)
	Info(text string) // beside the running step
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
	Text    []string // paragraphs
	Notes   []string // warnings with what to do
	Details string   // for Copy details
	Again   string   // text of the button that runs it again; "" = none
	Open    bool     // Open TidySafe instead of Close
}

// Action is what the user chose on the result page.
type Action int

const (
	ActionClose Action = iota
	ActionAgain
	ActionOpen
)
