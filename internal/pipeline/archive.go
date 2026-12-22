package pipeline

import (
	"sort"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/naming"
)

// Archive match (M2.4, §10.8): only when no rule matched, the document's sender keys are
// matched against the references (archived files filed by rule, user, archive match or import).

// refWhere selects the reference set of §10.8 (llm_auto is not a reference until confirmed).
const refWhere = `f.status = 'archived' AND f.method IN ('rule', 'user', 'archive', 'imported')`

type reference struct {
	fileID, category, issuer, issuerText, docDate, dirPattern, namePattern string
	archivedSeq                                                            int64
}

func (d *Daemon) queryRefs(q string, args ...any) ([]reference, error) {
	rows, err := d.ix.DB().Query(`SELECT f.file_id, COALESCE(f.category, ''), COALESCE(f.issuer, ''), COALESCE(f.issuer_text, ''),
		COALESCE(f.doc_date, ''), COALESCE(f.dir_pattern, ''), COALESCE(f.name_pattern, ''), COALESCE(f.archived_seq, 0) `+q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []reference
	for rows.Next() {
		var r reference
		if err := rows.Scan(&r.fileID, &r.category, &r.issuer, &r.issuerText, &r.docDate, &r.dirPattern, &r.namePattern, &r.archivedSeq); err != nil {
			return nil, err
		}
		if b := d.before(); b != "" && (r.docDate == "" || r.docDate >= b) {
			continue
		}
		r.dirPattern = yearlyDir(r.dirPattern, r.docDate)
		out = append(out, r)
	}
	return out, rows.Err()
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
func (d *Daemon) archiveMatch(fileID, name string, f extract.Facts) (*decide.Proposal, *senderHint) {
	p := d.cfg.Policy
	am := p.Classification.ArchiveMatch
	if !am.Enabled {
		return nil, nil
	}
	head := foldCase.String(f.TextHead)

	// Steps 1–2: the strongest key kind with a matching reference (qr_iban comes with M4).
	var group []reference
	kind := ""
	for _, k := range d.senderKeys(f.IBANs) {
		refs, err := d.queryRefs(`FROM sender_keys s JOIN files f ON f.file_id = s.file_id
			WHERE s.kind = ? AND s.hash = ? AND f.file_id != ? AND `+refWhere, k["kind"], k["hash"], fileID)
		if err == nil && len(refs) > 0 {
			group, kind = refs, k["kind"].(string)
			break
		}
	}
	var all []reference // loaded when the text has to decide
	features := []string{}
	byText := func(among []reference) []reference {
		issuers, k, found := d.sendersByText(all, f.Text, head)
		if among != nil { // only between the senders that share an IBAN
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
		features = append(features, found...)
		if among != nil {
			return ofIssuer(among, issuers[0])
		}
		if d.contradicts(all, issuers[0], f.Text, head) {
			return nil
		}
		kind = k
		return ofIssuer(all, issuers[0])
	}
	if kind == "" || len(issuersOf(group)) > 1 {
		var err error
		if all, err = d.queryRefs(`FROM files f WHERE f.file_id != ? AND `+refWhere, fileID); err != nil {
			return nil, nil
		}
	}
	if kind == "" {
		if group = byText(nil); len(group) == 0 {
			return nil, nil
		}
	}

	// Step 3: references dated within the lookback of the newest one.
	sort.Slice(group, func(i, j int) bool {
		if group[i].docDate != group[j].docDate {
			return group[i].docDate > group[j].docDate
		}
		return group[i].archivedSeq > group[j].archivedSeq
	})
	if newest, err := dates.Parse(group[0].docDate); err == nil {
		cut := newest.First().AddDays(-am.AmbiguityLookbackDays).String()
		kept := group[:0]
		for _, r := range group {
			if r.docDate == "" || r.docDate >= cut {
				kept = append(kept, r)
			}
		}
		group = kept
	}
	if issuers := issuersOf(group); len(issuers) > 1 { // several senders share the IBAN (C44)
		one := byText(group)
		if one == nil {
			one = latestSender(group)
		}
		if one == nil {
			return d.severalSenders(fileID, name, kind, group, issuers), nil
		}
		group = one
	}
	cats := map[string]bool{}
	for _, r := range group {
		cats[r.category] = true
	}
	catList := make([]string, 0, len(cats))
	for c := range cats {
		catList = append(catList, c)
	}
	sort.Strings(catList)
	schemeRef := group[0].fileID
	ref := group[0] // step 6: the latest document of the group
	hint := &senderHint{issuer: ref.issuer, issuerText: ref.issuerText, categories: catList, refs: group}
	if p.Categories[ref.category].SeparateBy != "" { // its scheme belongs to its account or client (C42)
		s := d.ownScheme(ref.category, fileID)
		ref.dirPattern, ref.namePattern = s.Dir, s.Name
		schemeRef = s.Ref
	}
	data := map[string]any{"original_name": name, "method": "archive", "matched_rules": []string{}, "shadowed_rules": []string{},
		"rule_id": "", "category": ref.category, "issuer": ref.issuer, "fingerprint": d.fingerprint,
		"ref_file_id": ref.fileID, "ref_seq": ref.archivedSeq, "key_kind": kind, "group_size": len(group),
		"group_categories": catList, "archive_signal_conflict": false,
		"dir_pattern": ref.dirPattern, "name_pattern": ref.namePattern, "scheme_ref": schemeRef, "features": features}

	// Step 4: an ambiguous sender is not matched; the LLM gets the categories as a hint.
	if len(cats) > 1 {
		return nil, hint
	}
	// Step 5: a signal term of another category and none of the reference's category.
	if signalConflict(head, ref.category, p.Categories) {
		data["archive_signal_conflict"] = true
		d.runEvent("classification", fileID, data)
		return nil, hint
	}
	if _, err := d.runEvent("classification", fileID, data); err != nil {
		return nil, nil
	}
	return &decide.Proposal{Method: "archive", Category: ref.category, Issuer: ref.issuer, IssuerText: ref.issuerText,
		DirPattern: ref.dirPattern, NamePattern: ref.namePattern}, nil
}

// latestSender restricts a group (latest first) to the issuer of its latest three references, e.g.
// after the user changed the label of a sender; nil if they differ.
func latestSender(group []reference) []reference {
	if len(group) < 3 || len(issuersOf(group[:3])) > 1 {
		return nil
	}
	return ofIssuer(group, issuerKey(group[0].issuer))
}

// severalSenders proposes what is certain although the sender is not: the category, if all agree,
// and the possible senders. The document goes to review (sender_open).
func (d *Daemon) severalSenders(fileID, name, kind string, group []reference, issuers []string) *decide.Proposal {
	for _, r := range group {
		if r.category != group[0].category || d.cfg.Policy.Categories[r.category].SeparateBy != "" {
			return nil
		}
	}
	if _, err := d.runEvent("classification", fileID, map[string]any{"original_name": name, "method": "archive", "matched_rules": []string{},
		"shadowed_rules": []string{}, "rule_id": "", "category": group[0].category, "issuer": "", "fingerprint": d.fingerprint,
		"ref_file_id": "", "ref_seq": 0, "key_kind": kind, "group_size": len(group), "group_categories": []string{group[0].category},
		"archive_signal_conflict": false, "dir_pattern": "", "name_pattern": ""}); err != nil {
		return nil
	}
	return &decide.Proposal{Method: "archive", Category: group[0].category, Issuers: issuers}
}

// signalConflict: text_head (case-folded) contains a signal term of another category and none
// of category's own (§10.8 step 5, §7.5).
func signalConflict(head, category string, cats map[string]config.Category) bool {
	has := func(id string) bool {
		for _, term := range cats[id].SignalTerms {
			if t := foldCase.String(term); t != "" && strings.Contains(head, t) {
				return true
			}
		}
		return false
	}
	if has(category) {
		return false
	}
	for id := range cats {
		if id != category && has(id) {
			return true
		}
	}
	return false
}
