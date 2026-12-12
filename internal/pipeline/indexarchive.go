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
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/naming"
)

// Existing archive (M2.5, §10.8, §17.2): `tidysafe index-archive` hashes the files that are
// already in archive_root and turns those filed like TidySafe files them into references. It
// reads the archive and never changes it (I1, I2); it only journals and writes state_dir.

// TriggerIndexArchive marks archive_added events of an import the user asked for: they are not
// notable (§19.2), so importing an archive does not flood /since.
const TriggerIndexArchive = "index_archive"

// MethodImported is the classification method of an imported reference (§10.8).
const MethodImported = "imported"

// indexSlice bounds one index_archive call: the worker stays available for the inbox and other
// commands between calls, and the answer arrives within the socket timeout (§5.2).
const indexSlice = 20 * time.Second

// IndexArchiveResult answers index_archive (§17.1). Next is the path to continue after, "" when
// the whole archive was looked at. Moved and Removed come with the reconciliation (§12.7).
type IndexArchiveResult struct {
	Hashed          int    `json:"hashed"`
	DuplicatesFound int    `json:"duplicates_found"`
	Moved           int    `json:"moved"`
	Removed         int    `json:"removed"`
	Added           int    `json:"added"`
	Imported        int    `json:"imported"`
	Rekeyed         int    `json:"rekeyed"`
	Skipped         int    `json:"skipped"`
	Errors          int    `json:"errors"`
	Next            string `json:"next"`
}

// archiveFile is a regular file found below archive_root.
type archiveFile struct {
	abs, rel string // rel is NFC and slash-separated
	info     fsx.Info
}

// knownFile is the index's view of an archive path.
type knownFile struct {
	fileID, method string
	copy           bool // recorded copy of a file tracked elsewhere
}

// importTarget says what an archived file is, from its folder and name.
type importTarget struct {
	category string
	parsed   naming.Parsed
}

// indexArchive handles one slice: the files after a.After in path order, until the time is up,
// a.Limit new files were hashed or the end is reached.
func (d *Daemon) indexArchive(ctx context.Context, a control.IndexArchiveArgs) (any, error) {
	var res IndexArchiveResult
	if ctx.Err() != nil {
		return nil, ctx.Err() // the caller gave up while the command was queued
	}
	if err := d.importGate(); err != nil {
		return nil, err
	}
	known, err := d.knownArchive()
	if err != nil {
		return nil, err
	}
	files, skipped, failed, err := d.walkArchive()
	if err != nil {
		return nil, control.Errorf(control.CodeConflict, "cannot read the archive (%s)", executor.ReasonArchiveUnavailable)
	}
	if a.After == "" { // counted once per import, not once per call
		res.Skipped, res.Errors = skipped, failed
	}
	start := d.clk.Now()
	worked := false
	last := a.After
	for _, f := range files {
		if f.rel <= a.After {
			continue
		}
		k, isKnown := known[f.rel]
		target := d.importTarget(f.rel)
		retry := isKnown && !k.copy && k.method == "" && target != nil // tracked, but not imported yet
		rekey := isKnown && !k.copy && k.method != "" && a.Rekey
		if isKnown && !retry && !rekey {
			last = f.rel
			continue
		}
		if (worked && (ctx.Err() != nil || d.clk.Now().Sub(start) >= d.opts.IndexSlice)) ||
			(!isKnown && a.Limit > 0 && res.Hashed >= a.Limit) {
			res.Next = last
			break
		}
		if err := d.importGate(); err != nil { // kill switch, halt or a lost volume during the import
			return nil, err
		}
		if rekey {
			err = d.rekeyFile(f, k.fileID, &res)
		} else {
			err = d.importFile(f, k.fileID, target, &res)
		}
		if d.halted != nil { // the journal or the index failed (I7)
			return nil, d.gateErr()
		}
		if err != nil {
			res.Errors++
			d.log.Warn("archive file not indexed", "error", errorCode(err))
		}
		worked, last = true, f.rel
	}
	return res, nil
}

// errorCode describes an import error without names or content (§22.2).
func errorCode(err error) string {
	switch {
	case errors.Is(err, extract.ErrEncrypted):
		return "encrypted"
	case errors.Is(err, extract.ErrFailed):
		return "extraction_failed"
	case errors.Is(err, fs.ErrPermission):
		return "permission"
	}
	return "io"
}

// importGate refuses an import while halted, under the kill switch, without free disk or without
// the marked archive volume (§12.3 step 1). It works in every mode, because nothing moves.
func (d *Daemon) importGate() error {
	if err := d.gateErr(); err != nil {
		return err
	}
	if r := d.run.exec.Precheck(executor.OpUndo, d.cfg.Policy.Runtime.Mode); r != "" {
		return control.Errorf(control.CodeConflict, "cannot read the archive now: %s", r)
	}
	return nil
}

// knownArchive returns the archive paths the index already has: tracked files and recorded
// copies (the index has one row per content, so copies exist only as events).
func (d *Daemon) knownArchive() (map[string]knownFile, error) {
	known := map[string]knownFile{}
	for _, q := range []string{
		`SELECT json_extract(data, '$.to.path'), file_id, '', 1 FROM events
			WHERE event = 'archive_added' AND json_extract(data, '$.copy_of') IS NOT NULL`,
		`SELECT rel_path, file_id, COALESCE(method, ''), 0 FROM files WHERE status = 'archived' AND root = 'archive_root'`,
	} {
		rows, err := d.ix.DB().Query(q)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p string
			var k knownFile
			if err := rows.Scan(&p, &k.fileID, &k.method, &k.copy); err != nil {
				rows.Close()
				return nil, err
			}
			known[p] = k
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return known, nil
}

// walkArchive lists the regular files below archive_root in path order (§12.7 Scan). Ignored
// names are left out silently; symlinks, special files, unusable names and files changed within
// stable_after count as skipped, unreadable folders as failed.
func (d *Daemon) walkArchive() (files []archiveFile, skipped, failed int, err error) {
	p := d.cfg.Policy
	root := p.Paths.ArchiveRoot
	now := d.clk.Now()
	err = filepath.WalkDir(root, func(abs string, e fs.DirEntry, werr error) error {
		if abs == root {
			return werr
		}
		if d.ignoredInArchive(e.Name()) {
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if werr != nil {
			failed++
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if e.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(root, abs)
		info, lerr := fsx.Lstat(abs)
		if errors.Is(lerr, fs.ErrNotExist) {
			return nil // moved away since the folder was read
		}
		if rerr != nil || lerr != nil {
			failed++
			return nil
		}
		rel = norm.NFC.String(filepath.ToSlash(rel))
		age := now.Sub(time.Unix(0, info.Identity.MTimeNs)).Abs()
		if !info.Regular() || fsx.CheckRel(rel) != nil || age < p.Runtime.StableAfter.D() {
			skipped++
			return nil
		}
		files = append(files, archiveFile{abs: abs, rel: rel, info: info})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	return files, skipped, failed, err
}

func (d *Daemon) ignoredInArchive(name string) bool {
	if strings.HasPrefix(name, ".tidysafe-") {
		return true
	}
	for _, res := range [][]*regexp.Regexp{d.cfg.Policy.IgnoreRE, d.cfg.Policy.ArchiveSync.IgnoreRE} {
		for _, re := range res {
			if re.MatchString(name) {
				return true
			}
		}
	}
	return false
}

// importTarget: the folder matches exactly one category's dir and the name parses with that
// category's template (§10.8); nil otherwise. The date may be older than the date window, but
// not later than its end: a mistyped year would stay the sender's latest reference for good.
func (d *Daemon) importTarget(rel string) *importTarget {
	p := d.cfg.Policy
	var found []string
	for id, c := range p.Categories {
		if naming.DirMatches(c.Dir, path.Dir(rel)) {
			found = append(found, id)
		}
	}
	if len(found) != 1 {
		return nil
	}
	cat := p.Categories[found[0]]
	base := strings.TrimSuffix(path.Base(rel), path.Ext(rel))
	parsed, ok := naming.ParseName(p.NameTemplates[cat.Template], found[0], cat.Label, p.Accounts, base)
	if !ok {
		return nil
	}
	latest := dates.FromTime(d.clk.Now().In(p.Location).AddDate(0, 0, p.Extraction.DateWindow.FutureDays))
	if parsed.Date.String() > latest.String() {
		return nil
	}
	return &importTarget{category: found[0], parsed: parsed}
}

// importFile hashes one file, records it (archive_added) and, with a target, extracts it and
// makes it a reference (extraction_done, classification "imported"). knownID is set for a file
// that is already tracked but was not imported yet.
func (d *Daemon) importFile(f archiveFile, knownID string, target *importTarget, res *IndexArchiveResult) error {
	p := d.cfg.Policy
	work, done, err := d.indexWork()
	if err != nil {
		return err
	}
	defer done()
	small := d.sizeOK(f)
	fileID, ftype, err := copyAndHash(f.abs, f.info, work, target != nil && small)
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
	readable := target != nil && small && extract.ExtensionMatches(f.rel, ftype) && typeAllowed(p, ftype)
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
		data := map[string]any{"to": executor.Loc{Root: executor.RootArchive, Path: f.rel}, "size": f.info.Identity.Size,
			"type": string(ftype), "copy_of": nil, "queued_for_extraction": readable && copyOf == nil, "trigger": TriggerIndexArchive}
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
	text, err := d.extractArchived(work, fileID, ftype)
	if err != nil {
		return err
	}
	if _, err := d.appendEvent("classification", fileID, map[string]any{"original_name": path.Base(f.rel), "method": MethodImported,
		"matched_rules": []string{}, "shadowed_rules": []string{}, "rule_id": "", "category": target.category,
		"issuer": target.parsed.Issuer, "date": target.parsed.Date.String(),
		"issuer_text": d.importedIssuerText(target.parsed.Issuer, text), "fingerprint": d.fingerprint}); err != nil {
		return err
	}
	res.Imported++
	return nil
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
		keys := d.senderKeys(ibans)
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
	words := strings.Split(foldCase.String(issuer), "-")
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
