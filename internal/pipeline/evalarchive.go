package pipeline

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/naming"
)

// Self-test on the archive (§23.7, C127): every archived document is decided again as if it had just
// arrived, knowing only the documents that are older, and the folder is compared with the one it is
// in. It uses the code of the pipeline in its trial mode, so nothing is moved or journaled. The
// language model is not asked.

// Outcomes of the self-test.
const (
	EvalFiledSame  = "filed_same"   // filed without a question where the user has it, except the year
	EvalFiledOther = "filed_other"  // filed without a question somewhere else: must not happen
	EvalReviewSame = "review_same"  // asked, with the right folder proposed
	EvalReviewElse = "review_other" // asked, with another folder proposed
	EvalReviewNone = "review_none"  // asked, without a folder
)

// EvalArchiveResult is one slice of the self-test: numbers only, no names.
type EvalArchiveResult struct {
	Documents   int                       `json:"documents"`
	NotReadable int                       `json:"not_readable"`
	NoDate      int                       `json:"no_date"`
	Outcomes    map[string]int            `json:"outcomes"`
	ByKnown     map[string]map[string]int `json:"by_known"`    // older documents of the sender → outcome → documents
	ByCategory  map[string]map[string]int `json:"by_category"` // "" = not known to TidySafe
	Next        string                    `json:"next"`        // continue after this file, "" when done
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
	res := EvalArchiveResult{Outcomes: map[string]int{}, ByKnown: map[string]map[string]int{}, ByCategory: map[string]map[string]int{}}
	if err := d.importGate(); err != nil {
		return nil, err
	}
	rows, err := d.ix.DB().Query(`SELECT file_id, original_name, rel_path, COALESCE(type, ''), COALESCE(category, ''), COALESCE(issuer, ''), COALESCE(doc_date, '')
		FROM files WHERE status = 'archived' AND rel_path IS NOT NULL AND file_id > ? ORDER BY file_id`, a.After)
	if err != nil {
		return nil, err
	}
	var docs []evalDoc
	for rows.Next() {
		var e evalDoc
		if err := rows.Scan(&e.id, &e.name, &e.rel, &e.ftype, &e.category, &e.issuer, &e.date); err != nil {
			rows.Close()
			return nil, err
		}
		docs = append(docs, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	start := d.clk.Now()
	for i, e := range docs {
		if i > 0 && (ctx.Err() != nil || d.clk.Now().Sub(start) >= d.opts.IndexSlice) {
			res.Next = docs[i-1].id
			break
		}
		d.evalDocument(e, a.From, &res)
	}
	return res, nil
}

func (d *Daemon) evalDocument(e evalDoc, from int, res *EvalArchiveResult) {
	p := d.cfg.Policy
	text := d.cachedText(e.id)
	if text == "" {
		text = d.readForEval(e)
	}
	if text == "" {
		res.NotReadable++
		return
	}
	date := archivedDate(e.rel, e.date)
	if date == (dates.Date{}) {
		g := dates.Generic(text, dates.Window{Today: dates.FromTime(d.clk.Now().In(p.Location)), PastYears: 100, FutureDays: p.Extraction.DateWindow.FutureDays}, false)
		if !g.Found {
			res.NoDate++
			return
		}
		date = g.Date
	}
	if date.Y < from {
		return
	}
	res.Documents++
	outcome := d.evalOutcome(e, text, date)
	res.Outcomes[outcome]++
	add := func(m map[string]map[string]int, k string) {
		if m[k] == nil {
			m[k] = map[string]int{}
		}
		m[k][outcome]++
	}
	add(res.ByKnown, d.evalKnown(e, date))
	add(res.ByCategory, e.category)
}

// evalOutcome decides the document on its own date, with the older references only.
func (d *Daemon) evalOutcome(e evalDoc, text string, date dates.Date) string {
	p := d.cfg.Policy
	d.run.trial, d.run.asOf = true, &date
	defer func() { d.run.trial, d.run.asOf = false, nil }()
	facts := extract.Facts{Type: extract.FileType(e.ftype), Text: text, TextHead: extract.TextHead(text, p.Extraction.TextHeadChars), IBANs: extract.IBANs(text)}
	in := decide.Input{Stable: true, TypeOK: true, Mode: config.ModeLive}
	d.classify(&in, e.name, e.id, facts)
	dec := decide.Decide(in)
	dir := d.evalDir(dec.Proposal, text, facts.IBANs, date)
	same := dir != "" && naming.DirPattern(p.LiveDir(dir), date) == naming.DirPattern(p.LiveDir(path.Dir(e.rel)), date)
	switch {
	case dec.Kind == decide.File && same:
		return EvalFiledSame
	case dec.Kind == decide.File:
		return EvalFiledOther
	case same:
		return EvalReviewSame
	case dir != "":
		return EvalReviewElse
	}
	return EvalReviewNone
}

// evalDir is the folder a proposal leads to; what the user still has to add does not matter for it.
func (d *Daemon) evalDir(pr *decide.Proposal, text string, ibans []string, date dates.Date) string {
	p := d.cfg.Policy
	if pr == nil || pr.Category == "" || p.Categories[pr.Category].SeparateBy != "" && pr.DirPattern == "" {
		return ""
	}
	if got, err := parseDate(pr.Date); err == nil {
		date = got
	}
	or := func(s, other string) string {
		if s == "" {
			return other
		}
		return s
	}
	dir, _, err := naming.Target(withScheme(p, naming.Params{Category: pr.Category, Issuer: or(pr.Issuer, "x"), Date: date,
		Year: folderYear(p, pr.Category, text, date), IBANs: ibans, Payment: or(pr.Payment, "x"), Ext: "pdf"}, pr.DirPattern, pr.NamePattern))
	if err != nil {
		return ""
	}
	return dir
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

// readForEval reads a document that was only hashed so far. The text goes to the cache, which can be
// rebuilt at any time; nothing is journaled.
func (d *Daemon) readForEval(e evalDoc) string {
	t := extract.FileType(e.ftype)
	abs, err := fsx.Join(d.run.exec.Roots["archive_root"], e.rel)
	if err != nil || t == "" || !typeAllowed(d.cfg.Policy, t) || !extract.ExtensionMatches(e.rel, t) {
		return ""
	}
	info, err := fsx.Lstat(abs)
	if err != nil || !info.Regular() || !d.sizeOK(archiveFile{info: info}) {
		return ""
	}
	work, done, err := d.indexWork()
	if err != nil {
		return ""
	}
	defer done()
	id, ftype, err := copyAndHash(abs, info, work, true)
	if err != nil || id != e.id || ftype != t {
		return ""
	}
	facts, err := d.run.extractor.Extract(context.Background(), work, "src."+ftype.Ext(), ftype)
	if err == nil {
		err = extract.CacheText(filepath.Join(d.stateDir, "cache", "text"), e.id, facts.Text)
	}
	if err != nil {
		if !errors.Is(err, extract.ErrEncrypted) {
			d.log.Warn("archive file not read for the self-test", "error", errorCode(err))
		}
		return ""
	}
	return facts.Text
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
	if date, err := parseDate(indexed); err == nil {
		return date
	}
	best, parts := dates.Date{}, 0
	for _, s := range []string{path.Base(rel), path.Dir(rel)} {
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
		if parts > 0 {
			break
		}
	}
	return best
}
