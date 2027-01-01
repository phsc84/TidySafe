package pipeline

import (
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/cases"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/rules"
)

// What the user enters for a document in review: checks, names and what is learned from it (§14.1).

// ResolveValues are the values of the `file` action (§14.1, §11.1). Empty Dir and Name mean
// "use the computed value".
type ResolveValues struct {
	Category    string `json:"category"`
	Issuer      string `json:"issuer"`
	Date        string `json:"date"`
	Dir         string `json:"dir"`
	Name        string `json:"name"`
	Payment     string `json:"payment"` // invoices named by payment (C44)
	Suffix      string `json:"suffix"`  // added to the name, for this document only (C48)
	LearnScheme bool   `json:"learn_scheme"`
}

// FieldErrors are validation errors per form field (the UI answers 422).
type FieldErrors map[string]string

func (f FieldErrors) Error() string {
	keys := make([]string, 0, len(f))
	for k := range f {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + ": " + f[k]
	}
	return "invalid values: " + strings.Join(parts, "; ")
}

// checkIssuer validates an issuer label entered by the user (§7.3 (2), §11).
func checkIssuer(issuer string, errs FieldErrors) {
	if !rules.ValidIssuer(issuer) {
		errs["issuer"] = "1–40 letters, digits, space and . _ & - only"
	} else if _, err := naming.Sanitize(issuer); err != nil {
		errs["issuer"] = "needs at least one letter or digit"
	}
}

// isStart reports whether the date is the day from which the document says it is valid (C266).
func isStart(text string, date dates.Date, w dates.Window) bool {
	start := dates.Start(text, w)
	return start.Found && start.Date == date
}

// CheckValues validates the values of a resolution (§14.1, §11.1) and returns them cleaned: folder
// and name in NFC, no payment for categories without one. known is false if the folder of the
// document's account or client has to be entered (C42). The review page uses it to show the result
// without filing. text is that of the document: the day from which it says it is valid may lie further ahead (C266).
func CheckValues(p *config.Policy, v ResolveValues, known bool, text string, now time.Time) (ResolveValues, dates.Date, FieldErrors) {
	errs := FieldErrors{}
	cat, ok := p.Categories[v.Category]
	if !ok {
		errs["category"] = "unknown category"
	}
	checkIssuer(v.Issuer, errs)
	date, err := dates.Parse(v.Date)
	w := dates.Window{Today: dates.FromTime(now.In(p.Location)), PastYears: p.Extraction.DateWindow.PastYears,
		FutureDays: p.Extraction.DateWindow.FutureDays}
	if err != nil {
		errs["date"] = "use YYYY-MM-DD, or YYYY-MM without a day"
	} else if !w.Contains(date) && !isStart(text, date, w) {
		errs["date"] = "outside the date window"
	} else if date.MonthOnly() && p.HasPayment(v.Category) {
		errs["date"] = "enter the day it was paid" // C44, C133
	}
	if v.Dir != "" {
		dir, err := naming.CheckDirOverride(v.Dir)
		if err != nil {
			errs["dir"] = strings.TrimPrefix(err.Error(), naming.ErrBadOverride.Error()+": ")
		} else if !p.Paths.InArchive(dir) {
			errs["dir"] = "must begin with one of the archive folders: " + strings.Join(p.Paths.ArchiveFolders, ", ")
		} else {
			v.Dir = dir
		}
	} else if ok && !known {
		errs["dir"] = "enter the folder of this " + cat.SeparateBy + "; TidySafe does not know it yet"
	}
	if v.Name != "" {
		name, err := naming.CheckNameOverride(v.Name)
		if err != nil {
			errs["name"] = strings.TrimPrefix(err.Error(), naming.ErrBadOverride.Error()+": ")
		} else {
			v.Name = name
		}
	}
	if v.Suffix = strings.Trim(v.Suffix, "_ "); v.Suffix != "" {
		suffix, err := naming.CheckNameOverride(v.Suffix)
		switch {
		case err != nil:
			errs["suffix"] = strings.TrimPrefix(err.Error(), naming.ErrBadOverride.Error()+": ")
		case v.Name != "" && len(v.Name)+1+len(suffix) > naming.MaxBaseBytes:
			errs["suffix"] = "too long together with the file name"
		default:
			v.Suffix = suffix
		}
	}
	if !p.HasPayment(v.Category) {
		v.Payment = ""
	} else if _, known := p.Payments[v.Payment]; !known {
		errs["payment"] = "choose how it was paid"
	}
	return v, date, errs
}

// TargetNames are the folder below archive_root and the file names, in the order they are tried, of a
// document filed with the checked values v (§11, §14.1). The worker takes the first free name; the
// live result of the window shows the same (§18.6.3).
func TargetNames(p *config.Policy, v ResolveValues, date dates.Date, prop *decide.Proposal, own map[string]Scheme, text, ext string) (dir string, names []string, errs FieldErrors) {
	params, _ := ComputedParams(p, v, date, prop, own, text, ext)
	dir = v.Dir
	var err error
	if dir == "" {
		if dir, _, err = naming.Target(params); err != nil {
			return "", nil, FieldErrors{"dir": err.Error()}
		}
	}
	if v.Name != "" {
		full := v.Name
		if v.Suffix != "" {
			full += "_" + v.Suffix
		}
		return dir, naming.OverrideNames(full, ext), nil
	}
	names, err = executor.Names(func(suffix string) (string, error) {
		q := params
		q.Suffix = suffix
		_, n, err := naming.Target(q)
		return n, err
	})
	if err != nil {
		return "", nil, FieldErrors{"name": err.Error()}
	}
	return dir, names, nil
}

var foldCase = cases.Fold()

// userIssuerText is the issuer_text of a user resolution (§10.8): the user's issuer if it
// occurs in text_head as a whole word (at least min_issuer_chars runes), else the proposal's.
func (d *Daemon) userIssuerText(issuer, text string, prop *decide.Proposal) string {
	p := d.cfg.Policy
	cand := foldCase.String(extract.Normalize(issuer))
	head := foldCase.String(extract.TextHead(text, p.Extraction.TextHeadChars))
	if len([]rune(cand)) >= p.Classification.ArchiveMatch.MinIssuerChars && containsWord(head, cand) {
		return cand
	}
	if prop != nil {
		return prop.IssuerText
	}
	return ""
}

// containsWord reports whether needle occurs in hay with non-letter/digit neighbours.
func containsWord(hay, needle string) bool {
	if needle == "" {
		return false
	}
	for i := 0; ; {
		j := strings.Index(hay[i:], needle)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(needle)
		before, after := ' ', ' '
		if start > 0 {
			before = []rune(hay[:start])[len([]rune(hay[:start]))-1]
		}
		if end < len(hay) {
			after = []rune(hay[end:])[0]
		}
		if !isWordRune(before) && !isWordRune(after) {
			return true
		}
		i = start + 1
		for i < len(hay) && !isRuneStart(hay[i]) {
			i++
		}
	}
}

func isWordRune(r rune) bool  { return unicode.IsLetter(r) || unicode.IsDigit(r) }
func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }
