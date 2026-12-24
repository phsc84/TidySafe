package pipeline

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/naming"
)

// Archive reconciliation (M2.6, §12.7): the user moves, renames, adds and deletes files in
// archive_root via SMB. TidySafe compares the archive with the index, journals what changed and
// learns from moves. It never changes a file or folder of the archive (I1, I2).

// TriggerSync marks archive_added events found by the reconciliation (notable, §19.2).
const TriggerSync = "archive_sync"

// detailManyMissing is the detail of archive_unavailable when more than max_missing_ratio of
// the archived files are missing.
const detailManyMissing = "many_files_missing"

// minManyMissing: fewer missing files than this are ordinary deletions, whatever their share of
// the archive; in a small archive one file is already more than max_missing_ratio (§12.7).
const minManyMissing = 5

// How a file was moved (archive_moved.how).
const (
	howRename     = "rename"
	howCopyDelete = "copy_delete"
)

var errManyMissing = errors.New("pipeline: too many archived files are missing at once")

// syncState is the worker-owned state of the reconciliation.
type syncState struct {
	next    time.Time             // next pass; zero: at the first scan interval after the start
	pending bool                  // the last pass stopped early: continue at the next scan interval
	hashes  map[string]hashedFile // by path: content already read, valid for that identity only
	tried   map[string]bool       // tracked files whose import was tried since the start
}

type hashedFile struct {
	identity fsx.Identity
	fileID   string
}

type syncMove struct {
	entry knownFile
	to    archiveFile
	how   string
}

// syncPlan is the outcome of comparing the archive with the index.
type syncPlan struct {
	needHash []archiveFile // content needed before anything can be said; the rest is then empty
	moves    []syncMove
	removed  []knownFile   // deleted or replaced
	missing  int           // removed entries without any file at their path
	added    []archiveFile // not in the index yet (new files, copies, replacements)
}

// planSync is the matching table of §12.7. hashes has the content of the files read so far, by
// path. Only files that can decide a question are asked for: a file at a known path that is not
// the recorded one, and a new file with the size of a missing one.
func planSync(ix archiveIndex, w archiveWalk, hashes map[string]string) syncPlan {
	entryAt := map[string]int{}
	for i, e := range ix.entries {
		if e.path != "" {
			entryAt[e.path] = i
		}
	}
	found := make([]bool, len(ix.entries))
	for rel := range w.unstable {
		if i, ok := entryAt[rel]; ok {
			found[i] = true // still being written: looked at in a later pass
		}
	}
	copies := map[string]archiveFile{} // file_id → a recorded copy that is still there
	var open []archiveFile
	for _, f := range w.files {
		if i, ok := entryAt[f.rel]; ok {
			if ix.entries[i].same(f) || hashes[f.rel] == ix.entries[i].fileID {
				found[i] = true
				continue
			}
		} else if c, ok := ix.copies[f.rel]; ok && c.same(f) {
			if _, seen := copies[c.fileID]; !seen {
				copies[c.fileID] = f
			}
			continue
		}
		open = append(open, f)
	}

	var p syncPlan
	// take turns open files into moves of the entries that match finds for them.
	take := func(how string, match func(archiveFile) (int, bool)) {
		var rest []archiveFile
		for _, f := range open {
			if i, ok := match(f); ok && !found[i] {
				found[i] = true
				p.moves = append(p.moves, syncMove{entry: ix.entries[i], to: f, how: how})
				continue
			}
			rest = append(rest, f)
		}
		open = rest
	}
	byIno, byID := map[uint64]int{}, map[string]int{}
	for i, e := range ix.entries {
		byID[e.fileID] = i
		if e.ino != 0 && !found[i] {
			byIno[e.ino] = i
		}
	}
	take(howRename, func(f archiveFile) (int, bool) {
		i, ok := byIno[f.info.Identity.Ino]
		return i, ok && ix.entries[i].same(f)
	})

	sizes, anySize := map[int64]bool{}, false
	for i, e := range ix.entries {
		if !found[i] {
			sizes[e.size] = true
			anySize = anySize || e.ino == 0 // identity not recorded
		}
	}
	var needHash []archiveFile
	for _, f := range open {
		if _, ok := hashes[f.rel]; ok {
			continue
		}
		i, known := entryAt[f.rel]
		if (known && !found[i]) || anySize || sizes[f.info.Identity.Size] {
			needHash = append(needHash, f)
		}
	}
	if len(needHash) > 0 {
		return syncPlan{needHash: needHash}
	}
	take(howCopyDelete, func(f archiveFile) (int, bool) {
		i, ok := byID[hashes[f.rel]]
		return i, ok
	})

	present := map[string]bool{}
	for _, f := range w.files {
		present[f.rel] = true
	}
	for i, e := range ix.entries {
		if found[i] {
			continue
		}
		if f, ok := copies[e.fileID]; ok { // the original was deleted, the copy stays
			p.moves = append(p.moves, syncMove{entry: e, to: f, how: howCopyDelete})
			continue
		}
		p.removed = append(p.removed, e)
		if !present[e.path] {
			p.missing++
		}
	}
	p.added = open
	return p
}

// syncTick runs the reconciliation when it is due: at the first scan interval after the start,
// every archive_sync.interval, and again at the next scan interval while work is left. It runs
// after the inbox scan, so new documents come first.
func (d *Daemon) syncTick() {
	as := d.cfg.Policy.ArchiveSync
	now := d.clk.Now()
	if !as.Enabled || (!d.run.sync.pending && now.Before(d.run.sync.next)) {
		return
	}
	if d.importGate() != nil {
		return // halted, kill switch, disk or archive volume: tried again at the next scan interval
	}
	d.run.sync.next = now.Add(as.Interval.D())
	pending, err := d.syncArchive()
	d.run.sync.pending = pending && err == nil
	if err != nil && d.halted == nil {
		code := errorCode(err) // no paths in the log (§22.2)
		if errors.Is(err, errManyMissing) {
			code = detailManyMissing
		}
		d.log.Warn("archive reconciliation stopped", "error", code)
	}
}

// syncArchive is one pass of at most about IndexSlice: first moves and deletions, then the new
// files one by one. pending means that work is left.
func (d *Daemon) syncArchive() (pending bool, err error) {
	start := d.clk.Now()
	var res IndexArchiveResult
	scanned, queue, pending, err := d.syncMoves(d.opts.IndexSlice, &res)
	if err != nil {
		return false, err
	}
	for i, q := range queue {
		if (i > 0 && (d.userWaits() || d.clk.Now().Sub(start) >= d.opts.IndexSlice)) || d.importGate() != nil {
			pending = true
			break
		}
		if q.knownID != "" {
			d.run.sync.tried[q.knownID] = true
		}
		ctx, stop := d.untilUserWaits()
		err := d.importFile(ctx, q.file, q.knownID, q.target, TriggerSync, &res)
		gaveWay := err != nil && ctx.Err() != nil
		stop()
		if d.halted != nil { // the journal or the index failed (I7)
			return false, d.gateErr()
		}
		if gaveWay { // nothing was found out about this document: it is read in a later pass
			delete(d.run.sync.tried, q.knownID)
			pending = true
			break
		}
		if err != nil {
			d.log.Warn("archive file not indexed", "error", errorCode(err))
		}
	}
	if res.Moved+res.Removed+res.Added > 0 {
		d.appendEvent("", event.ArchiveSyncDone{Scanned: scanned, Moved: res.Moved, Removed: res.Removed,
			Added: res.Added, DurationMS: d.clk.Now().Sub(start).Milliseconds()})
	}
	return pending, nil
}

// queuedFile is a file to import: new, or tracked (knownID) and not a reference yet.
type queuedFile struct {
	file    archiveFile
	knownID string
	target  *importTarget
}

// syncMoves compares the archive with the index and records moves and deletions. It returns the
// files left to import. Reading file contents stops after budget (0 = no limit). pending means
// the archive is changing right now or the time was up; a later pass continues.
func (d *Daemon) syncMoves(budget time.Duration, res *IndexArchiveResult) (scanned int, queue []queuedFile, pending bool, err error) {
	ix, err := d.loadArchive()
	if err != nil {
		return 0, nil, false, err
	}
	w, err := d.walkArchive()
	if err != nil {
		return 0, nil, false, err
	}
	scanned = len(w.files)
	hashes := d.cachedHashes(w)
	start, read := d.clk.Now(), 0
	plan := planSync(ix, w, hashes)
	for len(plan.needHash) > 0 {
		for _, f := range plan.needHash {
			if budget != 0 && read > 0 && (d.userWaits() || d.clk.Now().Sub(start) >= budget) {
				return scanned, nil, true, nil // the hashes are kept for the next pass
			}
			id, _, herr := copyAndHash(f.abs, f.info, "", false)
			read++
			switch {
			case errors.Is(herr, errChangedSinceScan) || errors.Is(herr, fs.ErrNotExist):
				return scanned, nil, true, nil
			case herr != nil:
				w.failed++ // it could be any of the missing files: no deletion is recorded
				hashes[f.rel] = "unreadable"
			default:
				hashes[f.rel] = id
				d.run.sync.hashes[f.rel] = hashedFile{f.info.Identity, id}
			}
		}
		plan = planSync(ix, w, hashes)
	}

	// Safety (§12.7): an emptied or wrong share must not look like mass deletion.
	if plan.missing >= minManyMissing && float64(plan.missing) > d.cfg.Policy.ArchiveSync.MaxMissingRatio*float64(len(ix.entries)) {
		if len(w.unstable) > 0 {
			return scanned, nil, true, nil // files are being copied: they may be the missing ones
		}
		if d.attentionDetail("archive_unavailable") == "" {
			d.setAttention("archive_unavailable", true, "warning", detailManyMissing)
		}
		return scanned, nil, false, errManyMissing
	}
	keep := map[string]bool{} // paths whose old entry is not settled yet
	if len(plan.removed) > 0 {
		if w.failed > 0 || len(w.unstable) > 0 {
			pending = len(w.unstable) > 0
			for _, e := range plan.removed {
				keep[e.path] = true
			}
			plan.removed = nil
		} else if same, err := d.sameFiles(w); err != nil || !same {
			return scanned, nil, true, err // a file moved while the folders were read
		}
	}
	if d.attentionDetail("archive_unavailable") == detailManyMissing {
		d.setAttention("archive_unavailable", false, "warning", "")
	}

	// Deletions first: a move to the path of a deleted file then finds it free.
	for _, e := range plan.removed {
		_, err := d.appendEvent(e.fileID, event.ArchiveRemoved{From: archiveLoc(e.path), WasReference: isReference(e.method)})
		if err := d.recorded(err); err != nil {
			return scanned, nil, false, err
		}
		res.Removed++
	}
	for _, m := range plan.moves {
		learned, err := d.learnFromMove(m)
		if err != nil {
			return scanned, nil, false, err
		}
		_, err = d.appendEvent(m.entry.fileID, event.ArchiveMoved{From: archiveLoc(m.entry.path), To: archiveLoc(m.to.rel),
			How: m.how, Ino: m.to.info.Identity.Ino, Size: m.to.info.Identity.Size, Learned: learned})
		if err := d.recorded(err); err != nil {
			return scanned, nil, false, err
		}
		res.Moved++
	}

	schemes, err := d.learnedSchemes()
	if err != nil {
		return scanned, nil, false, err
	}
	for _, f := range plan.added {
		if !keep[f.rel] {
			queue = append(queue, queuedFile{file: f, target: d.importTarget(f.rel, schemes)})
		}
	}
	more, all, err := d.notImported(w, schemes)
	return scanned, append(queue, more...), pending || !all, err
}

// userWaits: a command is in the queue. The reconciliation then stops and goes on at the next scan
// interval (§5.2, C153).
func (d *Daemon) userWaits() bool { return len(d.queue) > 0 }

// untilUserWaits is over as soon as a command is in the queue: text recognition of one long scan can
// take minutes. stop has to be called.
func (d *Daemon) untilUserWaits() (ctx context.Context, stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if d.userWaits() {
					cancel()
				}
			}
		}
	}()
	return ctx, cancel
}

// recorded is the result of appending an event: the append error, or the halt if only the
// index failed (I7).
func (d *Daemon) recorded(err error) error {
	if err == nil && d.halted != nil {
		return d.gateErr()
	}
	return err
}

// notImported lists tracked files that are not references although their folder and name say
// what they are: moved there by the user, or not extracted yet. Each is tried once per start;
// `tidysafe index-archive` tries again. all is false if it stopped for the user.
func (d *Daemon) notImported(w archiveWalk, schemes []scheme) (out []queuedFile, all bool, err error) {
	open, err := d.withoutMethod() // with the moves just recorded
	if err != nil {
		return nil, false, err
	}
	for _, f := range w.files {
		if d.userWaits() {
			return out, false, nil
		}
		if id, ok := open[f.rel]; ok && !d.run.sync.tried[id] {
			if t := d.importTarget(f.rel, schemes); t != nil || d.byRules(f.rel) || d.unread(id, f.rel) {
				out = append(out, queuedFile{file: f, knownID: id, target: t})
			}
		}
	}
	return out, true, nil
}

// withoutMethod are the archived files that nobody has filed or imported yet: path → file ID.
func (d *Daemon) withoutMethod() (map[string]string, error) {
	open := map[string]string{}
	err := d.rows(`SELECT rel_path, file_id FROM files WHERE status = 'archived' AND COALESCE(method, '') = '' AND COALESCE(rel_path, '') != ''`,
		nil, func(scan func(...any) error) error {
			var rel, id string
			err := scan(&rel, &id)
			open[rel] = id
			return err
		})
	return open, err
}

// cachedHashes returns the contents read in earlier passes that are still valid, and forgets
// the others.
func (d *Daemon) cachedHashes(w archiveWalk) map[string]string {
	hashes, keep := map[string]string{}, map[string]hashedFile{}
	for _, f := range w.files {
		if h, ok := d.run.sync.hashes[f.rel]; ok && h.identity == f.info.Identity {
			hashes[f.rel], keep[f.rel] = h.fileID, h
		}
	}
	d.run.sync.hashes = keep
	return hashes
}

// sameFiles reads the folders again and compares the paths: a file that is moved while the
// folders are read can be missing in both places, and must not be recorded as deleted.
func (d *Daemon) sameFiles(w archiveWalk) (bool, error) {
	again, err := d.walkArchive()
	if err != nil || again.failed > 0 || len(again.unstable) > 0 {
		return false, err
	}
	return slices.EqualFunc(again.files, w.files, func(a, b archiveFile) bool { return a.rel == b.rel }), nil
}

// archiveLoc is a location in the archive; nil if the index has none.
func archiveLoc(rel string) *event.Loc {
	if rel == "" {
		return nil
	}
	return &event.Loc{Root: executor.RootArchive, Path: rel}
}

// isReference: the method makes an archived file a reference (§10.8, refWhere).
func isReference(method string) bool {
	return slices.Contains([]string{"rule", "user", "archive", MethodImported}, method)
}

// attentionDetail returns the detail of an active attention item ("-" if it has none), "" if
// the item is not active.
func (d *Daemon) attentionDetail(kind string) string {
	return one[string](d, `SELECT COALESCE(detail, '-') FROM attention WHERE kind = ?`, kind)
}

// learnFromMove turns a move or rename into a correction (§12.7 What TidySafe learns): nil if
// learning is off or the document was only tracked (no category, issuer and date to learn with).
// A part the user did not change (folder or name) keeps its scheme.
func (d *Daemon) learnFromMove(m syncMove) (*event.Learned, error) {
	p := d.cfg.Policy
	if !p.ArchiveSync.Learn || m.entry.method == "" {
		return nil, nil
	}
	var cat, issuer, docDate, dirPattern, namePattern string
	if _, err := d.find(`SELECT COALESCE(category, ''), COALESCE(issuer, ''), COALESCE(doc_date, ''),
		COALESCE(dir_pattern, ''), COALESCE(name_pattern, '') FROM files WHERE file_id = ?`, []any{m.entry.fileID},
		&cat, &issuer, &docDate, &dirPattern, &namePattern); err != nil {
		return nil, err
	}
	date, err := dates.Parse(docDate)
	if err != nil || cat == "" || issuer == "" {
		return nil, nil
	}
	after := cat
	// Moving last year's documents to an old folder teaches nothing (C44).
	if dir := p.LiveDir(path.Dir(m.to.rel)); dir != p.LiveDir(path.Dir(m.entry.path)) {
		if cats := d.categoriesOf(dir); len(cats) == 1 {
			after = cats[0]
		}
		dirPattern = d.dirScheme(dir, after, folderDate(d.cfg.Policy, after, d.cachedText(m.entry.fileID), date))
	}
	base := baseName(m.to.rel)
	if p.HasPayment(after) { // the new name says who was paid, when and how
		if paid, ok := naming.ParsePaid(base, p.Payments); ok {
			return &event.Learned{CategoryBefore: cat, CategoryAfter: after, DirPattern: dirPattern,
				Issuer: new(paid.Sender), Date: new(paid.Date.String()), Payment: new(paid.Payment)}, nil
		}
	}
	if base != baseName(m.entry.path) {
		namePattern = d.nameScheme(base, after, issuer, date, d.cachedAccountLabel(m.entry.fileID))
	}
	return &event.Learned{CategoryBefore: cat, CategoryAfter: after, DirPattern: dirPattern, NamePattern: namePattern}, nil
}

// dirScheme is the folder scheme a document at dir teaches (§12.7): "" in a folder of its
// category, for any year and month, and for a folder outside the rules of §11.1.
func (d *Daemon) dirScheme(dir, category string, date dates.Date) string {
	dir = d.cfg.Policy.LiveDir(dir)
	if slices.Contains(d.categoriesOf(dir), category) {
		return ""
	}
	checked, err := naming.CheckDirOverride(dir)
	if err != nil {
		return ""
	}
	return naming.DirPattern(checked, date)
}

// nameScheme is the name scheme a document called base teaches: "" if the name follows the
// template of its category, and for a name outside the rules of §11.1.
func (d *Daemon) nameScheme(base, category, issuer string, date dates.Date, account string) string {
	p := d.cfg.Policy
	c := p.Categories[category]
	if p.HasPayment(category) {
		if _, ok := naming.ParsePaid(base, p.Payments); ok {
			return ""
		}
	}
	label, _ := naming.Sanitize(issuer)
	if parsed, ok := naming.ParseName(p.NameTemplates[c.Template], category, c.Label, p.Accounts, base); ok && parsed.Issuer == label && parsed.Date == date {
		return ""
	}
	checked, err := naming.CheckNameOverride(base)
	if err != nil {
		return ""
	}
	return naming.NamePattern(checked, naming.SchemeParams{Date: date, Issuer: issuer, Label: c.Label, AccountLabel: account})
}

// categoriesOf returns the categories whose dir is the folder, for any year and month.
func (d *Daemon) categoriesOf(dir string) []string {
	var out []string
	for id, c := range d.cfg.Policy.Categories {
		if naming.DirMatches(c.Dir, dir) {
			out = append(out, id)
		}
	}
	return out
}

func baseName(rel string) string { return strings.TrimSuffix(path.Base(rel), path.Ext(rel)) }

// scheme is the folder and name scheme a sender's reference has learned (§11.1).
type scheme struct {
	category, issuer, dirPattern, namePattern string
}

// learnedSchemes lists the distinct learned schemes of the references.
func (d *Daemon) learnedSchemes() ([]scheme, error) {
	var out []scheme
	err := d.rows(`SELECT DISTINCT COALESCE(f.category, ''), COALESCE(f.issuer, ''), COALESCE(f.dir_pattern, ''), COALESCE(f.name_pattern, '')
		FROM files f WHERE `+refWhere+` AND (f.dir_pattern IS NOT NULL OR f.name_pattern IS NOT NULL)`, nil, func(scan func(...any) error) error {
		var s scheme
		err := scan(&s.category, &s.issuer, &s.dirPattern, &s.namePattern)
		out = append(out, s)
		return err
	})
	return out, err
}

// syncForImport is the reconciliation part of `tidysafe index-archive` (first call only): moves
// and deletions are recorded before the import looks at the new files.
func (d *Daemon) syncForImport(res *IndexArchiveResult) error {
	if !d.cfg.Policy.ArchiveSync.Enabled {
		return nil
	}
	_, _, _, err := d.syncMoves(0, res)
	switch {
	case d.halted != nil:
		return d.gateErr()
	case errors.Is(err, errManyMissing):
		return control.Errorf(control.CodeConflict, "too many archived files are missing at once (%s); nothing was recorded", executor.ReasonArchiveUnavailable)
	case err != nil:
		return control.Errorf(control.CodeConflict, "cannot read the archive (%s)", executor.ReasonArchiveUnavailable)
	}
	return nil
}
