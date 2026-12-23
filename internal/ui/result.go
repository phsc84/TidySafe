package ui

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

// What TidySafe would do with a document (§18.5, C45): folder and file name, with a marker for each
// value that is still open, e.g. "Muster & Co_‹paid on›_Hausbank.pdf". The review queue and the
// review item show it; app.js does the same while the user types.

type result struct {
	Dir, File string   // File with its extension
	Open      []string // what is missing, in the words of the form
}

func (r result) complete() bool { return len(r.Open) == 0 }

// result computes folder and name for the values v as far as they are known.
func (it reviewItem) result(p *config.Policy, v pipeline.ResolveValues, text string) result {
	var r result
	open := func(what string) string {
		for _, o := range r.Open {
			if o == what {
				return "‹" + what + "›"
			}
		}
		r.Open = append(r.Open, what)
		return "‹" + what + "›"
	}
	ext := "." + it.ext()
	if note := strings.Trim(v.Suffix, "_ "); note != "" {
		ext = "_" + note + ext
	}
	c, ok := p.Categories[v.Category]
	if !ok {
		r.Dir, r.File = v.Dir, v.Name+ext
		marker := open("category")
		if r.Dir == "" {
			r.Dir = marker
		}
		if v.Name == "" {
			r.File = marker + ext
		}
		return r
	}
	paid := p.HasPayment(v.Category)
	day := "date"
	if paid {
		day = "paid on"
	}
	date, err := dates.Parse(v.Date)
	if hasDate := err == nil; hasDate && v.Issuer != "" && (v.Payment != "" || !paid) {
		if dir, name, ok := it.computed(p, v, text); ok { // everything is known: the real thing
			r.Dir, r.File = dir, name
			if v.Dir != "" {
				r.Dir = v.Dir
			}
			if v.Name != "" {
				r.File = v.Name + ext
			}
			return r
		}
	}
	// The templates, with values that let learned patterns be checked.
	params, known := pipeline.ComputedParams(p, pipeline.ResolveValues{Category: v.Category, Issuer: "X", Payment: "X"},
		dates.Date{Y: 2000, M: 1, D: 1}, it.Proposal, it.Own, text, it.ext())
	fill := func(tpl string) string {
		values := map[string]string{"{label}": c.Label, "{category}": v.Category, "{account?}": naming.AccountPart(params.IBANs, p.Accounts)}
		if err == nil {
			values["{date}"], values["{year}"], values["{month}"] = v.Date, fmt.Sprintf("%04d", date.Y), fmt.Sprintf("%02d", date.M)
		}
		if v.Issuer != "" {
			values["{sender}"] = v.Issuer
			if s, err := naming.Sanitize(v.Issuer); err == nil {
				values["{issuer}"] = s
			}
		}
		if v.Payment != "" {
			values["{payment}"] = v.Payment
		}
		words := map[string]string{"{date}": day, "{year}": day, "{month}": day, "{sender}": "sender", "{issuer}": "sender", "{payment}": "paid with"}
		for _, ph := range []string{"{label}", "{category}", "{account?}", "{date}", "{year}", "{month}", "{sender}", "{issuer}", "{payment}"} {
			if !strings.Contains(tpl, ph) {
				continue
			}
			value, ok := values[ph]
			if !ok {
				value = open(words[ph])
				if ph == "{year}" || ph == "{month}" {
					value = "‹" + strings.Trim(ph, "{}") + "›" // comes with the date
				}
			}
			tpl = strings.ReplaceAll(tpl, ph, value)
		}
		return tpl
	}
	switch {
	case v.Dir != "":
		r.Dir = v.Dir
	case !known:
		r.Dir = open("folder of this " + c.SeparateBy)
	default:
		r.Dir = fill(statedYear(c, params.DirTemplate, text))
	}
	r.File = v.Name + ext
	if v.Name == "" {
		r.File = fill(params.NameTemplate) + ext
	}
	// Required whether or not folder and name show them.
	if err != nil {
		open(day)
	}
	if v.Issuer == "" {
		open("sender")
	}
	if paid && v.Payment == "" {
		open("paid with")
	}
	if r.complete() { // every value is there, but the target is not valid
		open("valid name")
	}
	return r
}

// statedYear fills {year} of a folder by tax year if the document says which year it is about (C58).
func statedYear(c config.Category, dir, text string) string {
	if y := dates.StatedYear(text); c.TaxYear && y != 0 {
		return strings.ReplaceAll(dir, "{year}", strconv.Itoa(y))
	}
	return dir
}

// markedPart is a piece of a folder or name; Open: the marker of a value that is missing.
type markedPart struct {
	Text string
	Open bool
}

var markerRE = regexp.MustCompile(`‹[^‹›]+›`)

func markedParts(s string) []markedPart {
	var out []markedPart
	last := 0
	for _, m := range markerRE.FindAllStringIndex(s, -1) {
		out = append(out, markedPart{Text: s[last:m[0]]}, markedPart{Text: s[m[0]:m[1]], Open: true})
		last = m[1]
	}
	return append(out, markedPart{Text: s[last:]})
}

// nameTaken reports whether another document is already filed under this path.
func nameTaken(db *sql.DB, fileID string, r result) (bool, error) {
	if !r.complete() {
		return false, nil
	}
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM files WHERE root = 'archive_root' AND status = 'archived' AND rel_path = ? COLLATE NOCASE AND file_id <> ?`,
		r.Dir+"/"+r.File, fileID).Scan(&n)
	return n > 0, err
}

// archiveRoot is archive_root as the user sees it, and the separator of its paths.
func archiveRoot(p *config.Policy) (root, sep string) {
	if root = p.UI.ArchiveShownAs; root == "" {
		return p.Paths.ArchiveRoot, "/"
	}
	sep = "/"
	if strings.Contains(root, `\`) {
		sep = `\`
	}
	return strings.TrimRight(root, `\/`), sep
}

// shownDir is a folder below archive_root with the separator of the full path beside it (C130), so
// "\" where the archive is shown as a Windows drive. formDir is the way back for what the user types.
// A folder name never contains "\" (§11), so nothing is lost.
func shownDir(p *config.Policy, dir string) string {
	_, sep := archiveRoot(p)
	return strings.ReplaceAll(dir, "/", sep)
}

func formDir(p *config.Policy, dir string) string {
	if _, sep := archiveRoot(p); sep == `\` {
		return strings.ReplaceAll(dir, `\`, "/")
	}
	return dir
}

// fullPath is a path below archive_root as the user sees it.
func fullPath(p *config.Policy, rel string) string {
	root, sep := archiveRoot(p)
	return root + sep + strings.ReplaceAll(rel, "/", sep)
}

// outcome is the summary of a document (§18.5): where it is in the archive, or where TidySafe
// would put it.
type outcome struct {
	Label, Path string
	Open        string // what the user has to add
	ReviewID    string
	Folder      string // the folder to copy, for a filed document (C104)
	rel         string // Path below archive_root
	open        []string
	place       wire.Place
}

// place shows a folder below archive_root and a file in it to the user, masked by show.
func place(p *config.Policy, show func(string) string, dir, file string, exists bool) wire.Place {
	return wire.Place{Folder: show(shownDir(p, dir)), File: show(file), Full: show(fullPath(p, dir+"/"+file)), Exists: exists, Root: p.UI.ArchiveShownAs}
}

// placeOf is place for a path below archive_root.
func placeOf(p *config.Policy, show func(string) string, rel string, exists bool) wire.Place {
	return place(p, show, path.Dir(rel), path.Base(rel), exists)
}

// loadOutcome finds the outcome of a file: its place if it is archived, else the target of the
// last decision, or of its review item as far as it is known. nil if there is none.
func (s *Server) loadOutcome(p *config.Policy, f fileRow) (*outcome, error) {
	if f.root == "archive_root" && f.rel != "" {
		return &outcome{Label: "Filed as", Path: fullPath(p, f.rel), Folder: fullPath(p, path.Dir(f.rel)), rel: f.rel}, nil
	}
	if f.status != "inbox" && f.status != "review" {
		return nil, nil
	}
	var kind, target, reviewID string
	err := s.b.Read(func(db *sql.DB) error {
		var seq int64
		err := db.QueryRow(`SELECT seq, COALESCE(data->>'decision', '') FROM events WHERE file_id = ? AND event = 'decision' ORDER BY seq DESC LIMIT 1`, f.id).Scan(&seq, &kind)
		if err != nil {
			return err
		}
		if kind == "file" {
			return db.QueryRow(`SELECT COALESCE(data->>'$.dst.path', '') FROM events WHERE file_id = ? AND event = 'action_intent' AND seq > ?
				AND data->>'op' = 'file' ORDER BY seq LIMIT 1`, f.id, seq).Scan(&target)
		}
		return db.QueryRow(`SELECT id FROM review_items WHERE file_id = ? AND status IN ('open', 'unfiled') ORDER BY created_seq DESC LIMIT 1`, f.id).Scan(&reviewID)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if target != "" {
		return &outcome{Label: "Would be filed as", Path: fullPath(p, target), rel: target}, nil
	}
	it, err := s.loadItem(reviewID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := it.result(p, it.values(), s.b.Text(f.id))
	return &outcome{Label: "Would be filed as", Path: fullPath(p, r.Dir+"/"+r.File), rel: r.Dir + "/" + r.File, Open: strings.Join(r.Open, ", "), open: r.Open, ReviewID: reviewID}, nil
}

// shortReasons name the reasons of §10.6 in the queue.
var shortReasons = map[string]string{
	"no_rule": "Unknown sender", "like_archived": "Similar document", "rule_conflict": "Rules disagree", "no_date": "No date", "date_ambiguous": "Date unclear",
	"invalid_issuer": "Sender unusable", "too_large": "Too large", "unsupported_type": "Type not supported", "extraction_failed": "Not readable",
	"supervised": "Your approval", "undone": "Taken back", "name_exhausted": "Names used up", "action_failed": "Moving failed",
	"name_taken": "Name taken", "new_account": "New account", "payment_open": "Payment open", "sender_open": "Several senders", "llm_proposal": "Model proposal",
	"llm_ungrounded_field": "Sender unsure", "unknown_category": "No category", "llm_context_overflow": "Too long", "llm_invalid_output": "No proposal",
}

func shortReason(r string) string {
	if s, ok := shortReasons[r]; ok {
		return s
	}
	return r
}

// tryValues are the values of "Show result" in dry run: the form is sent with GET and changes
// nothing. ok is false without such a request.
func tryValues(p *config.Policy, q url.Values) (v pipeline.ResolveValues, ok bool) {
	if !q.Has("category") {
		return v, false
	}
	field := func(name string) string { return strings.TrimSpace(q.Get(name)) }
	return pipeline.ResolveValues{Category: field("category"), Issuer: field("issuer"), Date: formDate(p, field("category"), field("date"), field("month_only")), Dir: formDir(p, field("dir")), Name: field("name"),
		Payment: field("payment"), Suffix: field("suffix")}, true
}

// try checks the values of "Show result" like filing would, and proposes the usual payment method
// of the sender if none is chosen. Nothing is stored.
func (s *Server) try(it reviewItem, p *config.Policy, v pipeline.ResolveValues, usual map[string]string) (pipeline.ResolveValues, pipeline.FieldErrors) {
	if p.HasPayment(v.Category) && v.Payment == "" {
		v.Payment = usual[pipeline.FoldIssuer(v.Issuer)]
	}
	_, known := pipeline.ComputedParams(p, v, dates.Date{Y: 2000, M: 1, D: 1}, it.Proposal, it.Own, "", it.ext())
	_, _, errs := pipeline.CheckValues(p, v, known, s.clk.Now())
	return v, errs
}

// printedDates tells the user what the invoice itself says about its payment.
func printedDates(it reviewItem) string {
	var out []string
	if pr := it.Proposal; pr != nil {
		switch {
		case it.Reason != decide.ReasonNoDate && it.Reason != decide.ReasonLikeArchived:
		case pr.DateSource == decide.DateFromLetterhead:
			return "Taken from the letterhead. Please check it."
		case pr.DateSource == decide.DateFromLLM:
			return "Read by the language model. Please check it."
		}
		if pr.DueDate != "" {
			out = append(out, "due or charged "+pr.DueDate)
		}
		if pr.InvoiceDate != "" {
			out = append(out, "invoice date "+pr.InvoiceDate)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return fmt.Sprintf("Printed on the document: %s.", strings.Join(out, ", "))
}
