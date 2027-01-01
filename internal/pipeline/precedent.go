package pipeline

import (
	"math"
	"path"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/naming"
)

// Precedents (§10.9, C125). Every archived document can say where a similar one belongs, also one
// whose folder and name follow no template. Recurring documents of a sender differ mainly in their
// numbers, so the words of the beginning are compared. A precedent only proposes.

// Thresholds in per mille, chosen with the self-test on a real archive (§10.9): the folder of the most
// similar document was right for 92 % of the documents, and nine in ten got one.
const (
	minSimilarity         = 400
	minSimilarityEvidence = 200 // with the same IBAN, company number or web domain
	comparedPrecedents    = 5
)

// form is what an archived text offers for the comparison. It never changes for a file_id.
type form struct {
	words  []int32 // of the beginning, without digits: sorted numbers from forms.ids
	tokens map[string]bool
}

// forms holds the forms of the archived documents and how many of them have each word.
type forms struct {
	byID map[string]form
	ids  map[string]int32
	df   []int32
}

// archiveTexts is what the worker remembers of the texts of archived documents. They never change.
type archiveTexts struct {
	profiles map[string]textProfile // of the references, by file ID (features.go)
	forms    *forms                 // beginnings of all documents
}

func newArchiveTexts() archiveTexts {
	return archiveTexts{profiles: map[string]textProfile{}, forms: &forms{byID: map[string]form{}, ids: map[string]int32{}}}
}

// words are the different words of a text without digits, case-folded.
func (fs *forms) words(head string) []int32 {
	seen := map[int32]bool{}
	for _, w := range strings.FieldsFunc(head, func(r rune) bool { return !unicode.IsLetter(r) }) {
		if len(w) < 3 {
			continue
		}
		id, ok := fs.ids[w]
		if !ok {
			id = int32(len(fs.ids))
			fs.ids[w] = id
			fs.df = append(fs.df, 0)
		}
		seen[id] = true
	}
	out := make([]int32, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// weight of a word: rare words say more. A word of every document keeps some, for a small archive.
func (fs *forms) weight(id int32) float64 {
	return math.Log(1 + float64(len(fs.byID)+1)/float64(fs.df[id]+1))
}

// similarity is the cosine of two forms in per mille.
func (fs *forms) similarity(a, b []int32) int {
	var both, na, nb float64
	for _, id := range a {
		w := fs.weight(id)
		na += w * w
	}
	j := 0
	for _, id := range b {
		w := fs.weight(id)
		nb += w * w
		for j < len(a) && a[j] < id {
			j++
		}
		if j < len(a) && a[j] == id {
			both += w * w
		}
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return int(math.Round(1000 * both / math.Sqrt(na*nb)))
}

// precedent is an archived document similar to the one at hand.
type precedent struct {
	fileID, category string
	issuer           string // "" = not known
	date             dates.Date
	dirPattern       string
	name             string // without extension
	similarity       int
	evidence         bool // same IBAN, company number or web domain
}

// similarDocs compares a document with every archived one that a user has put in its place, the most
// similar first. Documents only the language model has filed do not count (§10.8 References).
func (d *Daemon) similarDocs(fileID string, f extract.Facts) ([]precedent, error) {
	p := d.cfg.Policy
	keys := map[string]bool{}
	for _, k := range d.senderKeys(f.IBANs) {
		keys[k.Hash] = true
	}
	type row struct{ id, rel, category, issuer, date, hash string }
	var all []row
	err := d.rows(`SELECT f.file_id, f.rel_path, COALESCE(f.category, ''), COALESCE(f.issuer, ''), COALESCE(f.doc_date, ''),
			COALESCE((SELECT GROUP_CONCAT(hash) FROM sender_keys s WHERE s.file_id = f.file_id AND s.kind = 'iban'), '')
		FROM files f WHERE f.status = 'archived' AND f.rel_path IS NOT NULL AND f.file_id <> ?
			AND (f.method IS NULL OR f.method IN ('rule', 'user', 'archive', 'imported'))`, []any{fileID}, func(scan func(...any) error) error {
		var r row
		err := scan(&r.id, &r.rel, &r.category, &r.issuer, &r.date, &r.hash)
		all = append(all, r)
		return err
	})
	if err != nil {
		return nil, err
	}
	fs := d.run.texts.forms
	for _, r := range all {
		if _, ok := fs.byID[r.id]; ok {
			continue
		}
		text := d.cachedText(r.id)
		if text == "" {
			continue // not read yet
		}
		fm := form{words: fs.words(foldCase.String(extract.TextHead(text, p.Extraction.TextHeadChars))), tokens: textTokens(text)}
		fs.byID[r.id] = fm
		for _, id := range fm.words {
			fs.df[id]++
		}
	}
	mine, tokens := fs.words(foldCase.String(f.TextHead)), textTokens(f.Text)
	before := d.before()
	var out []precedent
	for _, r := range all {
		fm, ok := fs.byID[r.id]
		if !ok {
			continue
		}
		dir, err := naming.CheckDirOverride(p.LiveDir(path.Dir(r.rel)))
		if err != nil || !p.Paths.InArchive(dir) {
			continue // a folder TidySafe cannot file into (§11.1)
		}
		date := archivedDate(r.rel, r.date)
		if before != "" && (date == dates.Date{} || date.String() >= before) {
			continue
		}
		pattern := naming.DirPattern(dir, date)
		if pattern == "" {
			continue // a folder for one month only (C205)
		}
		pr := precedent{fileID: r.id, category: r.category, issuer: r.issuer, date: date, similarity: fs.similarity(mine, fm.words),
			name: baseName(r.rel), dirPattern: pattern, evidence: r.hash != "" && keys[r.hash]}
		for t := range tokens {
			pr.evidence = pr.evidence || fm.tokens[t]
		}
		out = append(out, pr)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].similarity > out[j].similarity })
	return out, nil
}

// foundPrecedent is a proposal from similar documents before the model and the schemes complete it.
type foundPrecedent struct {
	decide.Proposal
	like             []precedent // those in the proposed folder, the most similar first
	similarity       int
	senderCategories []string // the known sender sends documents of several categories
}

// findPrecedent proposes the folder of the most similar archived document, with what is known about its
// category; the rest is for the model or the user. nil if none is similar enough.
func (d *Daemon) findPrecedent(fileID string, f extract.Facts, hint *senderHint) *foundPrecedent {
	p := d.cfg.Policy
	if !p.Classification.ArchiveMatch.Enabled {
		return nil
	}
	if hint != nil && hint.rejected {
		return nil // a signal term rejected the category of this sender (§10.8 step 5); its documents are the similar ones
	}
	docs, err := d.similarDocs(fileID, f)
	if err != nil {
		d.log.Warn("similar documents not looked up", "file_id", fileID, "error", errorCode(err))
		return nil
	}
	var near []precedent
	for _, pr := range docs {
		if len(near) == comparedPrecedents || pr.similarity < minSimilarityEvidence {
			break
		}
		if pr.evidence || pr.similarity >= minSimilarity {
			near = append(near, pr)
		}
	}
	if len(near) == 0 {
		return nil
	}
	best := near[0]
	out := &foundPrecedent{Proposal: decide.Proposal{Method: "precedent", DirPattern: best.dirPattern}, similarity: best.similarity}
	for _, pr := range near {
		if pr.dirPattern != best.dirPattern {
			if !slices.Contains(out.Dirs, pr.dirPattern) {
				out.Dirs = append(out.Dirs, pr.dirPattern)
			}
			continue
		}
		out.like = append(out.like, pr)
	}
	out.Category = d.precedentCategory(out.like, docs)
	if hint != nil { // the archive knows the sender; only the category was open
		out.Issuer, out.IssuerText = hint.issuer, hint.issuerText
		out.senderCategories = hint.categories
	}
	return out // the sender stays open: §10.8 has looked for it with better evidence than a similar form
}

// finishPrecedent adds what the model read (nil: not asked) and the schemes for folder and name.
func (d *Daemon) finishPrecedent(s *study, out *foundPrecedent, model *decide.LLM) *decide.Proposal {
	p, fromModel := d.cfg.Policy, []string{}
	before := out.Proposal
	out.Proposal = decide.Complete(before, model)
	if before.Category != out.Category {
		fromModel = append(fromModel, "category")
	}
	if before.Issuer != out.Issuer {
		fromModel = append(fromModel, "sender")
	}
	if c, ok := p.Categories[out.Category]; ok {
		own := Scheme{}
		if c.SeparateBy != "" { // the folder of the account or client is certain (C42), or the user enters it (C208)
			if own = d.ownScheme(out.Category, s.fileID, d.docDate(s, out.Category)); own.Dir == "" {
				out.Dirs = append([]string{out.DirPattern}, out.Dirs...) // to choose from
			}
			out.DirPattern, out.NamePattern = own.Dir, own.Name
		}
		if out.NamePattern == "" && !p.HasPayment(out.Category) && (c.SeparateBy == "" || own.Dir != "") {
			out.NamePattern = d.precedentName(out.like, out.Category, out.Issuer)
		}
		if slices.Contains(d.categoriesOf(out.DirPattern), out.Category) {
			out.DirPattern = "" // the own folder of the category
		}
	}
	refs := []string{}
	for _, pr := range out.like[:min(3, len(out.like))] {
		refs = append(refs, pr.fileID)
	}
	found := d.classification(s.name, "precedent", out.Category, out.Issuer)
	found.RefFileID, found.SenderCategories = new(refs[0]), append([]string{}, out.senderCategories...)
	found.DirPattern, found.NamePattern = new(out.DirPattern), new(out.NamePattern)
	found.ByPrecedent = &event.ByPrecedent{RefFileIDs: refs, SimilarityPM: out.similarity, FromModel: fromModel}
	s.note(found)
	return &out.Proposal
}

// precedentCategory is the category of the documents in the folder: that of a reference among the
// similar ones, else the only one whose folder it is, else the only one of the references in the folder,
// else the only one below the main folder. "" if that does not decide.
func (d *Daemon) precedentCategory(like, all []precedent) string {
	for _, pr := range like {
		if _, ok := d.cfg.Policy.Categories[pr.category]; ok {
			return pr.category
		}
	}
	dir := like[0].dirPattern
	only := func(ids []string) string {
		slices.Sort(ids)
		if ids = slices.Compact(ids); len(ids) == 1 {
			return ids[0]
		}
		return ""
	}
	if id := only(d.categoriesOf(dir)); id != "" {
		return id
	}
	var used, below []string
	for _, pr := range all {
		if _, ok := d.cfg.Policy.Categories[pr.category]; ok && pr.dirPattern == dir {
			used = append(used, pr.category)
		}
	}
	if id := only(used); id != "" {
		return id
	}
	for id, c := range d.cfg.Policy.Categories {
		if strings.EqualFold(topFolder(c.Dir), topFolder(dir)) {
			below = append(below, id)
		}
	}
	return only(below)
}

// precedentName is the name scheme at least two of the documents share; it must show the date. The sender in
// a name is that of its own document, not the one at hand (C209).
func (d *Daemon) precedentName(like []precedent, category, issuer string) string {
	count := map[string]int{}
	for _, pr := range like {
		sender := issuer
		if pr.issuer != "" {
			sender = pr.issuer
		}
		s := d.nameScheme(pr.name, category, sender, pr.date, d.cachedAccountLabel(pr.fileID))
		if count[s]++; count[s] >= 2 && (strings.Contains(s, "{date}") || strings.Contains(s, "{year}")) {
			return naming.FreeDate(s)
		}
	}
	return ""
}
