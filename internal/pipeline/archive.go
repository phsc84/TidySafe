package pipeline

import (
	"sort"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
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
		out = append(out, r)
	}
	return out, rows.Err()
}

// archiveMatch runs steps 1–6 of §10.8. It returns the proposal (category, issuer label,
// issuer_text, learned patterns; the date is resolved by decide) or nil, and journals the
// classification for a match or a signal-term conflict.
func (d *Daemon) archiveMatch(fileID, name string, f extract.Facts) *decide.Proposal {
	p := d.cfg.Policy
	am := p.Classification.ArchiveMatch
	if !am.Enabled {
		return nil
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
	if kind == "" {
		texts, err := d.ix.DB().Query(`SELECT DISTINCT f.issuer_text FROM files f WHERE ` + refWhere + ` AND f.issuer_text IS NOT NULL AND f.issuer_text != ''`)
		if err != nil {
			return nil
		}
		best := ""
		for texts.Next() {
			var it string
			texts.Scan(&it)
			if len([]rune(it)) >= am.MinIssuerChars && len(it) > len(best) && containsWord(head, it) {
				best = it
			}
		}
		texts.Close()
		if best == "" {
			return nil
		}
		refs, err := d.queryRefs(`FROM files f WHERE f.issuer_text = ? AND f.file_id != ? AND `+refWhere, best, fileID)
		if err != nil || len(refs) == 0 {
			return nil
		}
		group, kind = refs, "issuer_text"
	}

	// Step 3: references dated within the lookback of the newest one.
	sort.Slice(group, func(i, j int) bool {
		if group[i].docDate != group[j].docDate {
			return group[i].docDate > group[j].docDate
		}
		return group[i].archivedSeq > group[j].archivedSeq
	})
	if newest, err := time.Parse("2006-01-02", group[0].docDate); err == nil {
		cut := newest.AddDate(0, 0, -am.AmbiguityLookbackDays).Format("2006-01-02")
		kept := group[:0]
		for _, r := range group {
			if r.docDate == "" || r.docDate >= cut {
				kept = append(kept, r)
			}
		}
		group = kept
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
	ref := group[0]                                  // step 6: the latest document of the group
	if p.Categories[ref.category].SeparateBy != "" { // its scheme belongs to its account or client (C42)
		s := d.ownScheme(ref.category, fileID)
		ref.dirPattern, ref.namePattern = s.Dir, s.Name
	}
	data := map[string]any{"original_name": name, "method": "archive", "matched_rules": []string{}, "shadowed_rules": []string{},
		"rule_id": "", "category": ref.category, "issuer": ref.issuer, "fingerprint": d.fingerprint,
		"ref_file_id": ref.fileID, "ref_seq": ref.archivedSeq, "key_kind": kind, "group_size": len(group),
		"group_categories": catList, "archive_signal_conflict": false,
		"dir_pattern": ref.dirPattern, "name_pattern": ref.namePattern}

	// Step 4: an ambiguous sender is not matched (the LLM gets the categories as a hint, M3).
	if len(cats) > 1 {
		return nil
	}
	// Step 5: a signal term of another category and none of the reference's category.
	if signalConflict(head, ref.category, p.Categories) {
		data["archive_signal_conflict"] = true
		d.runEvent("classification", fileID, data)
		return nil
	}
	if _, err := d.runEvent("classification", fileID, data); err != nil {
		return nil
	}
	return &decide.Proposal{Method: "archive", Category: ref.category, Issuer: ref.issuer, IssuerText: ref.issuerText,
		DirPattern: ref.dirPattern, NamePattern: ref.namePattern}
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
