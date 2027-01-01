package pipeline

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/naming"
)

// The values of the self-test (§23.7, C263): the folder alone says little, because that of an invoice is only
// the year. What the archived document has is right: the user has seen it there.

// Values that are compared.
const (
	EvalSender  = "sender"
	EvalDate    = "date"
	EvalPayment = "payment"
	EvalName    = "name"
)

// Results of a comparison.
const (
	EvalRight = "right"
	EvalOther = "other"
	EvalOpen  = "open"        // the user has to enter it
	EvalWrong = "filed_other" // of EvalOther: filed without a question
)

// EvalValue is a value of the archived document and what would be proposed instead.
type EvalValue struct {
	Value    string `json:"value"` // EvalSender …, or "folder"
	Has      string `json:"has"`
	Proposed string `json:"proposed"` // "" = nothing
}

// EvalDocument is a document for which the folder is not right or a value is different.
type EvalDocument struct {
	Path    string      `json:"path"`
	Outcome string      `json:"outcome"`
	Reason  string      `json:"reason"`
	Method  string      `json:"method"`
	Differs []EvalValue `json:"differs"`
	Open    []string    `json:"open"`
}

// comparedValue is one value of the archived document beside the proposed one.
type comparedValue struct {
	EvalValue
	same bool
}

type comparedValues []comparedValue

// evalValues compares a proposal with the sender, date, payment method and name of the archived document. A value
// the document does not show is left out. date is its date, for what the user would have to enter.
func (d *Daemon) evalValues(e evalDoc, pr *decide.Proposal, text string, date dates.Date) (out comparedValues) {
	if pr == nil {
		pr = &decide.Proposal{}
	}
	p, name := d.cfg.Policy, baseName(e.rel)
	sender, payment := e.issuer, ""
	paid, isPaid := naming.Paid{}, false
	if _, known := p.Categories[e.category]; known && p.HasPayment(e.category) || !known && d.paidFolder(e.rel) {
		if paid, isPaid = naming.ParsePaid(name, p.Payments); isPaid {
			sender, payment = paid.Sender, paid.Payment
		}
	}
	add := func(value, has, proposed string, same bool) {
		if has != "" {
			out = append(out, comparedValue{EvalValue{value, has, proposed}, same})
		}
	}
	add(EvalSender, sender, pr.Issuer, issuerKey(pr.Issuer) == issuerKey(sender))
	shown, parts := shownDate(path.Base(e.rel))
	if isPaid {
		shown, parts = paid.Date, 3
	}
	if n := map[int]int{2: len("2006-01"), 3: len("2006-01-02")}[parts]; n > 0 {
		has := shown.String()[:n]
		add(EvalDate, has, pr.Date, strings.HasPrefix(pr.Date, has))
	}
	add(EvalPayment, payment, pr.Payment, strings.EqualFold(pr.Payment, payment))

	proposed := ""
	if pr.Issuer != "" {
		if isPaid {
			date = paid.Date
		}
		_, proposed = d.evalTarget(pr, text, date, payment)
	}
	same := sameName(name, proposed)
	if got, ok := naming.ParsePaid(proposed, p.Payments); isPaid && ok { // without the free suffix (C48)
		same = foldCase.String(got.Sender) == foldCase.String(paid.Sender) && got.Date == paid.Date && (payment == "" || got.Payment == payment)
	}
	add(EvalName, name, proposed, same)
	return out
}

// paidFolder reports whether a document is in the main folder of a category named by payment.
func (d *Daemon) paidFolder(rel string) bool {
	for id, c := range d.cfg.Policy.Categories {
		if d.cfg.Policy.HasPayment(id) && strings.EqualFold(topFolder(c.Dir), topFolder(rel)) {
			return true
		}
	}
	return false
}

var collisionSuffixRE = regexp.MustCompile(`^_(?:[2-9]|[1-9][0-9])$`)

// sameName reports whether a document has the proposed name, also with a collision suffix (§11).
func sameName(has, proposed string) bool {
	rest, ok := strings.CutPrefix(foldCase.String(norm.NFC.String(has)), foldCase.String(norm.NFC.String(proposed)))
	return proposed != "" && ok && (rest == "" || collisionSuffixRE.MatchString(rest))
}

func (v comparedValue) result() string {
	switch {
	case v.Proposed == "":
		return EvalOpen
	case v.same:
		return EvalRight
	}
	return EvalOther
}

// count adds the results. filed: without a question.
func (vs comparedValues) count(filed bool, sum map[string]map[string]int) {
	for _, v := range vs {
		if sum[v.Value] == nil {
			sum[v.Value] = map[string]int{}
		}
		r := v.result()
		sum[v.Value][r]++
		if filed && r == EvalOther {
			sum[v.Value][EvalWrong]++
		}
	}
}

// report is the line of the list for a document; false if folder and values are right or open.
func (vs comparedValues) report(e evalDoc, dec decide.Decision, outcome, dir string) (EvalDocument, bool) {
	doc := EvalDocument{Path: e.rel, Outcome: outcome, Reason: dec.Reason, Differs: []EvalValue{}, Open: []string{}}
	if dec.Proposal != nil {
		doc.Method = dec.Proposal.Method
	}
	wrongFolder := !slices.Contains([]string{EvalFiledSame, EvalReviewSame}, outcome)
	if wrongFolder {
		doc.Differs = append(doc.Differs, EvalValue{"folder", path.Dir(e.rel), dir})
	}
	for _, v := range vs {
		switch v.result() {
		case EvalOther:
			doc.Differs = append(doc.Differs, v.EvalValue)
		case EvalOpen:
			doc.Open = append(doc.Open, v.Value)
		}
	}
	return doc, len(doc.Differs) > 0
}
