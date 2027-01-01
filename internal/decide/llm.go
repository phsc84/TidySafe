package decide

import "github.com/phsc84/tidysafe/internal/dates"

// Reasons of the rows 19–27 (§10.6).
const (
	ReasonLLMUnavailable     = "llm_unavailable"
	ReasonLLMContextOverflow = "llm_context_overflow"
	ReasonLLMInvalidOutput   = "llm_invalid_output"
	ReasonUnknownCategory    = "unknown_category"
	ReasonLLMUngrounded      = "llm_ungrounded_field"
	ReasonLLMAuto            = "llm_auto"
	ReasonLLMProposal        = "llm_proposal"
)

// DateFromLLM: no other source has a date, and the model's stands in the document.
// DateFromLetterhead: "Place, date" at the beginning, only as a hint (C126).
const (
	DateFromLLM        = "llm"
	DateFromLetterhead = "letterhead"
)

// LLM is what the language model says about a document, after grounding (§10.5).
type LLM struct {
	// Fail is the reason if there is no usable answer (rows 19–21), else "".
	Fail string
	// Proposal has the category ("" = unknown), the issuer if it stands in the document or is known
	// from the archive, its confidence, and the scheme known for them. An issuer that does not stand
	// in the document is in Issuers only, as a hint for the user.
	Proposal Proposal
	Date     *dates.Date // the model's date if it is printed and inside the window
	// Auto: everything of the auto-file gate (§10.7) that does not depend on the date or the mode.
	Auto bool
}

// decideLLM applies the rows 18–27. Nothing the model says is filed without the user, unless the
// auto-file gate is open.
func decideLLM(in Input) Decision {
	l := in.LLM
	switch {
	case l == nil: // 18
		return Decision{Kind: Review, Reason: ReasonNoRule}
	case l.Fail == ReasonLLMUnavailable: // 19
		return Decision{Kind: Defer, Reason: l.Fail}
	case l.Fail != "": // 20, 21
		return Decision{Kind: Review, Reason: l.Fail}
	}
	p := l.Proposal
	p.Method = "llm"
	open := openValues(in, &p)
	review := func(reason string, fields []string) Decision {
		return Decision{Kind: Review, Reason: reason, Proposal: &p, Fields: fields}
	}
	switch {
	case p.Category == "": // 22
		return review(ReasonUnknownCategory, append([]string{"category"}, open...))
	case p.Issuer == "": // 23
		return review(ReasonLLMUngrounded, open)
	case in.Payment == nil && in.Generic.Ambiguous && p.DateSource != DateFromLLM: // 25
		return review(ReasonDateAmbiguous, open)
	case in.Payment == nil && (p.Date == "" || p.DateSource == DateFromLetterhead): // 24
		return review(ReasonNoDate, open)
	case in.NewAccount: // the folder of this account or client is not known (§10.8)
		return review(ReasonNewAccount, append(open, "dir"))
	case len(open) == 0 && l.Auto && in.Mode == "live" && !otherDate(in): // 26
		return Decision{Kind: File, Reason: ReasonLLMAuto, Proposal: &p}
	}
	return review(ReasonLLMProposal, open) // 27
}

// otherDate: the model reads another date in the document than the one it would be filed with (C255).
func otherDate(in Input) bool {
	return in.Payment == nil && in.Generic.Found && in.LLM.Date != nil && *in.LLM.Date != in.Generic.Date
}

// openValues dates the model's proposal and returns the values the user has to fill in or check.
func openValues(in Input, p *Proposal) (open []string) {
	if p.Issuer == "" {
		open = append(open, "issuer")
	}
	switch {
	case in.Payment != nil: // the document date is the payment date (C44)
		if d := payment(in.Payment, p); d != nil {
			open = append(open, d.Fields...)
		}
	case in.Generic.Found:
		p.Date, p.DateSource = in.Generic.Date.String(), in.genericSource()
	case in.LLM.Date != nil && !in.Generic.Ambiguous:
		p.Date, p.DateSource = in.LLM.Date.String(), DateFromLLM
	default:
		hintDate(in, p)
		open = append(open, "date")
	}
	return open
}

// Complete adds what the model read to a precedent that does not know the category or the sender.
func Complete(p Proposal, l *LLM) Proposal {
	if l == nil || l.Fail != "" {
		return p
	}
	if p.Category == "" {
		p.Category = l.Proposal.Category
	}
	if p.Issuer == "" {
		p.Issuer, p.IssuerText, p.Issuers = l.Proposal.Issuer, l.Proposal.IssuerText, l.Proposal.Issuers
	}
	return p
}

// decidePrecedent applies row 17b (§10.9, C125): similar documents only propose, the user decides.
func decidePrecedent(in Input) Decision {
	p := *in.Precedent
	if (p.Category == "" || p.Issuer == "") && in.LLM != nil && in.LLM.Fail == ReasonLLMUnavailable {
		return Decision{Kind: Defer, Reason: ReasonLLMUnavailable} // as row 19: it fills in the rest later
	}
	var open []string
	if p.Category == "" {
		open = append(open, "category")
	}
	if p.Issuer == "" {
		open = append(open, "issuer")
	}
	switch {
	case in.Payment != nil:
		if d := payment(in.Payment, &p); d != nil {
			open = append(open, d.Fields...)
		}
	case in.Generic.Found:
		p.Date, p.DateSource = in.Generic.Date.String(), in.genericSource()
	case in.LLM != nil && in.LLM.Fail == "" && in.LLM.Date != nil && !in.Generic.Ambiguous:
		p.Date, p.DateSource = in.LLM.Date.String(), DateFromLLM
	default:
		hintDate(in, &p)
		open = append(open, "date")
	}
	if in.NewAccount {
		open = append(open, "dir")
	}
	return Decision{Kind: Review, Reason: ReasonLikeArchived, Proposal: &p, Fields: open}
}
