package api

import (
	"database/sql"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

// What TidySafe would do with a document (§18.6, C45): folder and file name, with a marker for each
// value that is still open, e.g. "Muster & Co_‹paid on›_Hausbank.pdf". The Dashboard and the
// waiting document show it.

type result struct {
	Dir, File string   // File with its extension
	Open      []string // what is missing, in the words of the form
}

func (r result) complete() bool { return len(r.Open) == 0 }

// result computes folder and name for the values v as far as they are known.
func (it reviewItem) result(p *config.Policy, v pipeline.ResolveValues, text string) result {
	ext := "." + it.ext()
	if note := strings.Trim(v.Suffix, "_ "); note != "" {
		ext = "_" + note + ext
	}
	if _, ok := p.Categories[v.Category]; !ok {
		return withoutCategory(v, ext)
	}
	date, err := dates.Parse(v.Date)
	if err == nil && v.Issuer != "" && (v.Payment != "" || !p.HasPayment(v.Category)) {
		if dir, name, ok := it.computed(p, v, text); ok { // everything is known: the real thing
			r := result{Dir: dir, File: name}
			if v.Dir != "" {
				r.Dir = v.Dir
			}
			if v.Name != "" {
				r.File = v.Name + ext
			}
			return r
		}
	}
	return it.unfinished(p, v, date, err == nil, text, ext)
}

func withoutCategory(v pipeline.ResolveValues, ext string) result {
	r := result{Dir: v.Dir, File: v.Name + ext}
	marker := r.open("category")
	if r.Dir == "" {
		r.Dir = marker
	}
	if v.Name == "" {
		r.File = marker + ext
	}
	return r
}

// unfinished fills the templates of folder and name with the values known so far and marks the others.
func (it reviewItem) unfinished(p *config.Policy, v pipeline.ResolveValues, date dates.Date, hasDate bool, text, ext string) result {
	var r result
	c, paid := p.Categories[v.Category], p.HasPayment(v.Category)
	// With values that let learned patterns be checked.
	params, known := pipeline.ComputedParams(p, pipeline.ResolveValues{Category: v.Category, Issuer: "X", Payment: "X"},
		dates.Date{Y: 2000, M: 1, D: 1}, it.Proposal, it.Own, text, it.ext())
	values := map[string]string{"{label}": c.Label, "{category}": v.Category, "{account?}": naming.AccountPart(params.Account)}
	if hasDate {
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
	day := either(paid, "paid on", "date")
	switch {
	case v.Dir != "":
		r.Dir = v.Dir
	case !known:
		r.Dir = r.open("folder of this " + c.SeparateBy)
	default:
		r.Dir = r.fill(statedYear(c, params.DirTemplate, text), values, day)
	}
	r.File = v.Name + ext
	if v.Name == "" {
		r.File = r.fill(params.NameTemplate, values, day) + ext
	}
	// Required whether or not folder and name show them.
	if !hasDate {
		r.open(day)
	}
	if v.Issuer == "" {
		r.open("sender")
	}
	if paid && v.Payment == "" {
		r.open("paid with")
	}
	if r.complete() { // every value is there, but the target is not valid
		r.open("valid name")
	}
	return r
}

// open notes that what is still missing, and returns the mark that stands for it.
func (r *result) open(what string) string {
	if !slices.Contains(r.Open, what) {
		r.Open = append(r.Open, what)
	}
	return "‹" + what + "›"
}

// fill puts the known values into a template and marks the others as open; day is what the date is
// called.
func (r *result) fill(tpl string, values map[string]string, day string) string {
	words := map[string]string{"{date}": day, "{year}": day, "{month}": day, "{sender}": "sender", "{issuer}": "sender", "{payment}": "paid with"}
	for _, ph := range []string{"{label}", "{category}", "{account?}", "{date}", "{year}", "{month}", "{sender}", "{issuer}", "{payment}"} {
		if !strings.Contains(tpl, ph) {
			continue
		}
		value, ok := values[ph]
		if !ok {
			value = r.open(words[ph])
			if ph == "{year}" || ph == "{month}" {
				value = "‹" + strings.Trim(ph, "{}") + "›" // comes with the date
			}
		}
		tpl = strings.ReplaceAll(tpl, ph, value)
	}
	return tpl
}

// statedYear fills {year} of a folder by tax year if the document says which year it is about (C58).
func statedYear(c config.Category, dir, text string) string {
	if y := dates.StatedYear(text); c.TaxYear && y != 0 {
		return strings.ReplaceAll(dir, "{year}", strconv.Itoa(y))
	}
	return dir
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

// firstFree is the first of the names that is free in the folder, as far as the index knows, and whether the
// very first one is taken. The worker takes the same one (§12.3).
func firstFree(db *sql.DB, fileID, dir string, names []string) (name string, taken bool, err error) {
	for i, n := range names {
		used, err := nameTaken(db, fileID, result{Dir: dir, File: n})
		if err != nil {
			return "", false, err
		}
		if !used {
			return n, i > 0, nil
		}
	}
	return names[0], true, nil // none is: the worker says so
}

// approved is where approving the proposal as it is files the document: the result with a name that is
// free (C221).
func (it reviewItem) approved(db *sql.DB, p *config.Policy, text string, now time.Time) (r result, taken bool, err error) {
	v := it.values()
	r = it.result(p, v, text)
	if !r.complete() {
		return r, false, nil
	}
	v, date, errs := pipeline.CheckValues(p, v, true, text, now)
	if len(errs) > 0 {
		return r, false, nil // the worker refuses it
	}
	dir, names, errs := pipeline.TargetNames(p, v, date, it.Proposal, it.Own, text, it.ext())
	if len(errs) > 0 {
		return r, false, nil
	}
	r.Dir = dir
	r.File, taken, err = firstFree(db, it.FileID, dir, names)
	return r, taken, err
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

// outcome is the summary of a document (§18.6): where it is in the archive, or where TidySafe
// would put it.
type outcome struct {
	Label    string
	ReviewID string
	rel      string // below archive_root
	open     []string
	place    wire.Place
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
		return &outcome{Label: "Filed as", rel: f.rel}, nil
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
		return &outcome{Label: "Would be filed as", rel: target}, nil
	}
	it, err := s.loadItem(reviewID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := it.result(p, it.values(), s.b.Text(f.id))
	return &outcome{Label: "Would be filed as", rel: r.Dir + "/" + r.File, open: r.Open, ReviewID: reviewID}, nil
}

// shortReasons name the reasons of §10.6 in the queue.
var shortReasons = map[string]string{
	"no_rule": "Unknown sender", "like_archived": "Similar document", "rule_conflict": "Rules disagree", "no_date": "No date", "date_ambiguous": "Date unclear",
	"invalid_issuer": "Sender unusable", "too_large": "Too large", "unsupported_type": "Type not supported", "extraction_failed": "Not readable",
	"supervised": "Your approval", "undone": "Taken back", "name_exhausted": "Names used up", "action_failed": "Moving failed",
	"name_taken": "Name taken", "new_account": "New account", "folder_open": "Folder open", "payment_open": "Payment open", "sender_open": "Several senders", "llm_proposal": "Model proposal",
	"llm_ungrounded_field": "Sender unsure", "unknown_category": "No category", "llm_context_overflow": "Too long", "llm_invalid_output": "No proposal",
}

func shortReason(r string) string {
	if s, ok := shortReasons[r]; ok {
		return s
	}
	return r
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
