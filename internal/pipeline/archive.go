package pipeline

import (
	"maps"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/naming"
)

// Archive match (M2.4, §10.8): only when no rule matched, the document's sender keys are
// matched against the references (archived files filed by rule, user, archive match or import).

// refWhere selects the reference set of §10.8 (llm_auto is not a reference until confirmed).
const refWhere = `f.status = 'archived' AND f.method IN ('rule', 'user', 'archive', 'imported')`

// contractOf is the contract key of the file f (C264).
const contractOf = `COALESCE((SELECT hash FROM sender_keys c WHERE c.file_id = f.file_id AND c.kind = 'contract'), '')`

type reference struct {
	fileID, category, issuer, issuerText, docDate, dirPattern, namePattern string
	archivedSeq                                                            int64
	folder                                                                 string // where it lies, without the old folders
	placed                                                                 bool   // the user put it where it is, not TidySafe
	gone                                                                   bool   // the policy does not have its category any more
	contract                                                               string // key of its contract, "" if it prints the number of none (C264)
}

// queryRefs reads references, also those of a category that the policy does not have any more: no new document can
// be filed like them (C184), but they show who their sender is and that it sends several kinds (C252).
func (d *Daemon) queryRefs(q string, args ...any) ([]reference, error) {
	var out []reference
	categories := d.cfg.Policy.Categories
	err := d.rows(`SELECT f.file_id, COALESCE(f.category, ''), COALESCE(f.issuer, ''), COALESCE(f.issuer_text, ''),
		COALESCE(f.doc_date, ''), COALESCE(f.dir_pattern, ''), COALESCE(f.name_pattern, ''), COALESCE(f.archived_seq, 0),
		f.method IN ('user', 'imported'), COALESCE(f.rel_path, ''), `+contractOf+` `+q, args, func(scan func(...any) error) error {
		var r reference
		if err := scan(&r.fileID, &r.category, &r.issuer, &r.issuerText, &r.docDate, &r.dirPattern, &r.namePattern, &r.archivedSeq, &r.placed, &r.folder, &r.contract); err != nil {
			return err
		}
		r.folder = d.cfg.Policy.LiveDir(path.Dir(r.folder))
		if _, ok := categories[r.category]; !ok && r.category != "" {
			r.gone = true
		}
		if b := d.before(); b == "" || r.docDate != "" && r.docDate < b {
			r.dirPattern, r.namePattern = yearlyDir(r.dirPattern, r.docDate), naming.FreeDate(r.namePattern)
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

// yearlyDir reads a folder scheme that was learned with a fixed year ("Strom 2026", §11.1) as one
// for every year.
func yearlyDir(pattern, docDate string) string {
	if date, err := dates.Parse(docDate); err == nil && pattern != "" {
		return naming.DirPattern(pattern, date)
	}
	return pattern
}

// archiveMatch runs steps 1–6 of §10.8. It returns the proposal (category, issuer label,
// issuer_text, learned patterns; the date is resolved by decide) or nil, and journals the
// classification for a match or a signal-term conflict. If only the category is open, the hint
// says what is known about the sender.
func (d *Daemon) archiveMatch(s *study) (*decide.Proposal, *senderHint) {
	am := d.cfg.Policy.Classification.ArchiveMatch
	if !am.Enabled {
		return nil, nil
	}
	m := archiveMatcher{d: d, s: s, head: foldCase.String(s.facts.TextHead), features: []string{}}
	if !m.findGroup() {
		return nil, nil
	}
	m.latestFirst()
	m.date = d.docDate(s, m.group[0].category)
	m.keepRecent(am.AmbiguityLookbackDays)
	if issuers := issuersOf(m.group); len(issuers) > 1 { // several senders share the IBAN (C44)
		one := m.byText(m.group)
		if one == nil {
			one = latestSender(m.group, m.date)
		}
		if one == nil || m.contradicted(one) {
			if m.elsewhere() {
				return nil, nil
			}
			return d.severalSenders(s, m.kind, m.group, issuers), nil
		}
		m.group = one
	}
	return m.propose()
}

// archiveMatcher looks for the sender of a document among the references of the archive.
type archiveMatcher struct {
	d        *Daemon
	s        *study
	head     string // of the text, folded
	kind     string // of the key that led to the group
	group    []reference
	all      []reference // every reference, to compare the text with
	features []string    // of the text, that led to the group
	date     string      // of the document, "" if it is not known
	contract string      // key of the contract whose number the document prints, "" if there is none
}

// findGroup runs steps 1–2: the references with the same contract (C264), else with the same IBAN, unless the text
// speaks of another sender (C211), else those the text points to. While the text of a reference is lost, nothing can
// be found out (C247).
func (m *archiveMatcher) findGroup() bool {
	d, fileID := m.d, m.s.fileID
	var err error
	if m.all, err = d.queryRefs(`FROM files f WHERE f.file_id != ? AND `+refWhere, fileID); err != nil {
		return false
	}
	if slices.ContainsFunc(m.all, func(r reference) bool { return d.textLost(r.fileID) }) {
		d.log.Warn("the archive is not asked for the sender: the text of a reference has to be read again")
		return false
	}
	m.all = d.withNames(m.all)
	if own := d.contractKey(m.s.facts.Text); len(own) > 0 {
		m.contract = own[0].Hash
		if m.group = m.withKey(own[0]); len(m.group) > 0 && !m.foreign() {
			m.kind = config.KeyContract
			return true
		}
	}
	for _, k := range d.senderKeys(m.s.facts.IBANs) {
		if m.group = m.withKey(k); len(m.group) > 0 && !m.ofAnother() {
			m.kind = k.Kind
			m.group = m.sameContract(m.group)
			return len(m.group) > 0
		}
	}
	m.group = m.sameContract(m.byText(nil))
	return len(m.group) > 0
}

// withKey are the references with a key of the document.
func (m *archiveMatcher) withKey(k event.SenderKey) []reference {
	refs, err := m.d.queryRefs(`FROM sender_keys s JOIN files f ON f.file_id = s.file_id
		WHERE s.kind = ? AND s.hash = ? AND f.file_id != ? AND `+refWhere, k.Kind, k.Hash, m.s.fileID)
	if err != nil {
		return nil
	}
	return m.d.withNames(refs)
}

// sameContract leaves out the references of another contract (C264): their name and payment method are those of that
// contract. If the document prints the number of none, nothing says that it is of theirs.
func (m *archiveMatcher) sameContract(refs []reference) []reference {
	return slices.DeleteFunc(slices.Clone(refs), func(r reference) bool { return r.contract != "" && r.contract != m.contract })
}

// ofAnother reports whether the text speaks against the senders with the document's IBAN (C211): it
// points to another known sender, or it lacks what the documents of each of them have. The IBAN can also
// be the one a payment went to, in a letter of somebody else.
func (m *archiveMatcher) ofAnother() bool {
	issuers, _, _ := m.d.sendersByText(m.all, m.s.facts.Text, m.head)
	for _, i := range issuers {
		if len(ofIssuer(m.group, i)) == 0 {
			return true
		}
	}
	return m.foreign()
}

// foreign reports whether the text lacks what the documents of each sender in the group have.
func (m *archiveMatcher) foreign() bool {
	for _, label := range issuersOf(m.group) {
		if !m.contradicted(ofIssuer(m.group, issuerKey(label))) {
			return false
		}
	}
	return true
}

// contradicted reports whether the text lacks what the documents of this sender with an IBAN have.
func (m *archiveMatcher) contradicted(sender []reference) bool {
	return m.d.contradicts(m.all, issuerKey(sender[0].issuer), m.s.facts.Text, m.head, 1)
}

// byText returns the references of the one sender the text points to: of all of them, or only
// between those of among, which share an IBAN; nil if it is not one.
func (m *archiveMatcher) byText(among []reference) []reference {
	text := m.s.facts.Text
	issuers, kind, found := m.d.sendersByText(m.all, text, m.head)
	if among != nil {
		var in []string
		for _, i := range issuers {
			if len(ofIssuer(among, i)) > 0 {
				in = append(in, i)
			}
		}
		issuers = in
	}
	if len(issuers) != 1 {
		return nil
	}
	m.features = append(m.features, found...)
	if among != nil {
		return ofIssuer(among, issuers[0])
	}
	if m.d.contradicts(m.all, issuers[0], text, m.head, minTokenRefs) {
		return nil
	}
	m.kind = kind
	return ofIssuer(m.all, issuers[0])
}

func (m *archiveMatcher) latestFirst() {
	sort.Slice(m.group, func(i, j int) bool {
		a, b := m.group[i], m.group[j]
		if a.docDate != b.docDate {
			return a.docDate > b.docDate
		}
		return a.archivedSeq > b.archivedSeq
	})
}

// keepRecent runs step 3: only the references dated within the lookback of the newest one, which is the first. For
// an old document that comes late, those of its own time stay, too (C256).
func (m *archiveMatcher) keepRecent(lookbackDays int) {
	group := m.group
	newest, err := dates.Parse(group[0].docDate)
	if err != nil {
		return
	}
	cut := newest.First().AddDays(-lookbackDays).String()
	from, to := "", ""
	if old := ofItsTime(group, m.date, refDate); len(old) > 0 {
		from, to = old[0].docDate, old[0].docDate
		if day, err := dates.Parse(from); err == nil && from <= m.date {
			from = day.First().AddDays(-lookbackDays).String()
		} else if err == nil {
			to = day.Last().AddDays(lookbackDays).String()
		}
	}
	kept := make([]reference, 0, len(group))
	for _, r := range group {
		if r.docDate == "" || r.docDate >= cut || from <= r.docDate && r.docDate <= to {
			kept = append(kept, r)
		}
	}
	m.group = kept
}

func refDate(r reference) string { return r.docDate }

// propose runs steps 4–6 for the references of one sender.
func (m *archiveMatcher) propose() (*decide.Proposal, *senderHint) {
	d, p := m.d, m.d.cfg.Policy
	cats := map[string]bool{}
	for _, r := range m.group {
		if !r.gone {
			cats[r.category] = true
		}
	}
	catList := slices.Sorted(maps.Keys(cats))
	ref := m.group[0] // step 6: the latest document of the group
	schemeRef, others := ref.fileID, []string(nil)
	hint := &senderHint{issuer: ref.issuer, issuerText: ref.issuerText, categories: catList, refs: m.group}
	if slices.ContainsFunc(m.group, func(r reference) bool { return r.gone }) { // the next one can be of that kind
		return nil, hint
	}
	if p.Categories[ref.category].SeparateBy != "" { // its scheme belongs to its account or client (C42)
		own := d.ownScheme(ref.category, m.s.fileID, m.date)
		ref.dirPattern, ref.namePattern = own.Dir, own.Name
		schemeRef = own.Ref
	} else {
		ref.namePattern = d.clearName(m.group, m.s.facts.Text, m.date)
		ref.dirPattern, others = d.nextFolder(ref.category, m.group, m.s.facts.Text, m.date)
	}
	found := d.classification(m.s.name, "archive", ref.category, ref.issuer)
	found.RefFileID, found.DirPattern, found.NamePattern, found.SchemeRef = new(ref.fileID), new(ref.dirPattern), new(ref.namePattern), new(schemeRef)
	found.ByArchive = &event.ByArchive{RefSeq: ref.archivedSeq, KeyKind: m.kind, GroupSize: len(m.group), GroupCategories: catList, Features: m.features}

	// Step 4: an ambiguous sender is not matched; the LLM gets the categories as a hint.
	if len(cats) > 1 {
		return nil, hint
	}
	if m.elsewhere() { // the category is open, too (C265)
		hint.categories = nil
		return nil, hint
	}
	m.s.datedLike(m.group)
	// Step 5: a signal term of another category and none of the reference's category.
	if signalConflict(m.head, ref.category, p.Categories) {
		found.SignalConflict, hint.rejected = true, true
		m.s.note(found)
		return nil, hint
	}
	m.s.note(found)
	return &decide.Proposal{Method: "archive", Category: ref.category, Issuer: ref.issuer, IssuerText: ref.issuerText,
		DirPattern: ref.dirPattern, NamePattern: ref.namePattern, Dirs: others}, nil
}

// elsewhere reports whether documents that are no references speak against the folders of the group (C265): an
// archived document in another main folder is clearly more similar, or the sender also has documents in another main
// folder whose category TidySafe does not know, and none of the group is similar. The number of a contract says whose
// a document is but not what it is, so a similar one in the group is always needed for it. The other references of the
// sender do not count here: which of them have a say is decided by their time (keepRecent).
func (m *archiveMatcher) elsewhere() bool {
	home, mine, known := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, r := range m.group {
		home[foldCase.String(topFolder(r.folder))], mine[r.fileID] = true, true
	}
	for _, label := range issuersOf(m.group) {
		for _, r := range ofIssuer(m.all, issuerKey(label)) {
			known[r.fileID] = true
		}
	}
	here, there, untold := 0, 0, m.kind == config.KeyContract
	for _, pr := range m.d.similarTo(m.s) {
		switch {
		case mine[pr.fileID]:
			here = max(here, pr.similarity)
		case known[pr.fileID]:
		case !home[foldCase.String(topFolder(pr.dir))]:
			there = max(there, pr.similarity)
			untold = untold || pr.category == "" && (pr.evidence || pr.contract != "" && pr.contract == m.contract)
		}
	}
	return there >= minSimilarity && there > here+equallySimilar || untold && here < minSimilarity
}

// latestSender restricts a group (latest first) to the issuer of its latest three references, e.g.
// after the user changed the label of a sender; nil if they differ, or if an old document of this date comes from a
// time with another one (C256).
func latestSender(group []reference, date string) []reference {
	if len(group) < 3 || len(issuersOf(append(slices.Clone(group[:3]), ofItsTime(group, date, refDate)...))) > 1 {
		return nil
	}
	return ofIssuer(group, issuerKey(group[0].issuer))
}

// severalSenders proposes what is certain although the sender is not: the category, if all agree,
// and the possible senders. The document goes to review (sender_open).
func (d *Daemon) severalSenders(s *study, kind string, group []reference, issuers []string) *decide.Proposal {
	for _, r := range group {
		if r.gone || r.category != group[0].category || d.cfg.Policy.Categories[r.category].SeparateBy != "" {
			return nil
		}
	}
	found := d.classification(s.name, "archive", group[0].category, "")
	found.RefFileID, found.DirPattern, found.NamePattern = new(""), new(""), new("")
	found.ByArchive = &event.ByArchive{KeyKind: kind, GroupSize: len(group), GroupCategories: []string{group[0].category}}
	s.note(found)
	return &decide.Proposal{Method: "archive", Category: group[0].category, Issuers: issuers}
}

// signalConflict: text_head (case-folded) contains a signal term of another category and none
// of category's own (§10.8 step 5, §7.5).
func signalConflict(head, category string, cats map[string]config.Category) bool {
	if hasSignal(head, cats[category]) {
		return false
	}
	for id, c := range cats {
		if id != category && hasSignal(head, c) {
			return true
		}
	}
	return false
}

// hasSignal: text_head (case-folded) contains a signal term of the category.
func hasSignal(head string, c config.Category) bool {
	for _, term := range c.SignalTerms {
		if t := foldCase.String(term); t != "" && strings.Contains(head, t) {
			return true
		}
	}
	return false
}
