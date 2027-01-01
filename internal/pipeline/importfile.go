package pipeline

import (
	"context"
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

	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal/event"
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
	now := d.clk.Now()
	parse := func(category, tpl string) (naming.Parsed, bool) {
		parsed, ok := naming.ParseName(tpl, category, p.Categories[category].Label, p.Accounts, base)
		return parsed, ok && !afterWindow(p, parsed.Date, now)
	}
	cats := d.categoriesOf(dir)
	if len(cats) > 1 {
		return nil
	}
	if len(cats) == 1 && p.HasPayment(cats[0]) {
		paid, ok := naming.ParsePaid(base, p.Payments)
		if !ok || afterWindow(p, paid.Date, now) {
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
// that is already tracked but was not imported yet. When ctx is over, the extraction is broken off.
func (d *Daemon) importFile(ctx context.Context, f archiveFile, knownID string, target *importTarget, trigger string, res *IndexArchiveResult) error {
	work, done, err := d.indexWork()
	if err != nil {
		return err
	}
	defer done()
	small := d.sizeOK(f)
	cached := ""
	if knownID != "" {
		cached = d.cachedText(knownID) // read before: nothing to extract
	}
	fileID, ftype, err := copyUnchanged(f, work, small && cached == "")
	if errors.Is(err, errChangedSinceScan) || errors.Is(err, fs.ErrNotExist) {
		res.Skipped++
		return nil
	}
	if err != nil {
		return err
	}
	readable := small && extract.ExtensionMatches(f.rel, ftype) && typeAllowed(d.cfg.Policy, ftype)
	if knownID == "" {
		if original, err := d.recordAdded(f, fileID, ftype, readable, trigger, res); err != nil || !original {
			return err
		}
	} else if fileID != knownID { // replaced by the user: reconciliation records it (§12.7)
		res.Skipped++
		return nil
	}
	if !readable || d.halted != nil {
		return nil
	}
	text, err := d.archivedText(ctx, f, work, fileID, ftype, cached)
	if err != nil {
		return err
	}
	if target == nil && d.byRules(f.rel) {
		target = d.ruleTarget(f.rel, fileID, text)
	}
	if target == nil {
		return nil // only tracked: a precedent (§10.9)
	}
	return d.makeReference(f, fileID, text, target, res)
}

// copyUnchanged is copyAndHash for a file of the archive that the user may be writing just now.
func copyUnchanged(f archiveFile, work string, keep bool) (fileID string, ftype extract.FileType, err error) {
	if fileID, ftype, err = copyAndHash(f.abs, f.info, work, keep); err != nil {
		return "", "", err
	}
	if now, err := fsx.Lstat(f.abs); err != nil || now.Identity != f.info.Identity {
		return "", "", errChangedSinceScan
	}
	return fileID, ftype, nil
}

// archivedText is the text of an archived document: cached, or extracted from its copy in work.
func (d *Daemon) archivedText(ctx context.Context, f archiveFile, work, fileID string, ftype extract.FileType, cached string) (string, error) {
	if cached == "" {
		return d.extractArchived(ctx, work, fileID, ftype)
	}
	return cached, d.rekeyFile(ctx, f, fileID, &IndexArchiveResult{}) // accounts or clients may have changed
}

// recordAdded records a file that is not tracked yet. original is false if there is nothing more
// to do with it: it is a copy of a tracked file, or a tracked file the user moved.
func (d *Daemon) recordAdded(f archiveFile, fileID string, ftype extract.FileType, readable bool, trigger string, res *IndexArchiveResult) (original bool, err error) {
	res.Hashed++
	copyOf, elsewhere, err := d.trackedElsewhere(fileID)
	if err != nil {
		return false, err
	}
	if elsewhere && copyOf == nil { // moved by the user: reconciliation records it (§12.7)
		res.Skipped++
		return false, nil
	}
	if _, err := d.appendEvent(fileID, event.ArchiveAdded{To: event.Loc{Root: executor.RootArchive, Path: f.rel}, Ino: f.info.Identity.Ino, Size: f.info.Identity.Size,
		Type: string(ftype), CopyOf: copyOf, Queued: readable && copyOf == nil, Trigger: trigger}); err != nil {
		return false, err
	}
	res.Added++
	if copyOf != nil {
		res.DuplicatesFound++
		return false, nil
	}
	return true, nil
}

// makeReference records what the folder and the name of a file say about it.
func (d *Daemon) makeReference(f archiveFile, fileID, text string, target *importTarget, res *IndexArchiveResult) error {
	issuerText := target.issuerText
	if issuerText == "" {
		issuerText = d.importedIssuerText(target.parsed.Issuer, text)
	}
	found := d.classification(path.Base(f.rel), MethodImported, target.category, target.parsed.Issuer)
	found.DirPattern, found.NamePattern = new(target.dirPattern), new(target.namePattern)
	found.Imported = &event.Imported{Date: target.parsed.Date.String(), IssuerText: issuerText}
	if target.payment != "" {
		found.Payment = new(target.payment)
	}
	if _, err := d.appendEvent(fileID, found); err != nil {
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
	found, err := d.find(`SELECT COALESCE(root, ''), COALESCE(rel_path, '') FROM files
		WHERE file_id = ? AND status IN ('archived', 'review')`, []any{fileID}, &l.Root, &l.Path)
	if err != nil || !found {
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
func (d *Daemon) extractArchived(ctx context.Context, work, fileID string, ftype extract.FileType) (string, error) {
	start := d.clk.Now()
	var facts extract.Facts
	var err error
	x := d.run.extractor
	d.beside(func() { facts, err = x.Extract(ctx, work, "src."+ftype.Ext(), ftype) })
	if err != nil {
		return "", err
	}
	if err := extract.CacheText(filepath.Join(d.stateDir, "cache", "text"), fileID, facts.Text); err != nil {
		return "", err
	}
	_, err = d.appendEvent(fileID, d.extractionData(facts, start))
	return facts.Text, err
}

// rekeyFile recomputes the IBAN sender key of an archived file, after state/sender.key was lost
// and created anew (§10.8): from the cached text, else by extracting the file again, which ends with ctx.
func (d *Daemon) rekeyFile(ctx context.Context, f archiveFile, fileID string, res *IndexArchiveResult) error {
	before, err := d.storedKeys(fileID)
	if err != nil {
		return err
	}
	if text := d.cachedText(fileID); text != "" {
		if changed, err := d.renewKeys(fileID, text); err != nil || !changed {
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
		if _, err := d.extractArchived(ctx, work, fileID, ftype); err != nil {
			return err
		}
	}
	after, err := d.storedKeys(fileID)
	if err == nil && after != before {
		res.Rekeyed++
	}
	return err
}

// renewKeys journals the keys the text gives now, if they are not the stored ones.
func (d *Daemon) renewKeys(fileID, text string) (changed bool, err error) {
	before, err := d.storedKeys(fileID)
	if err != nil {
		return false, err
	}
	ibans := extract.IBANs(text)
	keys := d.docKeys(ibans, text)
	if keysText(keys) == before {
		return false, nil
	}
	_, err = d.appendEvent(fileID, event.KeysRenewed{Rekey: true, TextChars: utf8.RuneCountInString(text), IBANCount: len(ibans), SenderKeys: keys})
	return true, err
}

// storedKeys returns the IBAN sender keys of a file in the form of keysText.
func (d *Daemon) storedKeys(fileID string) (string, error) {
	keys := []event.SenderKey{}
	err := d.rows(`SELECT kind, hash FROM sender_keys WHERE file_id = ? ORDER BY kind`, []any{fileID}, func(scan func(...any) error) error {
		var k event.SenderKey
		err := scan(&k.Kind, &k.Hash)
		keys = append(keys, k)
		return err
	})
	return keysText(keys), err
}

func keysText(keys []event.SenderKey) string {
	b, _ := json.Marshal(keys)
	return string(b)
}

// importedIssuerText is the issuer as written in the document (§10.8): the file name has only
// the sanitized label, so "Muster-Co-AG" finds "Muster & Co. AG" in text_head. It is "" if the
// issuer does not occur there or is shorter than min_issuer_chars; then only an IBAN key matches.
func (d *Daemon) importedIssuerText(issuer, text string) string {
	return d.issuerIn(foldCase.String(extract.TextHead(text, d.cfg.Policy.Extraction.TextHeadChars)), issuer)
}

// issuerIn is importedIssuerText for a text_head that is case-folded already.
func (d *Daemon) issuerIn(head, issuer string) string {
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
	for _, m := range re.FindAllString(head, -1) {
		if utf8.RuneCountInString(m) >= d.cfg.Policy.Classification.ArchiveMatch.MinIssuerChars && containsWord(head, m) {
			return m
		}
	}
	return ""
}
