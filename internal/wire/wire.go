// Package wire holds the types of the API between the daemon and the PC app (SPEC-gui §18.3). It is
// the only package both programs share besides version. It is pure: no I/O and no logic beyond
// checking the form of IDs.
package wire

import "regexp"

// API is raised with every change that an older partner would not understand (§18.3.2).
const API = 1

// Envelope is every successful answer in JSON: the shell and the page. Actions answer with Done.
type Envelope[T any] struct {
	API   int   `json:"api"`
	Shell Shell `json:"shell"`
	Page  T     `json:"page"`
}

// Failure is every refused request (§18.3.4).
type Failure struct {
	API   int   `json:"api"`
	Error Error `json:"error"`
}

// Error codes of §18.3.4.
const (
	CodeBadRequest  = "bad_request"
	CodeToken       = "token"
	CodeNotFound    = "not_found"
	CodeConflict    = "conflict"
	CodeFields      = "fields"
	CodeStopped     = "stopped"
	CodeBusy        = "busy"
	CodeUnavailable = "unavailable"
	CodePending     = "pending"
	CodeInternal    = "internal"
)

// Error says why a request was refused: Message is a finished sentence, Fields has a text per field.
type Error struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

// Modes.
const (
	ModeDryRun     = "dry_run"
	ModeSupervised = "supervised"
	ModeLive       = "live"
)

// Shell is what stands around every page.
type Shell struct {
	Mode     string `json:"mode"`
	ModeText string `json:"mode_text"` // what it means
	Stopped  *Stop  `json:"stopped,omitempty"`
	Waiting  int    `json:"waiting"` // Waiting for you
	New      int    `json:"new"`     // new since the last visit
	Version  string `json:"version"`
	Refresh  int    `json:"refresh_seconds"` // 0 = off
	Tail     int64  `json:"tail_seq"`
}

// Stop says that TidySafe is stopped on the Mac, and why.
type Stop struct {
	Text string `json:"text"`
	Why  string `json:"why"`
	Code string `json:"code"`
}

// Pages of the window that a Target can name. The list is closed: an unknown one is ignored (§18.9).
const (
	PageDashboard = "dashboard"
	PageWaiting   = "waiting"
	PageDocument  = "document"
	PageDocuments = "documents"
	PageBin       = "bin"
	PageRule      = "rule"
	PageRules     = "rules"
	PageSettings  = "settings"
	PageLog       = "log"
	PageTechnical = "technical"
)

// Target is a place in the window, never an address.
type Target struct {
	Page string            `json:"page"`
	ID   string            `json:"id,omitempty"`
	With map[string]string `json:"with,omitempty"` // filters of the page
}

var (
	reviewID = regexp.MustCompile(`^rv-[0-9]{6}$`)
	fileID   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	ruleID   = regexp.MustCompile(`^r-[0-9]{1,9}$`)
)

// ReviewID checks the form of an ID before it goes into an address (§18.9), as FileID and RuleID do.
func ReviewID(s string) bool { return reviewID.MatchString(s) }

// FileID does the same as ReviewID, for the ID of a file.
func FileID(s string) bool { return fileID.MatchString(s) }

// RuleID does the same as ReviewID, for the ID of a rule.
func RuleID(s string) bool { return ruleID.MatchString(s) }

// Valid reports whether the page exists and the ID has its form.
func (t Target) Valid() bool {
	switch t.Page {
	case PageWaiting:
		return ReviewID(t.ID)
	case PageDocument:
		return FileID(t.ID)
	case PageRule:
		return RuleID(t.ID)
	case PageDashboard, PageDocuments, PageBin, PageRules, PageSettings, PageLog, PageTechnical:
		return t.ID == ""
	}
	return false
}

// Tone is how a value is shown; it always comes with a word.
type Tone string

// Tones.
const (
	ToneNone     Tone = ""
	ToneOK       Tone = "ok"
	ToneInfo     Tone = "info"
	ToneWarning  Tone = "warning"
	ToneCritical Tone = "critical"
)

// Fact is a name and a value. If To is set, Link (or the text) leads there.
type Fact struct {
	Name string  `json:"name"`
	Text string  `json:"text"`
	Tone Tone    `json:"tone,omitempty"`
	Link string  `json:"link,omitempty"` // the part that leads to To, after Text
	To   *Target `json:"to,omitempty"`
}

// Option is an entry of a drop-down list.
type Option struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Pages is where a list stands: page Page of Pages, Total rows in all.
type Pages struct {
	Page  int `json:"page"`
	Pages int `json:"pages"`
	Total int `json:"total"`
}

// Place is where a document is or would be. Values that are not known yet stand as ‹…› in it.
type Place struct {
	Folder string `json:"folder"`         // as the user sees the archive
	File   string `json:"file"`           // with its extension
	Full   string `json:"full"`           // the full path
	Exists bool   `json:"exists"`         // the document is there now
	Root   string `json:"root,omitempty"` // ui.archive_shown_as; "" = path on the Mac
}

// Attention is an active item of §19.3.
type Attention struct {
	Severity string  `json:"severity"`
	Text     string  `json:"text"`
	Since    string  `json:"since"`
	To       *Target `json:"to,omitempty"`
}

// WaitingRow is a document in Waiting for you.
type WaitingRow struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Reason     string   `json:"reason"`
	Why        string   `json:"why"`
	Age        string   `json:"age"`
	Place      Place    `json:"place"`
	Open       []string `json:"open,omitempty"` // what is missing
	Version    int64    `json:"version"`
	Selectable bool     `json:"selectable"`
}

// DocumentRow is a document in a list.
type DocumentRow struct {
	FileID   string `json:"file_id"`
	Name     string `json:"name"`
	Time     string `json:"time"`
	Result   string `json:"result"`
	Sender   string `json:"sender"`
	Category string `json:"category,omitempty"` // Documents only, as the next two
	Date     string `json:"date,omitempty"`
	Decided  string `json:"decided,omitempty"`
	Waiting  bool   `json:"waiting"`
	Place    *Place `json:"place,omitempty"`
	To       Target `json:"to"`
}

// Dashboard is §18.6.1.
type Dashboard struct {
	Attention      []Attention   `json:"attention"`
	Waiting        []WaitingRow  `json:"waiting"`
	WaitingAt      Pages         `json:"waiting_at"`
	Bulk           bool          `json:"bulk"` // supervised
	Since          string        `json:"since"`
	New            []DocumentRow `json:"new"`
	NewAt          Pages         `json:"new_at"`
	From           int64         `json:"from"` // the range: From < seq <= To
	To             int64         `json:"to"`
	Hash           string        `json:"hash"`
	FoundInArchive int           `json:"found_in_archive"` // only counted, not listed
	Changes        int           `json:"changes"`          // not about a document
}

// Values are what the user enters for a document. The fields of Error.Fields and Preview.Fields have
// the same names.
type Values struct {
	Category  string `json:"category"`
	Sender    string `json:"sender"`
	Date      string `json:"date"` // as typed
	MonthOnly bool   `json:"month_only"`
	Payment   string `json:"payment"`
	Folder    string `json:"folder"` // "" = computed
	File      string `json:"file"`   // "" = computed; without extension
	Suffix    string `json:"suffix"`
	Learn     bool   `json:"learn"`
}

// Preview is what would happen with the values now.
type Preview struct {
	Place         Place             `json:"place"`
	Folder        string            `json:"folder"` // the computed ones, shown as placeholders
	File          string            `json:"file"`
	Open          []string          `json:"open,omitempty"`   // what is missing, in the words of the form
	Fields        map[string]string `json:"fields,omitempty"` // errors by field
	Date          string            `json:"date,omitempty"`   // the date as the Mac read it, for the field
	Taken         bool              `json:"taken"`            // another document has this name
	Paid          bool              `json:"paid"`             // named by payment: "Paid on", "Paid with"
	Payment       string            `json:"payment"`          // the usual one of this sender
	OnlyUserKnows bool              `json:"only_user_knows"`  // the folder has to be entered
	NoDay         bool              `json:"no_day,omitempty"` // folder and name are the same without the day of the date
}

// Images are the pages of a document that can be shown.
type Images struct {
	Pages int    `json:"pages"` // at most 5
	More  string `json:"more,omitempty"`
}

// Waiting is a document that waits for the user (§18.6.3).
type Waiting struct {
	ID           string   `json:"id"`
	FileID       string   `json:"file_id"`
	Name         string   `json:"name"`
	Status       string   `json:"status"` // one line below the title
	Reason       string   `json:"reason"`
	ReasonText   string   `json:"reason_text"`
	Check        []string `json:"check,omitempty"`
	Note         string   `json:"note,omitempty"`
	Version      int64    `json:"version"`
	Prev         string   `json:"prev,omitempty"`
	Next         string   `json:"next,omitempty"`
	Position     int      `json:"position"` // 0 if it is not open
	Total        int      `json:"total"`
	CanFile      bool     `json:"can_file"`
	CanTry       bool     `json:"can_try"` // dry run: the result is shown, nothing is filed
	CanReopen    bool     `json:"can_reopen"`
	CanDelete    bool     `json:"can_delete"` // and moved back to Downloads
	Images       Images   `json:"images"`
	Values       Values   `json:"values"`
	Ext          string   `json:"ext"`
	Preview      Preview  `json:"preview"`
	Categories   []Option `json:"categories,omitempty"`
	Payments     []Option `json:"payments,omitempty"`
	Senders      []string `json:"senders,omitempty"` // possible ones
	Known        []string `json:"known,omitempty"`   // all of them
	Folders      []string `json:"folders,omitempty"`
	Printed      string   `json:"printed,omitempty"` // what the invoice says about its payment
	Source       Fact     `json:"source"`
	Facts        []Fact   `json:"facts"`
	Masked       bool     `json:"masked"`
	CanRule      bool     `json:"can_rule"`
	SeveralKinds bool     `json:"several_kinds"`
}

// Document is §18.6.5.
type Document struct {
	FileID     string     `json:"file_id"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Label      string     `json:"label,omitempty"` // Filed as, Would be filed as
	Place      *Place     `json:"place,omitempty"`
	Open       []string   `json:"open,omitempty"`
	Waiting    string     `json:"waiting,omitempty"` // its ID while it waits for the user
	Available  bool       `json:"available"`         // there is a file to show and save
	Images     Images     `json:"images"`
	Facts      []Fact     `json:"facts"`
	Recognized Fact       `json:"recognized"`
	Masked     bool       `json:"masked"`
	Version    int64      `json:"version"`
	Archived   bool       `json:"archived"` // Correct is offered
	CanCorrect bool       `json:"can_correct"`
	Trash      *Trash     `json:"trash,omitempty"`
	Confirm    *Confirm   `json:"confirm,omitempty"`
	Decided    []Decided  `json:"decided,omitempty"`
	Steps      []Step     `json:"steps,omitempty"`
	Events     []LogEntry `json:"events,omitempty"`
}

// Trash says that a document is in the trash and until when (§12.8).
type Trash struct {
	Text       string `json:"text"`
	CanRestore bool   `json:"can_restore"`
}

// Confirm is the form for a file the user put into the archive (§12.7).
type Confirm struct {
	Categories []Option `json:"categories"`
	Values     Values   `json:"values"`
}

// Decided says who decided one value.
type Decided struct {
	What  string  `json:"what"`
	Value string  `json:"value"`
	By    string  `json:"by"`
	Why   string  `json:"why,omitempty"`
	Like  string  `json:"like,omitempty"` // the document it was learned from
	To    *Target `json:"to,omitempty"`   // the rule, or that document
}

// Step is one step of what happened.
type Step struct {
	Time   string   `json:"time"`
	Who    string   `json:"who"`
	Title  string   `json:"title"`
	Lines  []string `json:"lines,omitempty"`
	Repeat string   `json:"repeat,omitempty"` // e.g. "Checked 3 more times with the same result, last on …"
}

// ListFilter is what a list was asked for: the filters, the column it is sorted by and the direction.
type ListFilter struct {
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Result   string `json:"result,omitempty"`
	Method   string `json:"method,omitempty"`
	Category string `json:"category,omitempty"`
	Event    string `json:"event,omitempty"`
	File     string `json:"file,omitempty"`
	Q        string `json:"q,omitempty"`
	Sort     string `json:"sort,omitempty"`
	Desc     bool   `json:"desc"`
}

// Documents is §18.6.2. Problem says which filter cannot be read; then there are no rows.
type Documents struct {
	Filter     ListFilter    `json:"filter"`
	Problem    string        `json:"problem,omitempty"`
	Filtered   bool          `json:"filtered"`
	Results    []Option      `json:"results"`
	Methods    []Option      `json:"methods"`
	Categories []Option      `json:"categories"`
	Rows       []DocumentRow `json:"rows"`
	At         Pages         `json:"at"`
}

// RuleValues are what the user enters for a rule.
type RuleValues struct {
	Category string   `json:"category"`
	Sender   string   `json:"sender"`
	Use      []string `json:"use"`     // keys of the conditions
	Phrases  []string `json:"phrases"` // words the document contains
	Order    int      `json:"order"`
}

// Condition is one TidySafe proposes.
type Condition struct {
	Key  string `json:"key"`
	Text string `json:"text"`
}

// RuleDraft is §18.6.4. The fields of Fields: category, sender, order, conditions, phrase0, phrase1 …
type RuleDraft struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Values     RuleValues        `json:"values"`
	Categories []Option          `json:"categories"`
	Conditions []Condition       `json:"conditions"`
	MaxPhrases int               `json:"max_phrases"`
	Suggested  bool              `json:"suggested"` // the sender sends several kinds of documents
	Masked     bool              `json:"masked"`
	Fields     map[string]string `json:"fields,omitempty"`
	Check      *RuleCheck        `json:"check,omitempty"`
}

// RuleCheck is what the rule would do.
type RuleCheck struct {
	RuleID   string       `json:"rule_id"`
	OK       bool         `json:"ok"`
	Problem  string       `json:"problem,omitempty"` // why it does not decide this document
	DateOpen bool         `json:"date_open"`
	Matches  int          `json:"matches"`
	Changed  int          `json:"changed"` // would be treated differently; Changes has the first ones
	Changes  []RuleChange `json:"changes,omitempty"`
}

// RuleChange is an archived document that the rule would treat differently.
type RuleChange struct {
	FileID   string `json:"file_id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Sender   string `json:"sender"`
}

// Sorted is the order of a table without filters: the column and the direction in force.
type Sorted struct {
	Sort string `json:"sort,omitempty"`
	Desc bool   `json:"desc"`
}

// Bin lists the documents that can be restored, newest first (§18.6.7).
type Bin struct {
	Rows     []BinRow `json:"rows"`
	At       Pages    `json:"at"`
	From     int64    `json:"from"`  // the first and the last event that put a document of the whole
	UpTo     int64    `json:"up_to"` // list into the bin; both 0 if it is empty
	CanEmpty bool     `json:"can_empty"`
}

// BinRow is a document in the bin.
type BinRow struct {
	Key        int64  `json:"key"` // its event: the same document can be there twice
	FileID     string `json:"file_id"`
	Name       string `json:"name"`
	Time       string `json:"time"`
	Why        string `json:"why"`
	Until      string `json:"until"`
	Version    int64  `json:"version"`
	CanRestore bool   `json:"can_restore"` // not if the same document has arrived again
}

// EmptyRequest empties the bin of what the user has seen.
type EmptyRequest struct {
	UpTo int64 `json:"up_to"`
}

// Rules are the rules in force.
type Rules struct {
	Sorted
	Path    string    `json:"path"` // of rules.yaml on the Mac
	Refused string    `json:"refused,omitempty"`
	Rows    []RuleRow `json:"rows"`
}

// RuleRow is a rule in the list.
type RuleRow struct {
	ID         string  `json:"id"`
	Active     bool    `json:"active"`
	Order      int     `json:"order"`
	Category   string  `json:"category"`
	Sender     string  `json:"sender"`
	Conditions string  `json:"conditions"`
	Used       int     `json:"used"`
	LastUsed   string  `json:"last_used"`
	Origin     string  `json:"origin"`
	To         *Target `json:"to,omitempty"` // of the origin
}

// Rule is a rule's page.
type Rule struct {
	ID     string        `json:"id"`
	Facts  []Fact        `json:"facts"`
	Recent []DocumentRow `json:"recent"`
	Masked bool          `json:"masked"`
}

// Mode is one mode with what it does.
type Mode struct {
	ID      string `json:"id"`
	What    string `json:"what"`
	Access  string `json:"access"`
	Current bool   `json:"current"`
}

// Category is a category of the settings.
type Category struct {
	Order   int      `json:"order"`
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Folder  string   `json:"folder"`
	File    string   `json:"file"`
	Signals []string `json:"signals,omitempty"`
}

// Section is a part of the settings; a value can have one entry per line.
type Section struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Rows  []Fact `json:"rows"`
}

// Settings are the settings in force, read only (I6). Sorted is the order of the categories.
type Settings struct {
	Sorted
	Refused    string     `json:"refused,omitempty"`
	Modes      []Mode     `json:"modes"`
	Categories []Category `json:"categories"`
	Sections   []Section  `json:"sections"`
	Path       string     `json:"path"` // of policy.yaml on the Mac
	Masked     bool       `json:"masked"`
}

// LogEntry is an event in Log, Technical or the technical log of a document.
type LogEntry struct {
	Seq      int64  `json:"seq"`
	Time     string `json:"time"`
	Category string `json:"category,omitempty"` // Log
	Text     string `json:"text"`
	By       string `json:"by"`
	Event    string `json:"event,omitempty"` // Technical and documents
	Name     string `json:"name,omitempty"`
	FileID   string `json:"file_id,omitempty"`
	Data     string `json:"data,omitempty"` // masked JSON, only for a document
}

// Log is §18.6.6, Overview.
type Log struct {
	Health     []Fact     `json:"health"`
	LastCheck  string     `json:"last_check,omitempty"`
	Filter     ListFilter `json:"filter"`
	Problem    string     `json:"problem,omitempty"`
	Filtered   bool       `json:"filtered"`
	Categories []Option   `json:"categories"`
	Rows       []LogEntry `json:"rows"`
	At         Pages      `json:"at"`
}

// Technical is §18.6.6, Technical: every event.
type Technical struct {
	Filter   ListFilter `json:"filter"`
	Problem  string     `json:"problem,omitempty"`
	Filtered bool       `json:"filtered"`
	Events   []Option   `json:"events"`
	Rows     []LogEntry `json:"rows"`
	At       Pages      `json:"at"`
}

// Hello answers before the first page (§18.3.2).
type Hello struct {
	Version string `json:"version"`
	PC      string `json:"pc"` // the name of this PC on the Mac
}

// --- requests with a body ---

// Seen is POST /v1/seen.
type Seen struct {
	ToSeq int64 `json:"to_seq"`
}

// PreviewRequest is POST /v1/waiting/{id}/preview.
type PreviewRequest struct {
	Values Values `json:"values"`
}

// FileRequest is POST /v1/waiting/{id}/file. Expect is the full path the window shows; if the Mac's
// own result differs, it files nothing (§18.6.3).
type FileRequest struct {
	Version int64  `json:"version"`
	Values  Values `json:"values"`
	Expect  string `json:"expect"`
}

// VersionRequest is the body of unfile, reopen, delete, return, correct and restore.
type VersionRequest struct {
	Version int64 `json:"version"`
}

// ItemVersion names a waiting document as it was shown.
type ItemVersion struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

// ApproveRequest is POST /v1/waiting/approve.
type ApproveRequest struct {
	Items []ItemVersion `json:"items"`
}

// ConfirmRequest is POST /v1/documents/{file_id}/confirm.
type ConfirmRequest struct {
	Version int64  `json:"version"`
	Values  Values `json:"values"`
}

// RuleRequest is POST /v1/waiting/{id}/rule and …/rule/check (without Accept).
type RuleRequest struct {
	Rule   RuleValues `json:"rule"`
	Accept bool       `json:"accept"` // the user has looked at the documents that would change
}

// Done answers an action: what happened, and where to go.
type Done struct {
	Message string  `json:"message"`
	Tone    Tone    `json:"tone,omitempty"`
	Next    *Target `json:"next,omitempty"`
	Filed   int     `json:"filed,omitempty"` // approve: how many
}

// --- for the poller ---

// Counts are the notable events of a range (§20.7.3).
type Counts struct {
	FiledRule    int `json:"filed_rule"`
	FiledArchive int `json:"filed_archive"`
	FiledLLM     int `json:"filed_llm"`
	FiledUser    int `json:"filed_user"`
	Review       int `json:"review"`
	Duplicate    int `json:"duplicate"`
	Ingested     int `json:"ingested"`
	RulesCreated int `json:"rules_created"`
	Errors       int `json:"errors"`
}

// SummaryAttention is an active attention item without its words.
type SummaryAttention struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Count    int    `json:"count"`
	Since    string `json:"since"`
}

// Summary answers the poller. It has counts and kinds only and keeps its meaning when API is raised.
type Summary struct {
	API       int                `json:"api"`
	Tail      int64              `json:"tail_seq"`
	After     int64              `json:"after"`
	Mode      string             `json:"mode"`
	Halted    bool               `json:"halted"`
	Capped    bool               `json:"capped,omitempty"`
	Version   string             `json:"version"`
	Counts    Counts             `json:"counts"`
	Attention []SummaryAttention `json:"attention"`
}

// Anchor is a record of the journal by number and hash (§20.5).
type Anchor struct {
	API  int    `json:"api"`
	Seq  int64  `json:"seq"`
	Hash string `json:"hash"`
	TS   string `json:"ts"`
}
