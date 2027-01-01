// Package decide is the decision table of SPEC §10.6. It is pure (§5.1): the pipeline gathers
// the facts (scan, stability, memo, size, type, duplicate check, extraction, rules, dates) and
// Decide applies the rows in order; the first matching row wins.
//
// Rows 18–27 (the language model) are in llm.go.
package decide

import (
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/rules"
)

// Decision kinds (§5.3).
const (
	File      = "file"
	Review    = "review"
	Duplicate = "duplicate"
	Defer     = "defer"
	Skip      = "skip"
)

// Reasons of §10.6.
const (
	ReasonNotStable        = "not_stable"
	ReasonArchiveChanged   = "archive_changed" // known in the archive, but not there: the reconciliation comes first (§12.7)
	ReasonBlocked          = "blocked"
	ReasonMemoized         = "memoized"
	ReasonTooLarge         = "too_large"
	ReasonUnsupportedType  = "unsupported_type"
	ReasonDuplicateArchive = "duplicate_of_archive"
	ReasonDuplicateReview  = "duplicate_of_review"
	ReasonDuplicateDups    = "duplicate_of_duplicates"
	ReasonExtractionFailed = "extraction_failed"
	ReasonRuleConflict     = "rule_conflict"
	ReasonDateAmbiguous    = "date_ambiguous"
	ReasonNoDate           = "no_date"
	ReasonInvalidIssuer    = "invalid_issuer"
	ReasonRuleMatch        = "rule_match"
	ReasonNoRule           = "no_rule"
	ReasonLikeArchived     = "like_archived"
	ReasonArchiveMatch     = "archive_match"
	ReasonSupervised       = "supervised"
	ReasonSenderOpen       = "sender_open"  // several known senders are possible (C44)
	ReasonPaymentOpen      = "payment_open" // payment date or method of an invoice not known (C44)
	ReasonNameTaken        = "name_taken"   // an invoice of this name is already filed (C48)
	ReasonNewAccount       = "new_account"  // no folder known for this account or client (§10.8, C42)
	ReasonFolderOpen       = "folder_open"  // the sender's documents are in several folders (§10.8, C216)
)

// Date sources (§5.3).
const (
	DateFromRule    = "rule"
	DateFromGeneric = "generic"
	DateFromStart   = "start" // the day from which the document is valid (C266)
)

// Where a known file_id lives (row 5).
const (
	InArchive    = "archive"
	InReview     = "review"
	InDuplicates = "duplicates"
)

// Proposal is what a classification suggests (§5.3).
type Proposal struct {
	Method     string `json:"method"`
	RuleID     string `json:"rule_id,omitempty"`
	Category   string `json:"category"`
	Issuer     string `json:"issuer"`
	IssuerText string `json:"issuer_text,omitempty"` // matched text_head phrase (§10.8)
	Date       string `json:"date,omitempty"`        // YYYY-MM-DD
	DateSource string `json:"date_source,omitempty"`
	// Learned scheme of the archive-match reference (§11.1), used instead of the category defaults.
	DirPattern  string   `json:"dir_pattern,omitempty"`
	NamePattern string   `json:"name_pattern,omitempty"`
	Issuers     []string `json:"issuers,omitempty"` // possible senders, if Issuer is open
	Dirs        []string `json:"dirs,omitempty"`    // other folders that are possible: of similar documents (method precedent, C125) or of the sender (C216)
	// Invoices named by payment (C44): Date is then the payment date.
	Payment     string `json:"payment,omitempty"`
	Suffix      string `json:"suffix,omitempty"`       // the free suffix: the user's after undo (C48), or that of the contract (C267)
	DueDate     string `json:"due_date,omitempty"`     // printed on the invoice: due or charged
	InvoiceDate string `json:"invoice_date,omitempty"` // printed on the invoice
	// Confidence of the language model, per mille (method llm).
	ConfidencePM int `json:"confidence_pm,omitempty"`
}

// Payment are the facts about the payment of an invoice (C44).
type Payment struct {
	Method string // of the sender's latest three invoices, "" if they differ or are fewer
	// DateFrom says which printed date is the payment date: PrintedDue or PrintedInvoice, "" if
	// that is not known for this sender.
	DateFrom     string
	Due, Invoice dates.Result
	Suffix       string // of the latest three invoices of the same contract, "" if they differ (C267)
}

// Values of Payment.DateFrom.
const (
	PrintedDue     = "due"
	PrintedInvoice = "invoice"
)

// Decision is the outcome for one file (§5.3).
type Decision struct {
	Kind     string    `json:"decision"`
	Reason   string    `json:"reason"`
	Proposal *Proposal `json:"proposal,omitempty"`
	Fields   []string  `json:"fields,omitempty"` // what is missing or doubtful (review)
	Detail   string    `json:"detail,omitempty"` // a code, e.g. "encrypted"
}

// Input are the facts the rows test, gathered by the pipeline.
type Input struct {
	SkipReason     string // row 1: scan.Reason* or ""
	Stable         bool   // row 2
	Blocked        bool   // row 3
	Memoized       bool   // row 4
	KnownIn        string // row 5: InArchive, InReview, InDuplicates or ""
	TooLarge       bool   // row 6
	TypeOK         bool   // row 7: magic type supported and matching the extension
	ExtractionFail string // row 8: "" or a detail code ("encrypted", "tool", ...)

	Rules     *rules.Result // rows 9–13; nil if rules were not evaluated
	RuleDates []dates.Date  // the winner's dates inside the window (§10.1)
	Generic   dates.Result  // the generic extractor (§10.4)
	// DateHint pre-fills the review form if no source has a date (§10.4, C126); it never files.
	DateHint       *dates.Date
	DateHintSource string    // DateFromLLM or DateFromLetterhead
	Start          bool      // Generic is the printed start date, as for the documents like this one (C266)
	Archive        *Proposal // archive match (§10.8): category, issuer, patterns; nil = none
	LLM            *LLM      // the language model's answer; nil = disabled or not asked
	Precedent      *Proposal // similar archived documents (§10.9): the folder, and what is known of the rest; nil = none
	Mode           string    // runtime.mode

	// Payment is set if the category of the proposal is named by payment date and method.
	Payment *Payment

	// Learned scheme of a rule's proposal whose category is separated by account or client
	// (§10.8). NewAccount: no folder is known for the account or client of the proposal.
	DirPattern, NamePattern string
	NewAccount              bool
	Dirs                    []string // other folders that are as likely for a rule's proposal (C216)
}

// hintDate pre-fills an open date; it stays among the fields to check.
func hintDate(in Input, p *Proposal) {
	if in.DateHint != nil {
		p.Date, p.DateSource = in.DateHint.String(), in.DateHintSource
	}
}

// Decide applies §10.6; the first matching row wins.
func Decide(in Input) Decision {
	switch {
	case in.SkipReason != "": // 1
		return Decision{Kind: Skip, Reason: in.SkipReason}
	case !in.Stable: // 2
		return Decision{Kind: Defer, Reason: ReasonNotStable}
	case in.Blocked: // 3
		return Decision{Kind: Skip, Reason: ReasonBlocked}
	case in.Memoized: // 4
		return Decision{Kind: Skip, Reason: ReasonMemoized}
	case in.KnownIn != "": // 5, before size and type: a second copy never takes the place of the document (C174)
		reason := map[string]string{InArchive: ReasonDuplicateArchive, InReview: ReasonDuplicateReview, InDuplicates: ReasonDuplicateDups}[in.KnownIn]
		return Decision{Kind: Duplicate, Reason: reason}
	case in.TooLarge: // 6
		return Decision{Kind: Review, Reason: ReasonTooLarge}
	case !in.TypeOK: // 7
		return Decision{Kind: Review, Reason: ReasonUnsupportedType}
	case in.ExtractionFail != "": // 8
		return Decision{Kind: Review, Reason: ReasonExtractionFailed, Detail: in.ExtractionFail}
	case in.Rules != nil && in.Rules.Conflict: // 9
		return Decision{Kind: Review, Reason: ReasonRuleConflict}
	case in.Rules != nil && in.Rules.Winner != nil:
		return decideRule(in) // 9a–13
	case in.Archive != nil:
		return decideArchive(in) // 14a–17
	case in.Precedent != nil:
		return decidePrecedent(in) // 17b
	}
	return decideLLM(in) // 18–27
}

// decideRule applies the rows 9a–13: one rule wins.
func decideRule(in Input) Decision {
	w := in.Rules.Winner
	p := &Proposal{Method: "rule", RuleID: w.ID, Category: w.Set.Category, Issuer: w.Set.Issuer, IssuerText: in.Rules.ContainsHit,
		DirPattern: in.DirPattern, NamePattern: in.NamePattern, Dirs: in.Dirs}
	date, src, ambiguous := ResolveDate(in.RuleDates, in.Generic)
	if in.Payment != nil { // 9a, instead of 10 and 11
		if d := payment(in.Payment, p); d != nil {
			return *d
		}
	} else if ambiguous { // 10
		return Decision{Kind: Review, Reason: ReasonDateAmbiguous, Proposal: p, Fields: []string{"date"}}
	} else if src == "" { // 11
		hintDate(in, p)
		return Decision{Kind: Review, Reason: ReasonNoDate, Proposal: p, Fields: []string{"date"}}
	} else {
		p.Date, p.DateSource = date.String(), src
	}
	if _, err := naming.Sanitize(w.Set.Issuer); err != nil { // 12
		return Decision{Kind: Review, Reason: ReasonInvalidIssuer, Proposal: p, Fields: []string{"issuer"}}
	}
	if in.NewAccount { // 12a
		return Decision{Kind: Review, Reason: ReasonNewAccount, Proposal: p, Fields: []string{"dir"}}
	}
	if len(p.Dirs) > 0 { // 12b
		return Decision{Kind: Review, Reason: ReasonFolderOpen, Proposal: p, Fields: []string{"dir"}}
	}
	if in.Mode == "supervised" { // 13 in supervised: review with the full proposal (§13)
		return Decision{Kind: Review, Reason: ReasonSupervised, Proposal: p}
	}
	return Decision{Kind: File, Reason: ReasonRuleMatch, Proposal: p} // 13
}

// genericSource is where the date in Generic comes from.
func (in Input) genericSource() string {
	if in.Start {
		return DateFromStart
	}
	return DateFromGeneric
}

// decideArchive applies the rows 14a–17: earlier documents of the sender decide. The date comes
// from the generic extractor only (§10.6).
func decideArchive(in Input) Decision {
	p := *in.Archive
	p.Method = "archive"
	if p.Issuer == "" { // 14a: the date and the method depend on the sender
		fields := []string{"issuer", "date"}
		if in.Payment != nil {
			payment(&Payment{Due: in.Payment.Due, Invoice: in.Payment.Invoice}, &p)
			fields = append(fields, "payment")
		} else if in.Generic.Found {
			p.Date, p.DateSource, fields = in.Generic.Date.String(), in.genericSource(), fields[:1]
		}
		return Decision{Kind: Review, Reason: ReasonSenderOpen, Proposal: &p, Fields: fields}
	}
	switch {
	case in.Payment != nil: // 15a, instead of 15 to 16a
		if d := payment(in.Payment, &p); d != nil {
			return *d
		}
	case in.Generic.Ambiguous: // 15
		return Decision{Kind: Review, Reason: ReasonDateAmbiguous, Proposal: &p, Fields: []string{"date"}}
	case !in.Generic.Found: // 16
		hintDate(in, &p)
		return Decision{Kind: Review, Reason: ReasonNoDate, Proposal: &p, Fields: []string{"date"}}
	default:
		p.Date, p.DateSource = in.Generic.Date.String(), in.genericSource()
	}
	if in.NewAccount { // 16a, also for an invoice named by payment (C179)
		return Decision{Kind: Review, Reason: ReasonNewAccount, Proposal: &p, Fields: []string{"dir"}}
	}
	if len(p.Dirs) > 0 { // 16b
		return Decision{Kind: Review, Reason: ReasonFolderOpen, Proposal: &p, Fields: []string{"dir"}}
	}
	if in.Mode == "supervised" {
		return Decision{Kind: Review, Reason: ReasonSupervised, Proposal: &p}
	}
	return Decision{Kind: File, Reason: ReasonArchiveMatch, Proposal: &p} // 17
}

// DateFromPrint says that the payment date of a card payment is the date printed on the invoice.
const DateFromPrint = "printed"

// payment fills in what is known about the payment (C44). If the date or the method is open, the
// document goes to review with everything else filled in.
func payment(in *Payment, p *Proposal) *Decision {
	p.Payment, p.Date, p.DateSource, p.Suffix = in.Method, "", "", in.Suffix
	if in.Due.Found {
		p.DueDate = in.Due.Date.String()
	}
	if in.Invoice.Found {
		p.InvoiceDate = in.Invoice.Date.String()
	}
	var open []string
	if in.Method == "" {
		open = append(open, "payment")
	}
	switch in.DateFrom {
	case PrintedDue:
		p.Date = p.DueDate
	case PrintedInvoice:
		p.Date = p.InvoiceDate
	}
	if p.Date == "" {
		open = append(open, "date")
	} else {
		p.DateSource = DateFromPrint
	}
	if len(open) == 0 {
		return nil
	}
	return &Decision{Kind: Review, Reason: ReasonPaymentOpen, Proposal: p, Fields: open}
}

// ResolveDate applies the order of §10.4 for a rule match: the rule's dates (already inside the
// window) first, then the generic extractor. It returns the date and its source ("" if none),
// or ambiguous.
func ResolveDate(ruleDates []dates.Date, generic dates.Result) (dates.Date, string, bool) {
	switch {
	case len(ruleDates) > 1:
		return dates.Date{}, "", true
	case len(ruleDates) == 1:
		return ruleDates[0], DateFromRule, false
	case generic.Ambiguous:
		return dates.Date{}, "", true
	case generic.Found:
		return generic.Date, DateFromGeneric, false
	}
	return dates.Date{}, "", false
}

// GenericFor is the generic extractor for a document with the winning rule w, nil if there is none. The dates of
// a document with a date for the month are not its date (C133). If the rule found a date that it cannot read, or
// that is outside the window, another date does not stand in for it (C222).
func GenericFor(w *rules.Rule, text string, win dates.Window, statement bool) dates.Result {
	switch {
	case w == nil:
	case w.MonthOnly():
		return dates.Result{}
	case w.ShowsDate(text) && len(InWindow(w.Dates(text), win)) == 0:
		return dates.Result{Ambiguous: true}
	}
	return dates.Generic(text, win, statement)
}

// InWindow filters dates to the window (rule dates, §10.4: discarded at every stage).
func InWindow(ds []dates.Date, w dates.Window) []dates.Date {
	var out []dates.Date
	for _, d := range ds {
		if w.Contains(d) {
			out = append(out, d)
		}
	}
	return out
}
