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
	r := t.run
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
	v := t.values()
	v.text, v.ref, v.scheme = text, ref, scheme

	rows := []decidedRow{v.recognized("Category", t.label(v.now.Category), t.label(v.proposed.Category)), v.recognized("Sender", v.now.Issuer, v.proposed.Issuer)}
	if r.method == "llm" || r.method == "llm_auto" {
		t.modelReasons(&rows[0], &rows[1], v.now.Issuer)
	}
	rows = append(rows, v.day())
	if t.p.HasPayment(v.now.Category) {
		rows = append(rows, v.payment())
	}
	return append(rows, v.folderAndName()...), nil
}

// docValues are the values of a document as it stands now, for telling who decided each.
type docValues struct {
	*trail
	now         decide.Proposal
	proposed    decide.Proposal // what TidySafe had proposed, to see what the user changed
	text        string          // of the document
	ref, scheme string          // the documents it was learned from, as links show them
}

// values collects the values: the file's own, those of the proposal, and over them those of the
// user.
func (t *trail) values() docValues {
	r := t.run
	v := docValues{trail: t, now: decide.Proposal{Category: t.f.category, Issuer: t.f.issuer, Date: t.f.date, Payment: r.decision.str("payment")}}
	v.proposed = decide.Proposal{Category: r.class.str("category"), Issuer: r.class.str("issuer"), Date: r.decision.str("date"), Payment: r.decision.str("payment")}
	if r.proposal != nil {
		v.now, v.proposed = *r.proposal, *r.proposal
	}
	if r.method == "imported" {
		v.now.Payment = r.class.str("payment")
	}
	if r.user.str("category") != "" {
		v.now = decide.Proposal{Category: r.user.str("category"), Issuer: r.user.str("issuer"), Date: r.user.str("date"), Payment: r.user.str("payment")}
	}
	return v
}

// byUser reports whether the user changed a value TidySafe had proposed as before.
func (v docValues) byUser(value, before string) bool {
	return v.run.user.str("category") != "" && value != before
}

// recognized is the row of the category or the sender.
func (v docValues) recognized(what, value, before string) decidedRow {
	r := v.run
	row := decidedRow{What: what, Value: orDash(v.show(value)), By: byNobody}
	switch {
	case value == "":
	case v.byUser(value, before):
		row.By = byYou
	case r.method == "rule":
		row.By, row.RuleID = "Rule "+r.class.str("rule_id"), r.class.str("rule_id")
	case r.method == "archive":
		features, _ := r.class["features"].([]any)
		row.By, row.Why, row.RefID, row.Ref = byLearned, keyWords(r.class.str("key_kind"), features), r.class.str("ref_file_id"), v.ref
	case r.method == "precedent":
		from, _ := r.class["from_model"].([]any)
		if row.By = byLearned; slices.Contains(from, any(strings.ToLower(what))) {
			row.By = byModel
		} else {
			row.Why, row.RefID, row.Ref = "from a similar document in your archive", r.class.str("ref_file_id"), v.ref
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

// day is the row of the date.
func (v docValues) day() decidedRow {
	r, date := v.run, v.now.Date
	paid := v.p.HasPayment(v.now.Category)
	day := decidedRow{What: either(paid, "Paid on", "Date"), Value: orDash(date), By: byNobody}
	switch source := proposedSource(r); {
	case date == "":
		day.Why = either(paid, "the document cannot tell when it was paid", "no clear date in the document")
	case v.byUser(date, v.proposed.Date):
		day.By = byYou
	case r.method == "imported":
		day.By, day.Why = byYou, "from the name you gave it"
	case source == decide.DateFromRule:
		day.By, day.RuleID, day.Why = "Rule "+r.class.str("rule_id"), r.class.str("rule_id"), "it says where the date stands"
	case source == decide.DateFromLetterhead:
		day.By, day.Why = byRead, "it stands in the letterhead"
	case source == decide.DateFromStart:
		day.By, day.Why = byLearned, "the day from which the document is valid; similar documents in your archive are dated by it"
	case source == decide.DateFromLLM:
		day.By, day.Why = byModel, "it is printed in the document"
	case source == decide.DateFromPrint:
		day.By, day.Why = byLearned, "the date printed on the invoice; it was the payment date of the sender's latest three"
	default:
		day.By = byRead
	}
	return day
}

// payment is the row of the payment method, for a category that is named by it.
func (v docValues) payment() decidedRow {
	pay := decidedRow{What: "Paid with", Value: orDash(v.show(v.now.Payment)), By: byLearned, Why: "the sender's latest three invoices were paid this way"}
	switch {
	case v.now.Payment == "":
		pay.By, pay.Why = byNobody, "the sender's latest three invoices were not all paid the same way"
	case v.byUser(v.now.Payment, v.proposed.Payment):
		pay.By, pay.Why = byYou, ""
	case v.run.method == "imported":
		pay.By, pay.Why = byYou, "from the name you gave it"
	}
	return pay
}

// folderAndName are the rows of the folder and the file name.
func (v docValues) folderAndName() []decidedRow {
	r := v.run
	rel := r.target
	if v.f.root == "archive_root" {
		rel = v.f.rel
	}
	dir, name := "", ""
	if rel != "" {
		dir, name = shownDir(v.p, path.Dir(rel)), path.Base(rel)
	}
	category := v.label(v.now.Category)
	rows := []decidedRow{
		v.filedAs("Folder", dir, r.class.str("dir_pattern"), r.user.str("dir"), "folder of the category "+category),
		v.filedAs("File name", name, r.class.str("name_pattern"), r.user.str("name"), "name template of the category "+category),
	}
	if r.user.str("suffix") != "" {
		rows[1].Why = strings.TrimPrefix(rows[1].Why+"; suffix added by you", "; ")
	}
	return rows
}

// filedAs is the row of the folder or the file name. pattern is the scheme learned for it, "" if the
// setting of the category decided.
func (v docValues) filedAs(what, value, pattern, userValue, setting string) decidedRow {
	r := v.run
	by := v.p.Categories[v.now.Category].SeparateBy
	row := decidedRow{What: what, Value: orDash(v.show(value)), By: bySettings, Why: setting}
	switch {
	case userValue != "" || r.method == "imported":
		row.By, row.Why = byYou, ""
	case pattern != "" && by != "":
		row.By, row.Why, row.RefID, row.Ref = byLearned, "as for the other documents of this "+by+prefixed(", ", ownLabel(v.p, by, v.text)), r.class.str("scheme_ref"), v.scheme
	case pattern != "" && r.method == "precedent":
		row.By, row.Why, row.RefID, row.Ref = byLearned, "as for similar documents in your archive", r.class.str("ref_file_id"), v.ref
	case pattern != "":
		row.By, row.Why, row.RefID, row.Ref = byLearned, "as for the sender's latest document", r.class.str("scheme_ref"), v.scheme
	case by != "" && v.now.Category != "":
		row.By, row.Why = byNobody, "no folder is known for this "+by+" yet"
	case v.now.Category == "":
		row.By, row.Why = byNobody, ""
	}
	return row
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
