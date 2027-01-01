// Package control is the daemon's Unix control socket (SPEC §17.1): NDJSON, one request per
// connection, at most 512 KiB, peer UID checked against control.allowed_uids. The server only
// parses, authorizes and validates; it submits commands to a Handler, which the pipeline
// implements by queueing them for the worker (§5.2). control never calls the executor (§5.1).
package control

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxRequestBytes is the request size limit (§17.1): rules_save carries the whole rules.yaml (C132).
const MaxRequestBytes = 512 << 10

// Error codes (§17.1). not_implemented: a command this version does not know.
const (
	CodeBadRequest     = "bad_request"
	CodeForbidden      = "forbidden"
	CodeNotFound       = "not_found"
	CodeConflict       = "conflict"
	CodeHalted         = "halted"
	CodeKillSwitch     = "kill_switch"
	CodeBusy           = "busy"
	CodeTimeout        = "timeout"
	CodeInternal       = "internal"
	CodeNotImplemented = "not_implemented"
)

// Error is a protocol error. Messages contain codes and identifiers only, never document content.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Errorf builds a protocol error.
func Errorf(code, format string, a ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, a...)}
}

// Request is one line sent by the client.
type Request struct {
	ID   string          `json:"id"`
	Cmd  string          `json:"cmd"`
	Args json.RawMessage `json:"args,omitempty"`
}

// Response is the daemon's answer line.
type Response struct {
	ID     string          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Peer identifies the connecting process (LOCAL_PEERCRED).
type Peer struct {
	UID int
}

// ActorID is the journal actor_id of a user command from this peer (§15.1).
func (p Peer) ActorID() string { return fmt.Sprintf("uid:%d", p.UID) }

// Command is a validated request handed to the Handler. Args holds the typed arguments
// (a pointer to one of the *Args structs below, or nil for commands without arguments).
type Command struct {
	ID   string
	Name string
	Args any
	Peer Peer
}

// Arguments of the commands of §17.1. Decoding is strict: unknown keys are bad_request.
type (
	RunOnceArgs struct {
		DryRun bool `json:"dry_run"`
	}
	UndoArgs struct {
		Target string `json:"target"` // seq or file_id
	}
	RetryArgs struct {
		FileID string `json:"file_id"`
	}
	IndexArchiveArgs struct {
		Limit int    `json:"limit"`           // hash at most this many new files (0 = all)
		Rekey bool   `json:"rekey,omitempty"` // recompute IBAN sender keys
		After string `json:"after,omitempty"` // continue after this path (next of the last answer)
	}
	EvalArchiveArgs struct {
		From  int    `json:"from,omitempty"`  // only documents dated in this year or later
		After string `json:"after,omitempty"` // continue after this file_id (next of the last answer)
		// C263
		LLM    bool `json:"llm,omitempty"`    // ask the language model too
		Sample int  `json:"sample,omitempty"` // only every n-th document
		List   bool `json:"list,omitempty"`   // name the documents that are not right
	}
	RulesSaveArgs struct {
		Text    string `json:"text"`
		Version string `json:"version"` // of the file the edit started from
	}
	ResolveArgs struct {
		ReviewID string          `json:"review_id"`
		Action   string          `json:"action"`
		Values   json.RawMessage `json:"values,omitempty"`
		Version  int64           `json:"version"`
	}
	IngestHelloArgs struct {
		Version  string `json:"version"`
		SourceOK bool   `json:"source_ok"` // the agent can read ingest.source
	}
	IngestIntentArgs struct {
		SrcName string `json:"src_name"`
		Size    int64  `json:"size"`
		FileID  string `json:"file_id"`
		DstName string `json:"dst_name"`
	}
	IngestResultArgs struct {
		IntentSeq int64  `json:"intent_seq"`
		Status    string `json:"status"`
		DstName   string `json:"dst_name,omitempty"`
		DonePath  string `json:"done_path,omitempty"` // relative to ingest.source
		Error     string `json:"error,omitempty"`     // a short code
	}
	IngestDeferredArgs struct {
		SrcName string `json:"src_name"`
		Reason  string `json:"reason"`
	}
	// IngestDiscardedArgs say what became of an uploaded original the daemon named (C143).
	IngestDiscardedArgs struct {
		DonePath string `json:"done_path"`
		Status   string `json:"status"`
	}
	IngestHeartbeatArgs struct {
		Pending       int  `json:"pending"`
		NotDownloaded int  `json:"not_downloaded"`
		Left          int  `json:"left,omitempty"`    // uploads the agent does not take over (C223)
		Blocked       bool `json:"blocked,omitempty"` // the agent cannot take over anything
	}
	// IngestWaitArgs say how long the agent waits for its next look, unless the user asks for one (C236).
	IngestWaitArgs struct {
		MaxMS int64 `json:"max_ms"`
	}
)

// MaxIngestWait is the longest wait of one ingest_wait, well below HandlerTimeout.
const MaxIngestWait = 30 * time.Second

// Statuses of ingest_result (§15.5).
const (
	IngestOK                 = "ok"
	IngestDuplicateSkipped   = "duplicate_skipped"
	IngestContentChanged     = "content_changed"
	IngestFailed             = "failed"
	IngestRecoveredOK        = "recovered_ok"
	IngestRecoveredNotCopied = "recovered_not_copied"
)

// Reasons of ingest_deferred (§15.5).
const (
	IngestNotDownloaded = "not_downloaded"
	IngestNotStable     = "not_stable"
	IngestTooLarge      = "too_large"
	IngestUnsupported   = "unsupported"
)

// Statuses of ingest_discarded (§15.5).
const (
	DiscardTrashed = "trashed"
	DiscardMissing = "missing" // the user has removed or moved it
	DiscardChanged = "changed" // another file has its name now
	DiscardFailed  = "failed"  // tried again later
)

// Answers to the ingest agent (§17.1, §22.4.3).
type (
	IngestHelloResult struct {
		Open   []IngestOpen `json:"open"` // intents without a result, oldest first
		Config IngestConfig `json:"config"`
	}
	// IngestOpen is an ingest_intent without ingest_result.
	IngestOpen struct {
		IntentSeq int64  `json:"intent_seq"`
		SrcName   string `json:"src_name"`
		DstName   string `json:"dst_name"`
		Size      int64  `json:"size"`
		FileID    string `json:"file_id"`
		Duplicate bool   `json:"duplicate"` // known when the intent was journaled: nothing was to be copied
		Known     bool   `json:"known"`     // TidySafe has a file with this content now
	}
	// IngestConfig is what daemon and agent must agree on. The agent works with its own policy
	// and compares; it never takes a path from the daemon.
	IngestConfig struct {
		Inbox      string `json:"inbox"`
		Source     string `json:"source"`
		DoneSubdir string `json:"done_subdir"`
	}
	IngestIntentResult struct {
		Accepted  bool  `json:"accepted"`
		IntentSeq int64 `json:"intent_seq"`
		Known     bool  `json:"known"`
	}
	IngestHeartbeatResult struct {
		Hello bool `json:"hello"` // the daemon does not know the agent (restart, changed policy): say hello
		// Discard are the originals of documents the user has deleted or taken back (C143).
		Discard []IngestDiscard `json:"discard,omitempty"`
	}
	IngestWaitResult struct {
		Look bool `json:"look"` // the user asks for a look now
	}
	// IngestDiscard is one original, relative to ingest.source, with the content it must have.
	IngestDiscard struct {
		DonePath string `json:"done_path"`
		FileID   string `json:"file_id"`
	}
)

var (
	errorCodeRE = regexp.MustCompile(`^[a-z_]{0,32}$`)
	versionRE   = regexp.MustCompile(`^[A-Za-z0-9._+-]{0,64}$`)
)

// validFileName accepts one path segment of at most 1024 bytes.
func validFileName(s string) bool {
	return s != "" && s != "." && s != ".." && len(s) <= 1024 && utf8.ValidString(s) && !strings.ContainsAny(s, "/\x00")
}

var (
	fileIDRE   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	seqRE      = regexp.MustCompile(`^[1-9][0-9]{0,15}$`)
	reviewIDRE = regexp.MustCompile(`^rv-[0-9]{6}$`)
	idRE       = regexp.MustCompile(`^[A-Za-z0-9._:-]{0,64}$`)
)

// commandSpec describes one command: how to decode and validate its arguments.
type commandSpec struct {
	newArgs  func() any      // nil: the command takes no arguments
	validate func(any) error // optional
}

var commands = map[string]commandSpec{
	"status":     {},
	"reload":     {},
	"resume":     {},
	"reindex":    {},
	"rules_read": {},
	"rules_save": {newArgs: func() any { return &RulesSaveArgs{} }, validate: func(a any) error {
		if r := a.(*RulesSaveArgs); !fileIDRE.MatchString(r.Version) || !utf8.ValidString(r.Text) {
			return errors.New("text and version (64 lowercase hex characters) are required")
		}
		return nil
	}},
	"run_once": {newArgs: func() any { return &RunOnceArgs{} }},
	"undo": {newArgs: func() any { return &UndoArgs{} }, validate: func(a any) error {
		t := a.(*UndoArgs).Target
		if !seqRE.MatchString(t) && !fileIDRE.MatchString(t) {
			return errors.New("target must be a seq or a file_id")
		}
		return nil
	}},
	"retry": {newArgs: func() any { return &RetryArgs{} }, validate: func(a any) error {
		if !fileIDRE.MatchString(a.(*RetryArgs).FileID) {
			return errors.New("file_id must be 64 lowercase hex characters")
		}
		return nil
	}},
	"index_archive": {newArgs: func() any { return &IndexArchiveArgs{} }, validate: func(a any) error {
		if a.(*IndexArchiveArgs).Limit < 0 {
			return errors.New("limit must not be negative")
		}
		return nil
	}},
	"eval_archive": {newArgs: func() any { return &EvalArchiveArgs{} }, validate: func(a any) error {
		if e := a.(*EvalArchiveArgs); e.From < 0 || e.Sample < 0 || e.After != "" && !fileIDRE.MatchString(e.After) {
			return errors.New("from must be a year, sample a number and after a file_id")
		}
		return nil
	}},
	"resolve": {newArgs: func() any { return &ResolveArgs{} }, validate: func(a any) error {
		r := a.(*ResolveArgs)
		switch {
		case !reviewIDRE.MatchString(r.ReviewID):
			return errors.New("review_id must look like rv-000123")
		case r.Action != "approve" && r.Action != "file" && r.Action != "unfile" && r.Action != "reopen":
			return errors.New("action must be approve, file, unfile or reopen")
		case r.Version < 1:
			return errors.New("version is required")
		}
		return nil
	}},
	"ingest_hello": {newArgs: func() any { return &IngestHelloArgs{} }, validate: func(a any) error {
		if !versionRE.MatchString(a.(*IngestHelloArgs).Version) {
			return errors.New("invalid version")
		}
		return nil
	}},
	"ingest_intent": {newArgs: func() any { return &IngestIntentArgs{} }, validate: func(a any) error {
		r := a.(*IngestIntentArgs)
		if !fileIDRE.MatchString(r.FileID) || r.Size < 0 || !validFileName(r.SrcName) || !validFileName(r.DstName) {
			return errors.New("size, file_id and the file names src_name and dst_name are required")
		}
		return nil
	}},
	"ingest_result": {newArgs: func() any { return &IngestResultArgs{} }, validate: func(a any) error {
		r := a.(*IngestResultArgs)
		switch r.Status {
		case IngestOK, IngestDuplicateSkipped, IngestContentChanged, IngestFailed, IngestRecoveredOK, IngestRecoveredNotCopied:
		default:
			return errors.New("unknown status")
		}
		switch {
		case r.IntentSeq < 1:
			return errors.New("intent_seq is required")
		case r.DstName != "" && !validFileName(r.DstName):
			return errors.New("dst_name must be a file name")
		case len(r.DonePath) > 4096 || !utf8.ValidString(r.DonePath):
			return errors.New("invalid done_path")
		case !errorCodeRE.MatchString(r.Error):
			return errors.New("error must be a short code")
		}
		return nil
	}},
	"ingest_wait": {newArgs: func() any { return &IngestWaitArgs{} }, validate: func(a any) error {
		if ms := a.(*IngestWaitArgs).MaxMS; ms < 1 || ms > MaxIngestWait.Milliseconds() {
			return errors.New("max_ms must be from 1 to 30000")
		}
		return nil
	}},
	"ingest_deferred": {newArgs: func() any { return &IngestDeferredArgs{} }, validate: func(a any) error {
		r := a.(*IngestDeferredArgs)
		switch r.Reason {
		case IngestNotDownloaded, IngestNotStable, IngestTooLarge, IngestUnsupported:
		default:
			return errors.New("unknown reason")
		}
		if !validFileName(r.SrcName) {
			return errors.New("src_name must be a file name")
		}
		return nil
	}},
	"ingest_discarded": {newArgs: func() any { return &IngestDiscardedArgs{} }, validate: func(a any) error {
		r := a.(*IngestDiscardedArgs)
		switch r.Status {
		case DiscardTrashed, DiscardMissing, DiscardChanged, DiscardFailed:
		default:
			return errors.New("unknown status")
		}
		if r.DonePath == "" || len(r.DonePath) > 4096 || !utf8.ValidString(r.DonePath) {
			return errors.New("invalid done_path")
		}
		return nil
	}},
	"ingest_heartbeat": {newArgs: func() any { return &IngestHeartbeatArgs{} }, validate: func(a any) error {
		if r := a.(*IngestHeartbeatArgs); r.Pending < 0 || r.NotDownloaded < 0 || r.Left < 0 {
			return errors.New("counts must not be negative")
		}
		return nil
	}},
}

// decodeRequest parses and validates one request line.
func decodeRequest(line []byte) (Command, *Error) {
	var req Request
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return Command{}, Errorf(CodeBadRequest, "invalid request: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) { // More would overlook a closing bracket
		return Command{ID: req.ID}, Errorf(CodeBadRequest, "one request per connection")
	}
	if !idRE.MatchString(req.ID) {
		return Command{}, Errorf(CodeBadRequest, "invalid id")
	}
	spec, ok := commands[req.Cmd]
	if !ok {
		return Command{ID: req.ID}, Errorf(CodeBadRequest, "unknown command %q", req.Cmd)
	}
	cmd := Command{ID: req.ID, Name: req.Cmd}
	hasArgs := len(req.Args) > 0 && !bytes.Equal(req.Args, []byte("null")) && !bytes.Equal(bytes.TrimSpace(req.Args), []byte("{}"))
	if spec.newArgs == nil {
		if hasArgs {
			return cmd, Errorf(CodeBadRequest, "%s takes no arguments", req.Cmd)
		}
		return cmd, nil
	}
	args := spec.newArgs()
	if len(req.Args) > 0 {
		ad := json.NewDecoder(bytes.NewReader(req.Args))
		ad.DisallowUnknownFields()
		if err := ad.Decode(args); err != nil {
			return cmd, Errorf(CodeBadRequest, "%s: invalid args: %v", req.Cmd, err)
		}
	}
	if spec.validate != nil {
		if err := spec.validate(args); err != nil {
			return cmd, Errorf(CodeBadRequest, "%s: %v", req.Cmd, err)
		}
	}
	cmd.Args = args
	return cmd, nil
}
