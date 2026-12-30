package rules

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/dates"
)

// Doc holds the facts a rule can test (§7.2). Text and TextHead are normalized (§9.4); Filename
// is normalized at evaluation; IBANs are normalized and sorted. QR fields are nil when absent.
type Doc struct {
	Text       string
	TextHead   string
	Filename   string
	IBANs      []string
	QRIBAN     *string
	QRCreditor *string
}

// Result of evaluating all enabled rules (§10.1).
type Result struct {
	Matched  []string // ids of all matching rules, in evaluation order
	Winner   *Rule    // nil if none matched or on conflict
	Shadowed []string // matches with a higher priority value than the winners
	Conflict bool     // the winners (lowest priority) differ in category or issuer
	// ContainsHit is the value of the winner's first text_head contains leaf that matched, if
	// any; it becomes issuer_text (§10.8).
	ContainsHit string
}

type evalDoc struct {
	fields map[string]*string // folded values for string fields (nil = absent)
	raw    map[string]*string // normalized, original case (for regex)
	ibans  map[string]bool
}

func prepare(d Doc) evalDoc {
	e := evalDoc{fields: map[string]*string{}, raw: map[string]*string{}, ibans: map[string]bool{}}
	set := func(name string, v *string) {
		if v == nil {
			return
		}
		raw := *v
		if name == "filename" || name == "qr_iban" || name == "qr_creditor" {
			raw = collapse(raw)
		}
		f := fold.String(raw)
		e.fields[name], e.raw[name] = &f, &raw
	}
	set("text", &d.Text)
	set("text_head", &d.TextHead)
	set("filename", &d.Filename)
	set("qr_iban", d.QRIBAN)
	set("qr_creditor", d.QRCreditor)
	for _, i := range d.IBANs {
		e.ibans[normIBAN(i)] = true
	}
	return e
}

// match evaluates a node. hit receives the matched value of a text_head contains leaf.
func (n *Node) match(e evalDoc, hit *string) bool {
	switch {
	case n.All != nil:
		for _, k := range n.All {
			if !k.match(e, hit) {
				return false
			}
		}
		return true
	case n.Any != nil:
		for _, k := range n.Any {
			if k.match(e, hit) {
				return true
			}
		}
		return false
	case n.Not != nil:
		var ignored string
		return !n.Not.match(e, &ignored)
	}
	if n.Field == "ibans" {
		for _, v := range n.ibans {
			if e.ibans[v] {
				return true // contains and contains_any: membership
			}
		}
		return false
	}
	val := e.fields[n.Field]
	if val == nil {
		return false // absent qr_* fields never match (§7.2)
	}
	switch n.Op {
	case "regex":
		return n.re.MatchString(*e.raw[n.Field])
	case "equals":
		return *val == n.folded[0]
	default: // contains, contains_any
		for i, v := range n.folded {
			if strings.Contains(*val, v) {
				if n.Field == "text_head" && *hit == "" {
					*hit = n.folded[i]
				}
				return true
			}
		}
		return false
	}
}

// Evaluate runs every enabled rule by (priority asc, id asc) and applies §10.1.
func (c *Compiled) Evaluate(d Doc) Result {
	e := prepare(d)
	var res Result
	var matched []*Rule
	hits := map[string]string{}
	for _, r := range c.byPrio {
		var hit string
		if r.Match.match(e, &hit) {
			matched = append(matched, r)
			res.Matched = append(res.Matched, r.ID)
			hits[r.ID] = hit
		}
	}
	if len(matched) == 0 {
		return res
	}
	minPrio := *matched[0].Priority
	var w []*Rule
	for _, r := range matched {
		if *r.Priority == minPrio {
			w = append(w, r)
		} else {
			res.Shadowed = append(res.Shadowed, r.ID)
		}
	}
	for _, r := range w[1:] {
		if r.Set != w[0].Set {
			res.Conflict = true
			return res
		}
	}
	res.Winner = w[0]
	res.ContainsHit = hits[w[0].ID]
	return res
}

// MonthOnly reports whether the rule reads dates without a day (C133). The other dates in such a
// document are not its date, so the generic extractor is not asked.
func (r *Rule) MonthOnly() bool { return r.Date != nil && r.Date.monthOnly() }

// Dates applies the winner's date spec to the normalized text (§10.1): every capture is parsed
// with the format or its zero-padded / unpadded variant. It returns the distinct valid dates,
// sorted; the caller applies the date window, then 0 → generic extractor, 1 → the date,
// more → date_ambiguous. A format without a day gives dates without a day (C133).
func (r *Rule) Dates(text string) []dates.Date {
	if r.Date == nil || r.Date.re == nil {
		return nil
	}
	layouts := []string{r.Date.Format, variant(r.Date.Format)}
	seen := map[dates.Date]bool{}
	monthOnly := r.Date.monthOnly()
	for _, m := range r.Date.re.FindAllStringSubmatch(text, -1) {
		value := englishMonth(strings.TrimSpace(m[1]), r.Date.Format)
		for _, l := range layouts {
			if t, err := time.Parse(l, value); err == nil {
				d := dates.FromTime(t)
				if monthOnly {
					d.D = 0
				}
				seen[d] = true
				break
			}
		}
	}
	out := make([]dates.Date, 0, len(seen))
	for d := range seen {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// ShowsDate reports whether the winner's date spec finds something with a digit in the text, also if that is no
// date it can read. Then no other date stands in for it (C222).
func (r *Rule) ShowsDate(text string) bool {
	return r.Date != nil && r.Date.re != nil && slices.ContainsFunc(r.Date.re.FindAllStringSubmatch(text, -1), func(m []string) bool {
		return strings.ContainsAny(m[1], "0123456789")
	})
}

var wordRE = regexp.MustCompile(`\p{L}+`)

// englishMonth writes the German or English name of a month as the format expects it (C133): time.Parse
// knows English names only.
func englishMonth(s, format string) string {
	if !strings.Contains(format, "Jan") {
		return s
	}
	return wordRE.ReplaceAllStringFunc(s, func(w string) string {
		n := dates.Month(w)
		if n == 0 {
			return w
		}
		name := time.Month(n).String()
		if !strings.Contains(format, "January") {
			name = name[:3]
		}
		return name
	})
}

// variant swaps zero-padded and unpadded day/month in a layout ("02.01.2006" ↔ "2.1.2006").
func variant(layout string) string {
	if strings.Contains(layout, "02") || strings.Contains(layout, "01") {
		return strings.NewReplacer("02", "2", "01", "1").Replace(layout)
	}
	padded := strings.NewReplacer("2006", "\x00", "2", "02", "1", "01").Replace(layout)
	return strings.ReplaceAll(padded, "\x00", "2006")
}
