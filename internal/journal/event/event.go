// Package event has one type per event of the journal (SPEC §15.5): the same type writes the data of a
// record and reads it again. It is pure.
//
// The journal is never rewritten, so a field once written keeps its name and its meaning. A field that
// is not always there is a pointer or omitted when empty; reading an old record leaves it empty.
package event

import "encoding/json"

// Data is the data of one event.
type Data interface {
	// Event is the name of the event.
	Event() string
}

// Loc is a location relative to a root (§5.3).
type Loc struct {
	Root string `json:"root"`
	Path string `json:"path"`
}

// Failure is why something did not work.
type Failure struct {
	Code string `json:"code"`
}

// Raw is v as it is written into a record.
func Raw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return nil // the journal writes null
	}
	return b
}

// The daemon and its configuration.

type DaemonStarted struct {
	Version   string `json:"tidysafe_version"`
	GoVersion string `json:"go_version"`
	PID       int    `json:"pid"`
}

type DaemonStopped struct {
	Signal string `json:"signal"`
}

type ConfigLoaded struct {
	PolicySHA256 string `json:"policy_sha256"`
	RulesSHA256  string `json:"rules_sha256"`
	RulesGitHead string `json:"rules_git_head"`
	Mode         string `json:"mode"`
	Model        string `json:"model"`
	ModelDigest  string `json:"model_digest"`
	PromptSHA256 string `json:"prompt_sha256"`
	Fingerprint  string `json:"fingerprint"`
	Trigger      string `json:"trigger"`
}

type ConfigRejected struct {
	File  string `json:"file"`
	Error string `json:"error"`
}

type ModeChanged struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type KillSwitch struct {
	Present bool `json:"present"`
}

type Halted struct {
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

type Resumed struct {
	HaltedSince string `json:"halted_since"`
}

type Health struct {
	Component string `json:"component"`
	OK        bool   `json:"ok"`
	Detail    string `json:"detail"`
}

type AttentionChanged struct {
	Kind     string `json:"kind"`
	Active   bool   `json:"active"`
	Severity string `json:"severity"`
	Detail   string `json:"detail"`
}

type Seen struct {
	ToSeq int64 `json:"to_seq"`
}

// LogSeen is the user's look at the Log (C243).
type LogSeen struct {
	ToSeq int64 `json:"to_seq"`
}

type JournalRepaired struct {
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// Error is an error of a component; the message has no text of a document.
type Error struct {
	Component string `json:"component"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}

// Runs and files.

type RunStarted struct {
	Trigger string `json:"trigger"`
}

type RunFinished struct {
	DurationMS int64     `json:"duration_ms"`
	Counts     RunCounts `json:"counts"`
}

// RunCounts are the outcomes of a run.
type RunCounts struct {
	Filed     int `json:"filed"`
	Review    int `json:"review"`
	Duplicate int `json:"duplicate"`
	Deferred  int `json:"deferred"`
	Skipped   int `json:"skipped"`
	Errors    int `json:"errors"`
}

type FileDetected struct {
	OriginalName string `json:"original_name"`
	Size         int64  `json:"size"`
	Type         string `json:"type"`
}

type FileSkipped struct {
	OriginalName string `json:"original_name"`
	Reason       string `json:"reason"`
}

type FileDeferred struct {
	OriginalName string `json:"original_name"`
	Reason       string `json:"reason"`
}

// SenderKey points to a sender, an account or a client without naming it (§10.8).
type SenderKey struct {
	Kind string `json:"kind"`
	Hash string `json:"hash"`
}

type ExtractionDone struct {
	PageCount   int               `json:"page_count"`
	OCRUsed     bool              `json:"ocr_used"`
	TextChars   int               `json:"text_chars"`
	IBANCount   int               `json:"iban_count"`
	QRBillFound bool              `json:"qr_bill_found"`
	SenderKeys  []SenderKey       `json:"sender_keys"`
	DurationMS  int64             `json:"duration_ms"`
	Tools       map[string]string `json:"tools"`
}

// KeysRenewed is extraction_done after --rekey: the keys only, from the text read before.
type KeysRenewed struct {
	Rekey      bool        `json:"rekey"` // true
	TextChars  int         `json:"text_chars"`
	IBANCount  int         `json:"iban_count"`
	SenderKeys []SenderKey `json:"sender_keys"`
}

// Classification is what one method says to a document. Every method writes the first part; the rest
// is there if the method has it.
type Classification struct {
	OriginalName  string   `json:"original_name"`
	Method        string   `json:"method"`
	MatchedRules  []string `json:"matched_rules"`
	ShadowedRules []string `json:"shadowed_rules"`
	RuleID        string   `json:"rule_id"`
	Category      string   `json:"category"`
	Issuer        string   `json:"issuer"`
	Fingerprint   string   `json:"fingerprint"`

	DirPattern  *string `json:"dir_pattern,omitempty"`
	NamePattern *string `json:"name_pattern,omitempty"`
	SchemeRef   *string `json:"scheme_ref,omitempty"`
	RefFileID   *string `json:"ref_file_id,omitempty"` // archive, precedent
	Payment     *string `json:"payment,omitempty"`     // imported
	// SenderCategories are what the archive knows of the sender (model, precedent).
	SenderCategories []string `json:"sender_categories,omitzero"`

	*ByArchive
	*ByPrecedent
	*ByModel
	*Imported
}

// ByArchive is a decision by documents of the same sender (§10.8).
type ByArchive struct {
	RefSeq          int64    `json:"ref_seq"`
	KeyKind         string   `json:"key_kind"`
	GroupSize       int      `json:"group_size"`
	GroupCategories []string `json:"group_categories"`
	SignalConflict  bool     `json:"archive_signal_conflict"`
	Features        []string `json:"features,omitzero"`
}

// ByPrecedent is a decision by similar documents (§10.9).
type ByPrecedent struct {
	RefFileIDs   []string `json:"ref_file_ids"`
	SimilarityPM int      `json:"similarity_pm"`
	FromModel    []string `json:"from_model"`
}

// ByModel is a decision by the language model (§10.2).
type ByModel struct {
	Model        string          `json:"model"`
	ModelDigest  string          `json:"model_digest"`
	PromptSHA256 string          `json:"prompt_sha256"`
	ConfidencePM int             `json:"confidence_pm"`
	MarginPM     *int            `json:"margin_pm,omitempty"`
	Grounding    map[string]bool `json:"grounding"`
	DocType      string          `json:"doc_type"`
	IssuerRead   string          `json:"issuer_read"`
	DateRead     string          `json:"date_read"`
	DurationMS   int64           `json:"duration_ms"`
}

// Imported is a document that was in the archive already (§10.8).
type Imported struct {
	Date       string `json:"date"`
	IssuerText string `json:"issuer_text"`
}

type Decision struct {
	Decision   string   `json:"decision"`
	Reason     string   `json:"reason"`
	Detail     string   `json:"detail,omitempty"`
	Fields     []string `json:"fields"`
	Mode       string   `json:"mode"`
	Date       string   `json:"date"`
	DateSource string   `json:"date_source"`
	Account    string   `json:"account"`
	IssuerText string   `json:"issuer_text"`
	Payment    string   `json:"payment,omitempty"`
}

// Moves (§12).

type Mkdir struct {
	Dir Loc `json:"dir"`
}

type ActionIntent struct {
	Op     string   `json:"op"`
	Src    Loc      `json:"src"`
	Dst    *Loc     `json:"dst"` // nil: purge
	Mode   string   `json:"mode"`
	Expect Identity `json:"expect"`
}

// Identity is the file that is about to move.
type Identity struct {
	Dev  uint64 `json:"dev"`
	Ino  uint64 `json:"ino"`
	Size int64  `json:"size"`
}

type ActionResult struct {
	IntentSeq int64    `json:"intent_seq"`
	Op        string   `json:"op"`
	Status    string   `json:"status"`
	Src       *Loc     `json:"src,omitempty"` // purge only
	Dst       *Loc     `json:"dst"`
	DstSize   *int64   `json:"dst_size,omitempty"`
	RehashOK  bool     `json:"rehash_ok,omitempty"`
	Error     *Failure `json:"error,omitempty"`
}

// Review and rules (§14).

type ReviewCreated struct {
	ReviewID string          `json:"review_id"`
	Reason   string          `json:"reason"`
	Fields   []string        `json:"fields"`
	Proposal json.RawMessage `json:"proposal"` // decide.Proposal or null
	Virtual  bool            `json:"virtual"`
}

type ReviewResolved struct {
	ReviewID  string `json:"review_id"`
	Action    string `json:"action"`
	Values    Values `json:"values"`
	Corrected bool   `json:"corrected"`
	Version   int64  `json:"version"`
	*Kept
}

// Values are what the user has entered; empty if the document was not filed.
type Values struct{ *Filed }

type Filed struct {
	Category string `json:"category"`
	Issuer   string `json:"issuer"`
	Date     string `json:"date"`
	Dir      string `json:"dir"`
	Name     string `json:"name"`
	Payment  string `json:"payment,omitempty"`
	Suffix   string `json:"suffix,omitempty"`
}

// Kept is what a filed document shows for the next ones.
type Kept struct {
	DirPattern  string `json:"dir_pattern"`
	NamePattern string `json:"name_pattern"`
	IssuerText  string `json:"issuer_text"`
}

type Undo struct {
	TargetSeq int64  `json:"target_seq"`
	ReviewID  string `json:"review_id"`
	Via       string `json:"via"`
}

type Retry struct{}

type RuleProposed struct {
	ReviewID       string    `json:"review_id"`
	Draft          RuleDraft `json:"draft"`
	OriginOK       bool      `json:"origin_ok"`
	TestsetChanges int       `json:"testset_changes"`
	ArchiveChanges int       `json:"archive_changes_count"`
}

type RuleDraft struct {
	Category string `json:"category"`
	Issuer   string `json:"issuer"`
	Priority int    `json:"priority"`
	All      []Leaf `json:"all"`
}

// Leaf is one condition; an IBAN is cut to its end.
type Leaf struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

type RuleCreated struct {
	RuleID      string `json:"rule_id"`
	Origin      string `json:"origin"`
	Commit      string `json:"commit"`
	RulesSHA256 string `json:"rules_sha256"`
}

type RulesEdited struct {
	Before      string   `json:"rules_sha256_before"`
	RulesSHA256 string   `json:"rules_sha256"`
	Commit      string   `json:"commit"`
	Added       []string `json:"added"`
	Removed     []string `json:"removed"`
	Changed     []string `json:"changed"`
}

// The archive (§12.7).

type ArchiveMoved struct {
	From    *Loc     `json:"from"`
	To      *Loc     `json:"to"`
	How     string   `json:"how"`
	Ino     uint64   `json:"ino"`
	Size    int64    `json:"size"`
	Learned *Learned `json:"learned"`
}

// Learned is what a move by the user teaches. Issuer and payment only from the name of an
// invoice; the date also if the user corrected it in the name (C204).
type Learned struct {
	CategoryBefore string  `json:"category_before"`
	CategoryAfter  string  `json:"category_after"`
	DirPattern     string  `json:"dir_pattern"`
	NamePattern    string  `json:"name_pattern"`
	Issuer         *string `json:"issuer,omitempty"`
	Date           *string `json:"date,omitempty"`
	Payment        *string `json:"payment,omitempty"`
}

type ArchiveRemoved struct {
	From         *Loc `json:"from"`
	WasReference bool `json:"was_reference"`
}

type ArchiveAdded struct {
	To      Loc    `json:"to"`
	Ino     uint64 `json:"ino"`
	Size    int64  `json:"size"`
	Type    string `json:"type"`
	CopyOf  *Loc   `json:"copy_of"`
	Queued  bool   `json:"queued_for_extraction"`
	Trigger string `json:"trigger"`
}

type ArchiveSyncDone struct {
	Scanned    int   `json:"scanned"`
	Moved      int   `json:"moved"`
	Removed    int   `json:"removed"`
	Added      int   `json:"added"`
	DurationMS int64 `json:"duration_ms"`
}

// The upload agent (§22.4).

type IngestStarted struct {
	Version  string `json:"version"`
	SourceOK bool   `json:"source_ok"`
}

type IngestStopped struct {
	Reason string `json:"reason"`
}

type IngestIntent struct {
	SrcName string `json:"src_name"`
	Size    int64  `json:"size"`
	FileID  string `json:"file_id"`
	DstName string `json:"dst_name"`
	Known   bool   `json:"known"`
}

type IngestResult struct {
	IntentSeq int64    `json:"intent_seq"`
	Status    string   `json:"status"`
	DstName   *string  `json:"dst_name"`
	DonePath  *string  `json:"done_path"`
	Error     *Failure `json:"error"`
}

type IngestDiscarded struct {
	DonePath string `json:"done_path"`
	Status   string `json:"status"`
}

type IngestDeferred struct {
	SrcName string `json:"src_name"`
	Reason  string `json:"reason"`
}
