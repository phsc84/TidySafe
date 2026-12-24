package pipeline

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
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
// the whole archive was looked at. Moved and Removed are what the reconciliation found (§12.7).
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

// archiveWalk is what a scan of archive_root found.
type archiveWalk struct {
	files    []archiveFile   // in path order
	unstable map[string]bool // paths changed within stable_after
	skipped  int             // unstable files, symlinks, special files and unusable names
	failed   int             // unreadable folders and files
}

// knownFile is a file as the index and the journal events know it.
type knownFile struct {
	fileID, path, method string // path "" = the index has no location
	copy                 bool   // recorded copy of a file tracked elsewhere
	ino                  uint64 // 0 = not recorded
	size                 int64
}

// same: f is the recorded file, by inode and size (§12.7). The device number is left out: it can
// change whenever the disk is mounted, and the archive is one volume (S3).
func (k knownFile) same(f archiveFile) bool {
	return k.ino != 0 && k.ino == f.info.Identity.Ino && k.size == f.info.Identity.Size
}

// archiveIndex is the index's view of the archive: one entry per tracked file, and the recorded
// copies by path (the index has one row per content, so copies exist only as events).
type archiveIndex struct {
	entries []knownFile
	copies  map[string]knownFile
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
	if a.After == "" {
		if err := d.syncForImport(&res); err != nil {
			return nil, err
		}
	}
	ix, err := d.loadArchive()
	if err != nil {
		return nil, err
	}
	tracked := map[string]knownFile{}
	for _, e := range ix.entries {
		tracked[e.path] = e
	}
	schemes, err := d.learnedSchemes()
	if err != nil {
		return nil, err
	}
	w, err := d.walkArchive()
	if err != nil {
		return nil, control.Errorf(control.CodeConflict, "cannot read the archive (%s)", executor.ReasonArchiveUnavailable)
	}
	if a.After == "" { // counted once per import, not once per call
		res.Skipped, res.Errors = w.skipped, w.failed
	}
	start := d.clk.Now()
	worked := false
	last := a.After
	for _, f := range w.files {
		if f.rel <= a.After {
			continue
		}
		k, isKnown := tracked[f.rel]
		if !isKnown {
			if c := ix.copies[f.rel]; c.same(f) { // else another file took the place of the copy
				k, isKnown = c, true
			}
		}
		target := d.importTarget(f.rel, schemes)
		retry := isKnown && !k.copy && k.method == "" && (target != nil || d.byRules(f.rel) || d.unread(k.fileID, f.rel)) // tracked, but not imported or read yet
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
			err = d.importFile(f, k.fileID, target, TriggerIndexArchive, &res)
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

// loadArchive reads the tracked files with their recorded identity (inode and size: from the
// intent of the move into the archive, archive_added or archive_moved) and the recorded copies.
func (d *Daemon) loadArchive() (archiveIndex, error) {
	ix := archiveIndex{copies: map[string]knownFile{}}
	identity := map[string]knownFile{}
	rows, err := d.ix.DB().Query(`SELECT file_id, COALESCE(json_extract(data, '$.to.path'), ''), json_extract(data, '$.copy_of') IS NOT NULL,
			COALESCE(json_extract(data, '$.ino'), json_extract(data, '$.expect.ino'), 0),
			COALESCE(json_extract(data, '$.size'), json_extract(data, '$.expect.size'), 0)
		FROM events WHERE event IN ('archive_added', 'archive_moved')
			OR (event = 'action_intent' AND json_extract(data, '$.op') IN ('file', 'resolve')) ORDER BY seq`)
	if err != nil {
		return ix, err
	}
	defer rows.Close()
	for rows.Next() {
		var k knownFile
		if err := rows.Scan(&k.fileID, &k.path, &k.copy, &k.ino, &k.size); err != nil {
			return ix, err
		}
		if k.copy {
			ix.copies[k.path] = k
		} else {
			identity[k.fileID] = k
		}
	}
	if err := rows.Err(); err != nil {
		return ix, err
	}
	rows.Close()
	files, err := d.ix.DB().Query(`SELECT file_id, COALESCE(rel_path, ''), COALESCE(method, '') FROM files
		WHERE status = 'archived' ORDER BY file_id`)
	if err != nil {
		return ix, err
	}
	defer files.Close()
	for files.Next() {
		var k knownFile
		if err := files.Scan(&k.fileID, &k.path, &k.method); err != nil {
			return ix, err
		}
		k.ino, k.size = identity[k.fileID].ino, identity[k.fileID].size
		ix.entries = append(ix.entries, k)
	}
	return ix, files.Err()
}

// walkArchive lists the regular files below archive_root in path order (§12.7 Scan). Ignored
// names are left out silently; symlinks, special files, unusable names and files changed within
// stable_after count as skipped, unreadable folders as failed. With paths.archive_folders
// nothing else in archive_root is read (C41).
func (d *Daemon) walkArchive() (archiveWalk, error) {
	w := archiveWalk{unstable: map[string]bool{}}
	p := d.cfg.Policy
	root := p.Paths.ArchiveRoot
	now := d.clk.Now()
	for _, f := range p.Paths.ArchiveFolders {
		if fi, err := os.Lstat(filepath.Join(root, f)); err != nil || !fi.IsDir() {
			w.failed++ // renamed or not reachable: its files are not deletions
		}
	}
	err := filepath.WalkDir(root, func(abs string, e fs.DirEntry, werr error) error {
		if abs == root {
			return werr
		}
		outside := len(p.Paths.ArchiveFolders) > 0 && filepath.Dir(abs) == root && (!e.IsDir() || !p.Paths.InArchive(e.Name()))
		if outside || d.ignoredInArchive(e.Name()) {
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if werr != nil {
			w.failed++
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
			w.failed++
			return nil
		}
		rel = norm.NFC.String(filepath.ToSlash(rel))
		age := now.Sub(time.Unix(0, info.Identity.MTimeNs)).Abs()
		unusable := !info.Regular() || fsx.CheckRel(rel) != nil
		if unusable || age < p.Runtime.StableAfter.D() {
			w.skipped++
			if !unusable {
				w.unstable[rel] = true
			}
			return nil
		}
		w.files = append(w.files, archiveFile{abs: abs, rel: rel, info: info})
		return nil
	})
	sort.Slice(w.files, func(i, j int) bool { return w.files[i].rel < w.files[j].rel })
	return w, err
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
