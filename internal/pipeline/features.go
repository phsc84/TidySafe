package pipeline

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/extract"
)

// Recognizing a sender by the text (§10.8 step 2, C44). A document is compared with the texts of
// the references: company number, web address, and the issuer's name. A feature counts only if it
// points to one sender among them. A name that also stands in the invoices of others (a bank, a
// shop, a town) says nothing, however clearly it is printed.

const (
	minTokenRefs   = 2  // a number or address seen in one document only may be a coincidence
	minFeatureRate = 90 // per cent of the references with the feature that belong to one sender
)

var (
	companyIDRE = regexp.MustCompile(`(?i)\b(?:che[- ]?\d{3}[. ]?\d{3}[. ]?\d{3}|(?:de|atu|li|fr|it|nl|lu|ie|gb)[- ]?\d{8,9}[a-z]?)\b`)
	domainRE    = regexp.MustCompile(`(?i)(?:@|\bwww\.|\bhttps?://(?:www\.)?)((?:[a-z0-9-]+\.)+[a-z]{2,8})\b`)
)

// textTokens are the company numbers and web domains in a text, normalized.
func textTokens(text string) map[string]bool {
	out := map[string]bool{}
	for _, m := range companyIDRE.FindAllString(text, -1) {
		out["id:"+strings.ToLower(strings.NewReplacer("-", "", ".", "", " ", "").Replace(m))] = true
	}
	for _, m := range domainRE.FindAllStringSubmatch(text, -1) {
		out["web:"+strings.TrimPrefix(strings.ToLower(m[1]), "www.")] = true
	}
	return out
}

// textProfile is what a reference's text offers for a comparison. It never changes for a file_id.
type textProfile struct {
	read         bool   // false: no text, or none that can be read; the rest then says nothing
	head         string // case-folded
	tokens       map[string]bool
	due, invoice string // printed dates (§10.4, C44); "" if none or not clear
	start        string // the day from which it says it is valid (C266)
}

func (d *Daemon) profile(fileID string) textProfile {
	if p, ok := d.run.texts.profiles[fileID]; ok {
		return p
	}
	text := d.cachedText(fileID)
	p := textProfile{read: text != "", head: foldCase.String(extract.TextHead(text, d.cfg.Policy.Extraction.TextHeadChars)), tokens: textTokens(text)}
	w := dates.Window{Today: dates.FromTime(d.clk.Now()), PastYears: 100, FutureDays: 400}
	due, invoice := dates.Printed(text, w)
	if start := dates.Start(text, w); start.Found {
		p.start = start.Date.String()
	}
	if due.Found {
		p.due = due.Date.String()
	}
	if invoice.Found {
		p.invoice = invoice.Date.String()
	}
	if text != "" {
		d.run.texts.profiles[fileID] = p
	}
	return p
}

// sendersByText returns the issuers (issuerKey) the document's text points to, and the kind of
// key: "issuer_text" if only names decided, else "text". features are what pointed to them, e.g.
// "web:example.org", for the audit trail.
func (d *Daemon) sendersByText(refs []reference, text, head string) (issuers []string, kind string, features []string) {
	names := d.namesIn(refs, head)
	found := map[string]bool{}
	kind = "issuer_text"
	for feature, by := range d.featureHolders(refs, textTokens(text), names) {
		total, best, top := 0, 0, ""
		for issuer, n := range by {
			total += n
			if n > best {
				best, top = n, issuer
			}
		}
		name, isName := strings.CutPrefix(feature, "name:")
		if best*100 < minFeatureRate*total || (!isName && best < minTokenRefs) || (isName && !names[name][top]) {
			continue
		}
		found[top] = true
		features = append(features, feature)
		if !isName {
			kind = "text"
		}
	}
	for i := range found {
		issuers = append(issuers, i)
	}
	sort.Strings(issuers)
	sort.Strings(features)
	return issuers, kind, features
}

// withNames gives each reference the name of its sender as its document writes it. The recorded text can
// be something else: the word a rule looked for ("Kontoauszug"), or the name of the sender that was
// proposed before the user corrected it (C210). Such a text says nothing about the sender; the label
// takes its place if it stands in the document.
func (d *Daemon) withNames(refs []reference) []reference {
	for i, r := range refs {
		if r.issuerText != "" && !namesIssuer(r.issuerText, r.issuer) {
			refs[i].issuerText = d.issuerIn(d.profile(r.fileID).head, r.issuer)
		}
	}
	return refs
}

// namesIssuer reports whether a text from a document is a spelling of the issuer's label. In the label of
// an imported file, other characters stand for the dots ("muster.ch", "Muster-ch").
func namesIssuer(text, issuer string) bool {
	return SameSender(text, issuer) || SameSender(strings.ReplaceAll(text, ".", " "), issuer)
}

// namesIn are the issuer texts of the references that stand in the document, each with the
// issuers that write themselves so.
func (d *Daemon) namesIn(refs []reference, head string) map[string]map[string]bool {
	names := map[string]map[string]bool{}
	for _, r := range refs {
		if utf8.RuneCountInString(r.issuerText) >= d.cfg.Policy.Classification.ArchiveMatch.MinIssuerChars && containsWord(head, r.issuerText) {
			if names[r.issuerText] == nil {
				names[r.issuerText] = map[string]bool{}
			}
			names[r.issuerText][issuerKey(r.issuer)] = true
		}
	}
	return names
}

// featureHolders counts, for each token and name of the document, the references of each issuer
// that have it, too.
func (d *Daemon) featureHolders(refs []reference, tokens map[string]bool, names map[string]map[string]bool) map[string]map[string]int {
	holders := map[string]map[string]int{} // feature → issuer → references
	for _, r := range refs {
		issuer, p := issuerKey(r.issuer), d.profile(r.fileID)
		add := func(feature string) {
			if holders[feature] == nil {
				holders[feature] = map[string]int{}
			}
			holders[feature][issuer]++
		}
		for t := range tokens {
			if p.tokens[t] {
				add(t)
			}
		}
		for n := range names {
			if r.issuerText == n || containsWord(p.head, n) {
				add("name:" + n)
			}
		}
	}
	return holders
}

// contradicts reports whether a document that points to an issuer by its text lacks what the issuer's
// documents always have (C117). An address or a name can also stand in the document of a sender
// TidySafe does not know yet: the user's own e-mail address, or a company that is only mentioned.
//   - The issuer's references (at least minRefs) all name it at the beginning, and the document does not.
//   - The issuer's references have a company number or web address in common, and the document has
//     others, but none of these.
//
// A reference without a text says neither (C247); if the issuer has no other, nothing speaks for it.
func (d *Daemon) contradicts(refs []reference, issuer, text, head string, minRefs int) bool {
	refs = ofIssuer(refs, issuer)
	names, read, named, here := map[string]bool{}, 0, 0, false
	count := map[string]int{}
	for _, r := range refs {
		p := d.profile(r.fileID)
		if !p.read {
			continue
		}
		read++
		if r.issuerText != "" && containsWord(p.head, r.issuerText) {
			names[r.issuerText] = true
			named++
		}
		for t := range p.tokens {
			count[t]++
		}
	}
	for n := range names {
		here = here || containsWord(head, n)
	}
	if read == 0 || len(refs) >= minRefs && named == read && !here {
		return true
	}
	tokens := textTokens(text)
	usual, shared := 0, false
	for t, n := range count {
		if n*100 >= minFeatureRate*read {
			usual++
			shared = shared || tokens[t]
		}
	}
	return usual > 0 && len(tokens) > 0 && !shared
}

// ofIssuer are the references of one issuer (issuerKey).
func ofIssuer(refs []reference, issuer string) []reference {
	var out []reference
	for _, r := range refs {
		if issuerKey(r.issuer) == issuer {
			out = append(out, r)
		}
	}
	return out
}

// issuerKey is the same for all spellings of a label ("Muster", "Muster AG"), so that a label the
// user corrects does not become a second sender (C118).
func issuerKey(label string) string {
	if k := senderKeyOf(label); k != "" {
		return k
	}
	return foldCase.String(label)
}

// issuersOf are the labels of the issuers in a group, the one with the latest reference first.
func issuersOf(group []reference) []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range group {
		if k := issuerKey(r.issuer); !seen[k] {
			seen[k] = true
			out = append(out, r.issuer)
		}
	}
	return out
}
