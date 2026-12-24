package api

import (
	"database/sql"
	"path"
	"slices"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
)

// What was decided for a document, and by whom (§18.6.5).

// The audit trail of a document in plain words (§18.6, C50): who decided each part of its folder
// and name, and why; then what happened, step by step. It is built from the journal events, which
// the page still offers as technical log.

// decidedRow says who decided one value.
type decidedRow struct {
	What, Value, By, Why string
	RuleID, RefID, Ref   string // links: the rule, or the document it was learned from
}

// decided lists who decided each value of the document as it stands now.
func (t *trail) decided(db *sql.DB, text string) ([]decidedRow, error) {
	r, p := t.run, t.p
	if r.class == nil && r.decision == nil && r.user == nil {
		return nil, nil
	}
	ref, err := refName(db, t.show, r.class.str("ref_file_id"))
	if err != nil {
		return nil, err
	}
	scheme, err := refName(db, t.show, r.class.str("scheme_ref"))
	if err != nil {
		return nil, err
	}
	category, issuer, date, payment := t.f.category, t.f.issuer, t.f.date, r.decision.str("payment")
	if pr := r.proposal; pr != nil {
		category, issuer, date, payment = pr.Category, pr.Issuer, pr.Date, pr.Payment
	}
	if r.method == "imported" {
		payment = r.class.str("payment")
	}
	if r.user != nil && r.user.str("category") != "" {
		category, issuer, date, payment = r.user.str("category"), r.user.str("issuer"), r.user.str("date"), r.user.str("payment")
	}
	proposed := func() *decide.Proposal { // what TidySafe had proposed, to see what the user changed
		if r.proposal != nil {
			return r.proposal
		}
		return &decide.Proposal{Category: r.class.str("category"), Issuer: r.class.str("issuer"), Date: r.decision.str("date"), Payment: r.decision.str("payment")}
	}()
	byUser := func(value, before string) bool { return r.user.str("category") != "" && value != before }

	base := func(what, value, before string) decidedRow {
		row := decidedRow{What: what, Value: orDash(t.show(value)), By: byNobody}
		switch {
		case value == "":
		case byUser(value, before):
			row.By = byYou
		case r.method == "rule":
			row.By, row.RuleID = "Rule "+r.class.str("rule_id"), r.class.str("rule_id")
		case r.method == "archive":
			features, _ := r.class["features"].([]any)
			row.By, row.Why, row.RefID, row.Ref = byLearned, keyWords(r.class.str("key_kind"), features), r.class.str("ref_file_id"), ref
		case r.method == "precedent":
			from, _ := r.class["from_model"].([]any)
			if row.By = byLearned; slices.Contains(from, any(strings.ToLower(what))) {
				row.By = byModel
			} else {
				row.Why, row.RefID, row.Ref = "from a similar document in your archive", r.class.str("ref_file_id"), ref
			}
		case r.method == "imported":
			row.By, row.Why = byYou, "from the folder and name you gave it"
		case r.method == "llm" || r.method == "llm_auto":
			row.By = byModel
		default:
			row.By = byYou
		}
		return row
	}
	rows := []decidedRow{base("Category", t.label(category), t.label(proposed.Category)), base("Sender", issuer, proposed.Issuer)}
	if r.method == "llm" || r.method == "llm_auto" {
		t.modelReasons(&rows[0], &rows[1], issuer)
	}

	paid := p.HasPayment(category)
	day := decidedRow{What: either(paid, "Paid on", "Date"), Value: orDash(date), By: byNobody}
	switch source := proposedSource(r); {
	case date == "":
		day.Why = either(paid, "the document cannot tell when it was paid", "no clear date in the document")
	case byUser(date, proposed.Date):
		day.By = byYou
	case r.method == "imported":
		day.By, day.Why = byYou, "from the name you gave it"
	case source == decide.DateFromRule:
		day.By, day.RuleID, day.Why = "Rule "+r.class.str("rule_id"), r.class.str("rule_id"), "it says where the date stands"
	case source == decide.DateFromLetterhead:
		day.By, day.Why = byRead, "it stands in the letterhead"
	case source == decide.DateFromLLM:
		day.By, day.Why = byModel, "it is printed in the document"
	case source == decide.DateFromPrint:
		day.By, day.Why = byLearned, "the date printed on the invoice; it was the payment date of the sender's latest three"
	default:
		day.By = byRead
	}
	rows = append(rows, day)
	if paid {
		pay := decidedRow{What: "Paid with", Value: orDash(t.show(payment)), By: byLearned, Why: "the sender's latest three invoices were paid this way"}
		switch {
		case payment == "":
			pay.By, pay.Why = byNobody, "the sender's latest three invoices were not all paid the same way"
		case byUser(payment, proposed.Payment):
			pay.By, pay.Why = byYou, ""
		case r.method == "imported":
			pay.By, pay.Why = byYou, "from the name you gave it"
		}
		rows = append(rows, pay)
	}

	// Folder and name.
	rel := r.target
	if t.f.root == "archive_root" {
		rel = t.f.rel
	}
	c := p.Categories[category]
	place := func(what, value, pattern, userValue, setting string) decidedRow {
		row := decidedRow{What: what, Value: orDash(t.show(value)), By: bySettings, Why: setting}
		switch {
		case userValue != "" || r.method == "imported":
			row.By, row.Why = byYou, ""
		case pattern != "" && c.SeparateBy != "":
			row.By, row.Why, row.RefID, row.Ref = byLearned, "as for the other documents of this "+c.SeparateBy+prefixed(", ", ownLabel(p, c.SeparateBy, text)), r.class.str("scheme_ref"), scheme
		case pattern != "" && r.method == "precedent":
			row.By, row.Why, row.RefID, row.Ref = byLearned, "as for similar documents in your archive", r.class.str("ref_file_id"), ref
		case pattern != "":
			row.By, row.Why, row.RefID, row.Ref = byLearned, "as for the sender's latest document", r.class.str("scheme_ref"), scheme
		case c.SeparateBy != "" && category != "":
			row.By, row.Why = byNobody, "no folder is known for this "+c.SeparateBy+" yet"
		case category == "":
			row.By, row.Why = byNobody, ""
		}
		return row
	}
	dir, name := "", ""
	if rel != "" {
		dir, name = shownDir(p, path.Dir(rel)), path.Base(rel)
	}
	if r.user != nil && r.user.str("suffix") != "" {
		defer func() {
			rows[len(rows)-1].Why = strings.TrimPrefix(rows[len(rows)-1].Why+"; suffix added by you", "; ")
		}()
	}
	rows = append(rows, place("Folder", dir, r.class.str("dir_pattern"), r.user.str("dir"), "folder of the category "+t.label(category)),
		place("File name", name, r.class.str("name_pattern"), r.user.str("name"), "name template of the category "+t.label(category)))
	return rows, nil
}

// modelReasons says what the language model's proposal of category and sender is worth.
func (t *trail) modelReasons(category, sender *decidedRow, issuer string) {
	c := t.run.class
	several := false
	if l, ok := c["sender_categories"].([]any); ok && len(l) > 0 {
		several = true
	}
	switch {
	case category.By == byModel:
		category.Why = "a suggestion; please check it"
		if several {
			category.Why = "a suggestion, because this sender sends several kinds of documents, or this one is of another kind than usual"
		}
	case category.By == byNobody:
		category.Why = "the language model found no matching category"
	}
	read := c.str("issuer_read")
	switch {
	case sender.By == byNobody && read != "":
		sender.Why = "the language model read “" + t.show(read) + "”, but that does not stand in the document"
	case sender.By != byModel:
	case several:
		sender.By, sender.Why = byLearned, "the sender is known, only the category was open"
	case read != issuer:
		sender.Why = "it read “" + t.show(read) + "”, which your archive calls “" + t.show(issuer) + "”"
	default:
		sender.Why = "it stands in the document"
	}
}

func proposedSource(r trailRun) string {
	if r.proposal != nil && r.proposal.DateSource != "" {
		return r.proposal.DateSource
	}
	return r.decision.str("date_source")
}

// ownLabel is the short name of the account the document names; "" for clients, whose numbers are
// not looked up again here.
func ownLabel(p *config.Policy, by, text string) string {
	if by != config.SeparateByAccount {
		return ""
	}
	label, n := "", 0
	for _, iban := range extract.IBANs(text) {
		if l := p.Accounts[iban]; l != "" {
			label, n = l, n+1
		}
	}
	if n != 1 {
		return ""
	}
	return label
}
