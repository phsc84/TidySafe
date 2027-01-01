package pipeline

import (
	"context"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/naming"
)

// Self-test on the archive (§23.7, C127): every archived document is decided again as if it had just
// arrived, knowing only the documents that are older, and the folder is compared with the one it is
// in, and sender, date, payment method and name with those it has (C263, evalvalues.go). It uses the code of
// the pipeline up to the decision, so nothing is moved or journaled. The language model is asked only if wanted.

// Outcomes of the self-test.
const (
	EvalFiledSame  = "filed_same"   // filed without a question where the user has it, except the year
	EvalFiledOther = "filed_other"  // filed without a question somewhere else: must not happen
	EvalReviewSame = "review_same"  // asked, with the right folder proposed
	EvalReviewElse = "review_other" // asked, with another folder proposed
	EvalReviewNone = "review_none"  // asked, without a folder
)

// EvalArchiveResult is one slice of the self-test: numbers only, no names, except in List.
type EvalArchiveResult struct {
	Documents   int                       `json:"documents"`
	NotReadable int                       `json:"not_readable"` // or not read yet
	NoDate      int                       `json:"no_date"`
	Outcomes    map[string]int            `json:"outcomes"`
	ByKnown     map[string]map[string]int `json:"by_known"`    // older documents of the sender → outcome → documents
	ByCategory  map[string]map[string]int `json:"by_category"` // "" = not known to TidySafe
	Values      map[string]map[string]int `json:"values"`      // value (EvalSender …) → EvalRight … → documents (C263)
	List        []EvalDocument            `json:"list,omitempty"`
	Next        string                    `json:"next"` // continue after this file, "" when done
}

// NewEvalArchiveResult is a result without documents.
func NewEvalArchiveResult() EvalArchiveResult {
	return EvalArchiveResult{Outcomes: map[string]int{}, ByKnown: map[string]map[string]int{}, ByCategory: map[string]map[string]int{}, Values: map[string]map[string]int{}}
}

// Groups of EvalArchiveResult.ByKnown.
const (
	EvalSenderOpen = "sender not known" // the archived file is only tracked
	EvalNone       = "none"
	EvalFew        = "1 or 2"
	EvalMany       = "3 and more"
)

type evalDoc struct{ id, name, rel, ftype, category, issuer, date string }

func (d *Daemon) evalArchive(ctx context.Context, a control.EvalArchiveArgs) (any, error) {
	res := NewEvalArchiveResult()
	if err := d.importGate(); err != nil {
		return nil, err
	}
	if a.LLM && !llmEnabled(d.cfg.Policy) {
		return nil, control.Errorf(control.CodeConflict, "the language model is switched off in the settings")
	}
	var docs []evalDoc
	err := d.rows(`SELECT file_id, original_name, rel_path, COALESCE(type, ''), COALESCE(category, ''), COALESCE(issuer, ''), COALESCE(doc_date, '')
		FROM files WHERE status = 'archived' AND rel_path IS NOT NULL AND file_id > ? ORDER BY file_id`, []any{a.After}, func(scan func(...any) error) error {
		var e evalDoc
		err := scan(&e.id, &e.name, &e.rel, &e.ftype, &e.category, &e.issuer, &e.date)
		docs = append(docs, e)
		return err
	})
	if err != nil {
		return nil, err
	}
	start := d.clk.Now()
	for i, e := range docs {
		if i > 0 && (ctx.Err() != nil || d.clk.Now().Sub(start) >= d.opts.IndexSlice) {
			res.Next = docs[i-1].id
			break
		}
		if !inSample(e.id, a.Sample) {
			continue
		}
		err := d.evalDocument(e, a, &res)
		if d.indexBroken { // the counts say nothing (C163)
			return nil, control.Errorf(control.CodeHalted, "the index is not available")
		}
		if err != nil {
			return nil, err
		}
	}
	return res, nil
}

// inSample reports whether a document is one of every n-th; always the same ones, because its ID is a hash (C263).
func inSample(fileID string, n int) bool {
	if n <= 1 {
		return true
	}
	v, err := strconv.ParseUint(fileID[:min(8, len(fileID))], 16, 32)
	return err == nil && v%uint64(n) == 0
}

func (d *Daemon) evalDocument(e evalDoc, a control.EvalArchiveArgs, res *EvalArchiveResult) error {
	p := d.cfg.Policy
	text := d.cachedText(e.id)
	if text == "" {
		res.NotReadable++
		return nil
	}
	date := archivedDate(e.rel, e.date)
	if date == (dates.Date{}) {
		g := dates.Generic(text, dates.Window{Today: dates.FromTime(d.clk.Now().In(p.Location)), PastYears: 100, FutureDays: p.Extraction.DateWindow.FutureDays}, false)
		if !g.Found {
			res.NoDate++
			return nil
		}
		date = g.Date
	}
	if date.Y < a.From {
		return nil
	}
	dec := d.evalDecide(e, text, date, a.LLM)
	if dec.Kind == decide.Defer { // what the model would say is not known, so the counts say nothing
		return control.Errorf(control.CodeConflict, "the language model is not available")
	}
	res.Documents++
	outcome, dir := d.evalOutcome(e, dec, text, date)
	res.Outcomes[outcome]++
	values := d.evalValues(e, dec.Proposal, text, date)
	values.count(dec.Kind == decide.File, res.Values)
	if doc, ok := values.report(e, dec, outcome, dir); ok && a.List {
		res.List = append(res.List, doc)
	}
	add := func(m map[string]map[string]int, k string) {
		if m[k] == nil {
			m[k] = map[string]int{}
		}
		m[k][outcome]++
	}
	add(res.ByKnown, d.evalKnown(e, date))
	add(res.ByCategory, e.category)
	return nil
}

// evalDecide decides the document on its own date, with the older references only. If the model runs into
// the time limit, it is asked again, as for a waiting document (§10.2).
func (d *Daemon) evalDecide(e evalDoc, text string, date dates.Date, model bool) (dec decide.Decision) {
	d.run.asOf, d.run.evalModel = &date, model
	defer func() { d.run.asOf, d.run.evalModel = nil, false }()
	facts := d.factsOf(extract.FileType(e.ftype), text)
	for range llmMaxTimeouts {
		dec = d.study(&study{fileID: e.id, name: e.name, facts: facts, in: decide.Input{Stable: true, TypeOK: true, Mode: config.ModeLive}}, true)
		if dec.Kind != decide.Defer {
			break
		}
	}
	return dec
}

// evalOutcome compares the folder the decision leads to with the one the document is in, and returns it, too.
func (d *Daemon) evalOutcome(e evalDoc, dec decide.Decision, text string, date dates.Date) (outcome, dir string) {
	p := d.cfg.Policy
	dir, _ = d.evalTarget(dec.Proposal, text, date, "")
	if pr := dec.Proposal; dec.Kind == decide.Review && pr != nil && pr.Method == "precedent" && pr.DirPattern != "" {
		dir = pr.DirPattern // the category may still be open
	}
	same := dir != "" && naming.DirPattern(p.LiveDir(dir), date) == naming.DirPattern(p.LiveDir(path.Dir(e.rel)), date)
	switch {
	case dec.Kind == decide.File && same:
		return EvalFiledSame, dir
	case dec.Kind == decide.File:
		return EvalFiledOther, dir
	case same:
		return EvalReviewSame, dir
	case dir != "":
		return EvalReviewElse, dir
	}
	return EvalReviewNone, dir
}

// evalTarget is the folder and the name, without extension, a proposal leads to. For what the user still has to
// add, date and payment stand in.
func (d *Daemon) evalTarget(pr *decide.Proposal, text string, date dates.Date, payment string) (dir, name string) {
	p := d.cfg.Policy
	if pr == nil || pr.Category == "" || p.Categories[pr.Category].SeparateBy != "" && pr.DirPattern == "" {
		return "", ""
	}
	if got, err := dates.Parse(pr.Date); err == nil {
		date = got
	}
	or := func(s, other string) string {
		if s == "" {
			return other
		}
		return s
	}
	dir, name, err := naming.Target(withScheme(p, naming.Params{Category: pr.Category, Issuer: or(pr.Issuer, "x"), Date: date,
		Year: folderYear(p, pr.Category, text, date), Account: accountLabel(text, p.Accounts), Payment: or(or(pr.Payment, payment), "x"), Ext: "pdf"}, pr.DirPattern, pr.NamePattern))
	if err != nil {
		return "", ""
	}
	return dir, strings.TrimSuffix(name, ".pdf")
}

func (d *Daemon) evalKnown(e evalDoc, date dates.Date) string {
	if e.issuer == "" {
		return EvalSenderOpen
	}
	d.run.asOf = &date
	defer func() { d.run.asOf = nil }()
	refs, err := d.queryRefs(`FROM files f WHERE f.file_id != ? AND `+refWhere, e.id)
	if err != nil {
		return EvalSenderOpen
	}
	switch n := len(ofIssuer(refs, issuerKey(e.issuer))); {
	case n == 0:
		return EvalNone
	case n < 3:
		return EvalFew
	}
	return EvalMany
}

// today is the day decisions are made for: in the self-test that of the document (C127).
func (d *Daemon) today() dates.Date {
	if d.run != nil && d.run.asOf != nil {
		return *d.run.asOf
	}
	return dates.FromTime(d.clk.Now().In(d.cfg.Policy.Location))
}

// before limits the references to older ones in the self-test; "" = all.
func (d *Daemon) before() string {
	if d.run != nil && d.run.asOf != nil {
		return d.run.asOf.String()
	}
	return ""
}

// olderWhere is the condition for before(), given twice as an argument.
const olderWhere = ` AND (? = '' OR COALESCE(f.doc_date, '') <> '' AND f.doc_date < ?) `

var nameDateRE = regexp.MustCompile(`(?:^|\D)((?:19|20)\d\d)(?:[-_.](0[1-9]|1[0-2])(?:[-_.](0[1-9]|[12]\d|3[01]))?)?(?:\D|$)`)

// archivedDate is the date of an archived document: that of the index, else the one its name or its
// folder shows. Without a day it is the last one of the month or year; the zero date if there is none.
func archivedDate(rel, indexed string) dates.Date {
	if date, err := dates.Parse(indexed); err == nil {
		return date.Last()
	}
	date, parts := shownDate(path.Base(rel))
	if parts == 0 {
		date, _ = shownDate(path.Dir(rel))
	}
	return date
}

// shownDate is the most exact date in a name, and how many parts it shows: 1 the year, 2 the month, 3 the day,
// 0 if there is none.
func shownDate(s string) (best dates.Date, parts int) {
	for m := nameDateRE.FindStringSubmatchIndex(s); m != nil; m = nameDateRE.FindStringSubmatchIndex(s) {
		part := func(i int) int {
			if m[2*i] < 0 {
				return 0
			}
			n, _ := strconv.Atoi(s[m[2*i]:m[2*i+1]])
			return n
		}
		date, n := dates.Date{Y: part(1), M: 12, D: 31}, 1
		if month := part(2); month > 0 {
			date.M, date.D, n = month, 28, 2
		}
		if day := part(3); day > 0 {
			date.D, n = day, 3
		}
		if n > parts && date.Valid() {
			best, parts = date, n
		}
		s = s[m[2]+4:] // the next one may share the separator
	}
	return best, parts
}
