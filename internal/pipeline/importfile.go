package pipeline

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/naming"
)

// Taking a document of the archive into the index (§10.8, §12.7).

// importTarget says what an archived file is, from its folder and name.
type importTarget struct {
	category                string
	parsed                  naming.Parsed
	dirPattern, namePattern string // the sender's learned scheme, if the file follows it
	payment                 string // an invoice named by payment (C44)
	issuerText              string // "" = looked for in the text
}

// importTarget: the folder matches exactly one category's dir and the name parses with that
// category's template (§10.8), or folder and name follow the learned scheme of one of the
// sender's references (§12.7); nil otherwise. The date may be older than the date window, but
// not later than its end: a mistyped year would stay the sender's latest reference for good.
func (d *Daemon) importTarget(rel string, schemes []scheme) *importTarget {
	p := d.cfg.Policy
	dir, base := p.LiveDir(path.Dir(rel)), baseName(rel)
	latest := dates.FromTime(d.clk.Now().In(p.Location).AddDate(0, 0, p.Extraction.DateWindow.FutureDays))
	parse := func(category, tpl string) (naming.Parsed, bool) {
		parsed, ok := naming.ParseName(tpl, category, p.Categories[category].Label, p.Accounts, base)
		return parsed, ok && parsed.Date.String() <= latest.String()
	}
	cats := d.categoriesOf(dir)
	if len(cats) > 1 {
		return nil
	}
	if len(cats) == 1 && p.HasPayment(cats[0]) {
		paid, ok := naming.ParsePaid(base, p.Payments)
		if !ok || paid.Date.String() > latest.String() {
			return nil
		}
		return &importTarget{category: cats[0], parsed: naming.Parsed{Issuer: paid.Sender, Date: paid.Date}, payment: paid.Payment}
	}
	if len(cats) == 1 {
		if parsed, ok := parse(cats[0], p.NameTemplates[p.Categories[cats[0]].Template]); ok {
			return &importTarget{category: cats[0], parsed: parsed}
		}
	}
	var found *importTarget
	for _, s := range schemes {
		c, ok := p.Categories[s.category]
		if !ok {
			continue
		}
		dirTpl, nameTpl := c.Dir, p.NameTemplates[c.Template]
		if s.dirPattern != "" {
			dirTpl = s.dirPattern
		}
		if s.namePattern != "" {
			nameTpl = s.namePattern
		}
		if !naming.DirMatches(dirTpl, dir) {
			continue
		}
		parsed, ok := parse(s.category, nameTpl)
		if label, err := naming.Sanitize(s.issuer); !ok || err != nil || parsed.Issuer != label {
			continue // another sender's scheme
		}
		if found != nil && found.category != s.category {
			return nil
		}
		found = &importTarget{category: s.category, parsed: parsed, dirPattern: s.dirPattern, namePattern: s.namePattern}
	}
	return found
}

// importFile hashes one file, records it (archive_added) and, with a target, extracts it and
// makes it a reference (extraction_done, classification "imported"). knownID is set for a file
// that is already tracked but was not imported yet.
func (d *Daemon) importFile(f archiveFile, knownID string, target *importTarget, trigger string, res *IndexArchiveResult) error {
	p := d.cfg.Policy
	work, done, err := d.indexWork()
	if err != nil {
		return err
	}
	defer done()
	small := d.sizeOK(f)
	byRules := target == nil && d.byRules(f.rel)
	cached := ""
	if knownID != "" {
		cached = d.cachedText(knownID) // read before: nothing to extract
	}
	fileID, ftype, err := copyAndHash(f.abs, f.info, work, small && cached == "")
	if err == nil {
		if now, lerr := fsx.Lstat(f.abs); lerr != nil || now.Identity != f.info.Identity {
			err = errChangedSinceScan // still being written
		}
	}
	if errors.Is(err, errChangedSinceScan) || errors.Is(err, fs.ErrNotExist) {
		res.Skipped++
		return nil
	}
	if err != nil {
		return err
	}
	readable := small && extract.ExtensionMatches(f.rel, ftype) && typeAllowed(p, ftype)
	if knownID != "" {
		if fileID != knownID { // replaced by the user: reconciliation records it (§12.7)
			res.Skipped++
			return nil
		}
	} else {
		res.Hashed++
		copyOf, elsewhere, err := d.trackedElsewhere(fileID)
		if err != nil {
			return err
		}
		if elsewhere && copyOf == nil { // moved by the user: reconciliation records it (§12.7)
			res.Skipped++
			return nil
		}
		data := map[string]any{"to": executor.Loc{Root: executor.RootArchive, Path: f.rel}, "ino": f.info.Identity.Ino, "size": f.info.Identity.Size,
			"type": string(ftype), "copy_of": nil, "queued_for_extraction": readable && copyOf == nil, "trigger": trigger}
		if copyOf != nil {
			data["copy_of"] = *copyOf
		}
		if _, err := d.appendEvent("archive_added", fileID, data); err != nil {
			return err
		}
		res.Added++
		if copyOf != nil {
			res.DuplicatesFound++
			return nil
		}
	}
	if !readable || d.halted != nil {
		return nil
	}
	text := cached
	if text == "" {
		if text, err = d.extractArchived(work, fileID, ftype); err != nil {
			return err
		}
	} else if err := d.rekeyFile(f, fileID, &IndexArchiveResult{}); err != nil { // accounts or clients may have changed
		return err
	}
	if target == nil {
		if !byRules {
			return nil // only tracked: a precedent (§10.9)
		}
		if target = d.ruleTarget(f.rel, fileID, text); target == nil {
			return nil // only tracked
		}
	}
	issuerText := target.issuerText
	if issuerText == "" {
		issuerText = d.importedIssuerText(target.parsed.Issuer, text)
	}
	data := map[string]any{"original_name": path.Base(f.rel), "method": MethodImported,
		"matched_rules": []string{}, "shadowed_rules": []string{}, "rule_id": "", "category": target.category,
		"issuer": target.parsed.Issuer, "date": target.parsed.Date.String(),
		"issuer_text": issuerText, "fingerprint": d.fingerprint,
		"dir_pattern": target.dirPattern, "name_pattern": target.namePattern}
	if target.payment != "" {
		data["payment"] = target.payment
	}
	if _, err := d.appendEvent("classification", fileID, data); err != nil {
		return err
	}
	res.Imported++
	return nil
}

// unread: the text of a tracked document is still missing (§10.9, C125). Every archived document is
// read once, because it can show where a similar one belongs.
func (d *Daemon) unread(fileID, rel string) bool {
	if !slices.ContainsFunc(d.cfg.Policy.FileTypes, func(t string) bool { return extract.ExtensionMatches(rel, extract.FileType(t)) }) {
		return false
	}
	_, err := os.Lstat(d.textFile(fileID))
	return errors.Is(err, fs.ErrNotExist)
}

func (d *Daemon) sizeOK(f archiveFile) bool {
	return f.info.Identity.Size <= int64(d.cfg.Policy.Runtime.MaxFileSizeMB)<<20
}

// trackedElsewhere looks for the content in the archive or in review, whose rows stay as they
// are: copyOf is the tracked file if it is still there. elsewhere without copyOf means the
// tracked file is gone from its place. Any other row (inbox, duplicate, gone, blocked) gives way
// to the archived file.
func (d *Daemon) trackedElsewhere(fileID string) (copyOf *executor.Loc, elsewhere bool, err error) {
	var l executor.Loc
	err = d.ix.DB().QueryRow(`SELECT COALESCE(root, ''), COALESCE(rel_path, '') FROM files
		WHERE file_id = ? AND status IN ('archived', 'review')`, fileID).Scan(&l.Root, &l.Path)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	abs, err := fsx.Join(d.run.exec.Roots[l.Root], l.Path)
	if err != nil {
		return nil, true, nil // no location
	}
	if _, err := fsx.Lstat(abs); err != nil {
		return nil, true, nil
	}
	return &l, true, nil
}

// indexWork creates a private working folder below state_dir/tmp.
func (d *Daemon) indexWork() (string, func(), error) {
	d.run.n++
	work := filepath.Join(d.stateDir, "tmp", "index-archive", strconv.Itoa(d.run.n))
	if err := os.MkdirAll(work, 0o700); err != nil {
		return "", nil, err
	}
	return work, func() { os.RemoveAll(work) }, nil
}

// extractArchived extracts the working copy, caches the text and journals extraction_done.
func (d *Daemon) extractArchived(work, fileID string, ftype extract.FileType) (string, error) {
	start := d.clk.Now()
	facts, err := d.run.extractor.Extract(context.Background(), work, "src."+ftype.Ext(), ftype)
	if err != nil {
		return "", err
	}
	if err := extract.CacheText(filepath.Join(d.stateDir, "cache", "text"), fileID, facts.Text); err != nil {
		return "", err
	}
	_, err = d.appendEvent("extraction_done", fileID, d.extractionData(facts, start))
	return facts.Text, err
}

// rekeyFile recomputes the IBAN sender key of an archived file, after state/sender.key was lost
// and created anew (§10.8): from the cached text, else by extracting the file again.
func (d *Daemon) rekeyFile(f archiveFile, fileID string, res *IndexArchiveResult) error {
	before, err := d.storedKeys(fileID)
	if err != nil {
		return err
	}
	if text := d.cachedText(fileID); text != "" {
		ibans := extract.IBANs(text)
		keys := d.docKeys(ibans, text)
		if keysText(keys) == before {
			return nil
		}
		if _, err := d.appendEvent("extraction_done", fileID, map[string]any{"rekey": true, "text_chars": utf8.RuneCountInString(text),
			"iban_count": len(ibans), "sender_keys": keys}); err != nil {
			return err
		}
	} else {
		work, done, err := d.indexWork()
		if err != nil {
			return err
		}
		defer done()
		id, ftype, err := copyAndHash(f.abs, f.info, work, d.sizeOK(f))
		if err != nil {
			return err
		}
		if id != fileID || !d.sizeOK(f) || ftype == "" {
			res.Skipped++
			return nil
		}
		if _, err := d.extractArchived(work, fileID, ftype); err != nil {
			return err
		}
	}
	after, err := d.storedKeys(fileID)
	if err == nil && after != before {
		res.Rekeyed++
	}
	return err
}

// storedKeys returns the IBAN sender keys of a file in the form of keysText.
func (d *Daemon) storedKeys(fileID string) (string, error) {
	rows, err := d.ix.DB().Query(`SELECT kind, hash FROM sender_keys WHERE file_id = ? ORDER BY kind`, fileID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	keys := []map[string]any{}
	for rows.Next() {
		var kind, hash string
		if err := rows.Scan(&kind, &hash); err != nil {
			return "", err
		}
		keys = append(keys, map[string]any{"kind": kind, "hash": hash})
	}
	return keysText(keys), rows.Err()
}

func keysText(keys []map[string]any) string {
	b, _ := json.Marshal(keys)
	return string(b)
}

// importedIssuerText is the issuer as written in the document (§10.8): the file name has only
// the sanitized label, so "Muster-Co-AG" finds "Muster & Co. AG" in text_head. It is "" if the
// issuer does not occur there or is shorter than min_issuer_chars; then only an IBAN key matches.
func (d *Daemon) importedIssuerText(issuer, text string) string {
	p := d.cfg.Policy
	words := strings.FieldsFunc(foldCase.String(issuer), func(r rune) bool { return !isWordRune(r) })
	if len(words) == 0 {
		return ""
	}
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w)
	}
	re, err := regexp.Compile(strings.Join(words, `[^\p{L}\p{N}]{1,4}`))
	if err != nil {
		return ""
	}
	head := foldCase.String(extract.TextHead(text, p.Extraction.TextHeadChars))
	for _, m := range re.FindAllString(head, -1) {
		if utf8.RuneCountInString(m) >= p.Classification.ArchiveMatch.MinIssuerChars && containsWord(head, m) {
			return m
		}
	}
	return ""
}
