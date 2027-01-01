package pipeline

import (
	"database/sql"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/rules"
)

// Learning from the existing archive (M2.11d, §10.8, C44): files that do not follow TidySafe's own
// templates teach too, if their content confirms what folder and name say.

var yearRE = regexp.MustCompile(`(?:^|[^0-9])(?:19|20)[0-9]{2}(?:[^0-9]|$)`)

func topFolder(rel string) string { first, _, _ := strings.Cut(rel, "/"); return first }

// byRules: the rules may say what an archived file is. Its content is read for that, so only
// files are asked whose name has a year and whose main folder is that of a rule's category.
func (d *Daemon) byRules(rel string) bool {
	if !yearRE.MatchString(baseName(rel)) {
		return false
	}
	for _, r := range d.run.rules.File.Rules {
		c, ok := d.cfg.Policy.Categories[r.Set.Category]
		if ok && *r.Enabled && strings.EqualFold(topFolder(c.Dir), topFolder(rel)) && !d.cfg.Policy.HasPayment(r.Set.Category) {
			return true
		}
	}
	return false
}

// ruleTarget applies the rules to an archived file. It teaches only if one rule wins, the category
// belongs to the file's main folder, the document's date is clear and the file name shows that
// date, and, for a category with separate_by, the document names one own account or client.
func (d *Daemon) ruleTarget(rel, fileID, text string) *importTarget {
	p := d.cfg.Policy
	ibans := extract.IBANs(text)
	res := d.run.rules.Evaluate(rules.Doc{Text: text, TextHead: extract.TextHead(text, p.Extraction.TextHeadChars), Filename: path.Base(rel), IBANs: ibans})
	if res.Winner == nil || res.Conflict {
		return nil
	}
	id := res.Winner.Set.Category
	c, ok := p.Categories[id]
	if !ok || !strings.EqualFold(topFolder(c.Dir), topFolder(rel)) || p.HasPayment(id) {
		return nil
	}
	w := dates.Window{Today: dates.FromTime(d.clk.Now().In(p.Location)), PastYears: 100, FutureDays: p.Extraction.DateWindow.FutureDays}
	generic := decide.GenericFor(res.Winner, text, w, c.Template == "statement")
	date, src, ambiguous := decide.ResolveDate(decide.InWindow(res.Winner.Dates(text), w), generic)
	if src == "" || ambiguous {
		return nil
	}
	base, err := naming.CheckNameOverride(baseName(rel))
	if err != nil {
		return nil
	}
	pattern := naming.NamePattern(base, naming.SchemeParams{Date: date, Issuer: res.Winner.Set.Issuer, Label: c.Label, AccountLabel: accountLabel(text, p.Accounts)})
	if !strings.Contains(pattern, "{date}") && !strings.Contains(pattern, "{year}") {
		return nil // the name speaks of another date
	}
	if c.SeparateBy != "" {
		if one[int](d, `SELECT COUNT(*) FROM sender_keys WHERE file_id = ? AND kind = ?`, fileID, c.SeparateBy) != 1 {
			return nil
		}
	}
	return &importTarget{category: id, parsed: naming.Parsed{Issuer: res.Winner.Set.Issuer, Date: date}, issuerText: res.ContainsHit,
		dirPattern: d.dirScheme(path.Dir(rel), id, folderDate(p, id, text, date)), namePattern: pattern}
}

// invoice is an archived invoice with what it says about the next one of its sender.
type invoice struct{ id, day, method, rel, contract string }

// usualSuffix is the free suffix that all these invoices have, if they are of the document's contract (C267): the user
// describes the contract there. A name that leaves no room for a collision suffix is no model.
func (d *Daemon) usualSuffix(text string, last []invoice) string {
	own, suffix := d.contractKey(text), ""
	for n, i := range last {
		paid, ok := naming.ParsePaid(baseName(i.rel), d.cfg.Policy.Payments)
		if !ok || len(own) == 0 || i.contract != own[0].Hash || n > 0 && paid.Note != suffix || len(baseName(i.rel)) > naming.MaxBaseBytes-len("_99") {
			return ""
		}
		suffix = paid.Note
	}
	return suffix
}

// payment gathers what is known about the payment of a document (C44); nil if its category is not
// named by payment. The method is that of the sender's latest three invoices if they agree, and for an old
// invoice that comes late those of its own time, too (C256). For a card, the payment date is the printed due or
// invoice date if it was that for these; a bank payment is dated by the user.
func (d *Daemon) payment(category, issuer, text string, w dates.Window) *decide.Payment {
	p := d.cfg.Policy
	if !p.HasPayment(category) {
		return nil
	}
	var out decide.Payment
	out.Due, out.Invoice = dates.Printed(text, w)
	var last []invoice
	err := d.rows(`SELECT f.file_id, COALESCE(f.issuer, ''), COALESCE(f.doc_date, ''), COALESCE(f.payment, ''), COALESCE(f.rel_path, ''), `+contractOf+`
		FROM files f WHERE f.category = ? AND `+refWhere+olderWhere+`
		ORDER BY COALESCE(f.doc_date, '') DESC, f.archived_seq DESC`, []any{category, d.before(), d.before()}, func(scan func(...any) error) error {
		var i invoice
		var label string
		err := scan(&i.id, &label, &i.day, &i.method, &i.rel, &i.contract)
		if issuerKey(label) == issuerKey(issuer) { // also in another spelling (C257)
			last = append(last, i)
		}
		return err
	})
	if err != nil || len(last) < 3 {
		return &out
	}
	printedOn := out.Due
	if !printedOn.Found {
		printedOn = out.Invoice
	}
	old := ofItsTime(last, dateText(printedOn.Date, printedOn.Found), func(i invoice) string { return i.day })
	last = append(last[:3:3], old...)
	out.Suffix = d.usualSuffix(text, last)
	kind, known := p.Payments[last[0].method]
	if !known || slices.ContainsFunc(last, func(i invoice) bool { return i.method != last[0].method }) {
		return &out
	}
	out.Method = last[0].method
	due, printed := true, true
	for _, i := range last {
		pr := d.profile(i.id)
		due, printed = due && i.day == pr.due, printed && i.day == pr.invoice
	}
	switch {
	case kind != config.PaymentCard:
	case due:
		out.DateFrom = decide.PrintedDue
	case printed:
		out.DateFrom = decide.PrintedInvoice
	}
	return &out
}

// UsualPayments is, for each sender (FoldIssuer) of a category named by payment, the method of its
// latest three invoices if they agree. The review page proposes it once the sender is chosen.
func UsualPayments(db *sql.DB, p *config.Policy) (map[string]string, error) {
	rows, err := db.Query(`SELECT f.category, f.issuer, COALESCE(f.payment, '') FROM files f
		WHERE f.category IS NOT NULL AND f.issuer IS NOT NULL AND ` + refWhere + ` ORDER BY COALESCE(f.doc_date, '') DESC, f.archived_seq DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type sender struct{ category, key string }
	out, n, seen := map[string]string{}, map[string]int{}, map[sender]int{}
	for rows.Next() {
		var category, issuer, payment string
		if err := rows.Scan(&category, &issuer, &payment); err != nil {
			return nil, err
		}
		if !p.HasPayment(category) {
			continue
		}
		k := FoldIssuer(issuer)
		if seen[sender{category, k}]++; seen[sender{category, k}] > 3 {
			continue
		}
		if n[k] > 0 && out[k] != payment {
			payment = ""
		}
		out[k] = payment
		n[k]++
	}
	for k, payment := range out {
		if _, known := p.Payments[payment]; !known || n[k] != 3 {
			delete(out, k)
		}
	}
	return out, rows.Err()
}

// FoldIssuer is the key of UsualPayments for an issuer label: the same for all its spellings (C257).
func FoldIssuer(s string) string { return issuerKey(s) }
