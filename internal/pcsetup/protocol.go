package pcsetup

import (
	"bytes"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The installer's lines for the window (SPEC-pc §20.3.2, C136): "@NONCE", then fields separated by a
// tab. Everything else is raw output for Details. The parser has no I/O and trusts nothing it reads.

// ProtocolVersion is the version of the protocol this app understands.
const ProtocolVersion = "1"

// Limits of the parser.
const (
	maxLine    = 4 << 10
	maxDetails = 4 << 20
)

// InstallStep is one step of an installation.
type InstallStep struct{ ID, Title string }

// InstallSteps are the steps of install.sh in their order (§20.3.2); a test compares them with the script.
var InstallSteps = []InstallStep{
	{"prepare", "Prepare the Mac"},
	{"program", "Install TidySafe"},
	{"access", "Give access to your documents"},
	{"verify", "Check the access"},
	{"protect", "Firewall and access for this PC"},
	{"model", "Start the language model"},
	{"start", "Start TidySafe"},
	{"pc", "Connect this PC"},
}

// UninstallSteps are the steps of uninstall.sh for everything, RevokeSteps the one for a single PC (§20.3.3).
var (
	UninstallSteps = []InstallStep{
		{"stop", "Stop TidySafe"},
		{"documents", "Keep your documents"},
		{"archive", "Take back the access to the archive"},
		{"llm", "Remove the language model"},
		{"system", "Remove the program and its users"},
		{"files", "Delete settings, keys and history"},
		{"check", "Check that nothing is left"},
	}
	RevokeSteps = []InstallStep{{"revoke", "Take away the access of this PC"}}
)

// EventKind is the type of a line for the window.
type EventKind string

const (
	EventHello EventKind = "hello"
	EventPlan  EventKind = "plan"
	EventAsk   EventKind = "ask"
	EventStep  EventKind = "step"
	EventOK    EventKind = "ok"
	EventWarn  EventKind = "warn"
	EventInfo  EventKind = "info"
	EventKept  EventKind = "kept"
	EventTodo  EventKind = "todo"
	EventStop  EventKind = "stop"
	EventDone  EventKind = "done"
)

// fieldsOf is how many fields a line of each type has at least.
var fieldsOf = map[EventKind]int{EventHello: 1, EventPlan: 2, EventAsk: 1, EventStep: 1, EventOK: 1, EventWarn: 1, EventInfo: 1, EventKept: 1, EventTodo: 1, EventStop: 2, EventDone: 2}

// Event is one line for the window. The fields are cleaned text.
type Event struct {
	Kind   EventKind
	Fields []string
}

// Parser splits the output of the installer into events and details.
type Parser struct {
	prefix string // "@NONCE\t"

	line    []byte
	skip    bool // the rest of an overlong line
	details []byte
	cut     bool // the oldest lines of details are gone
}

// NewParser returns a parser for a run with nonce.
func NewParser(nonce string) *Parser { return &Parser{prefix: "@" + nonce + "\t"} }

// Write takes the next part of the output, split anywhere, and returns the events it completed.
func (p *Parser) Write(b []byte) []Event {
	var out []Event
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		part, end := b, i >= 0
		if end {
			part, b = b[:i], b[i+1:]
		} else {
			b = nil
		}
		if !p.skip {
			room := maxLine - len(p.line)
			if len(part) > room {
				part, p.skip = part[:room], true
			}
			p.line = append(p.line, part...)
		}
		if end {
			out = p.finish(out)
		}
	}
	return out
}

// Close takes a last line without an end.
func (p *Parser) Close() []Event {
	if len(p.line) == 0 {
		return nil
	}
	return p.finish(nil)
}

func (p *Parser) finish(out []Event) []Event {
	line, long := string(p.line), p.skip
	p.line, p.skip = p.line[:0], false
	line = strings.TrimSuffix(line, "\r")
	if rest, ok := strings.CutPrefix(line, p.prefix); ok && !long {
		f := strings.Split(rest, "\t")
		e := Event{Kind: EventKind(f[0])}
		for _, x := range f[1:] {
			e.Fields = append(e.Fields, CleanText(x))
		}
		if n, known := fieldsOf[e.Kind]; known && len(e.Fields) >= n {
			p.note(e)
			return append(out, e)
		}
		return out // unknown lines are ignored
	}
	// A progress bar rewrites its line with \r: only the last state counts.
	if i := strings.LastIndexByte(line, '\r'); i >= 0 {
		line = line[i+1:]
	}
	p.add(CleanText(line))
	return out
}

// note writes the events that belong to the story into the details.
func (p *Parser) note(e Event) {
	switch e.Kind {
	case EventStep:
		p.add("")
		title := e.Fields[0]
		for _, s := range slices.Concat(InstallSteps, UninstallSteps, RevokeSteps) {
			if s.ID == title {
				title = s.Title
			}
		}
		p.add("== " + title)
	case EventOK:
		p.add("  ok: " + e.Fields[0])
	case EventWarn:
		p.add("  WARNING: " + e.Fields[0])
	case EventKept:
		p.add("  kept: " + e.Fields[0])
	case EventTodo:
		p.add("  you can do: " + e.Fields[0])
	case EventStop:
		p.add("STOPPED: " + e.Fields[1])
	}
}

func (p *Parser) add(line string) {
	if line == "" && (len(p.details) == 0 || bytes.HasSuffix(p.details, []byte("\n\n"))) {
		return
	}
	p.details = append(append(p.details, line...), '\n')
	if len(p.details) > maxDetails {
		keep := p.details[len(p.details)-maxDetails*3/4:]
		if i := bytes.IndexByte(keep, '\n'); i >= 0 {
			keep = keep[i+1:]
		}
		p.details, p.cut = append([]byte(nil), keep...), true
	}
}

// Details is the output for the user to read or copy.
func (p *Parser) Details() string {
	if p.cut {
		return "(earlier lines are gone)\n" + string(p.details)
	}
	return string(p.details)
}

// CleanText makes text from the Mac safe to show: no ANSI sequences, no control characters, none that
// change the writing direction.
func CleanText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == 0x1b:
			i += escapeLen(s[i:])
			continue
		case r == '\t':
			b.WriteByte(' ')
		case r == utf8.RuneError && n == 1:
			b.WriteRune(utf8.RuneError)
		case unicode.IsControl(r), r == 0x2028, r == 0x2029, isBidi(r):
		default:
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

func isBidi(r rune) bool {
	return r == 0x061c || r == 0x200e || r == 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}

// escapeLen is the length of the escape sequence at the start of s.
func escapeLen(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	switch s[1] {
	case '[': // CSI: until a byte from @ to ~
		for i := 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7e {
				return i + 1
			}
		}
		return len(s)
	case ']': // OSC: until BEL or ESC \
		for i := 2; i < len(s); i++ {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
		}
		return len(s)
	}
	return 2
}
