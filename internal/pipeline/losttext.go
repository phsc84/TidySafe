package pipeline

import (
	"context"
	"errors"
	"io/fs"
)

// Lost texts (§10.8, §10.9, C247). The cache can be rebuilt, so a text may be missing or damaged, e.g. after the
// state was restored from a backup, or because the document was out of the archive for longer than CacheDays. A
// reference without its text looks like one that does not name its sender. Until its document has been read
// again, the archive is not asked who the sender of a new one is.

// textMissing: the document was read once, and there is no text of it that can be read now.
func (d *Daemon) textMissing(fileID string) bool {
	return !d.profile(fileID).read &&
		one[int](d, `SELECT COUNT(*) FROM events WHERE file_id = ? AND event = 'extraction_done' AND data->>'$.text_chars' > 0`, fileID) > 0
}

// textLost is textMissing for a document that may still be read again. One that could not be read counts as a
// document without a text, so that a single one does not keep TidySafe from recognizing any sender.
func (d *Daemon) textLost(fileID string) bool {
	return !d.run.sync.unreadable[fileID] && d.textMissing(fileID)
}

// lostTexts lists the references in the archive whose text has to be read again. all is false if it stopped
// for the user.
func (d *Daemon) lostTexts(w archiveWalk) (out []queuedFile, all bool, err error) {
	refs := map[string]string{} // path → file ID
	err = d.rows(`SELECT COALESCE(f.rel_path, ''), f.file_id FROM files f WHERE `+refWhere, nil, func(scan func(...any) error) error {
		var rel, id string
		err := scan(&rel, &id)
		refs[rel] = id
		return err
	})
	if err != nil {
		return nil, false, err
	}
	for _, f := range w.files {
		if d.userWaits() {
			return out, false, nil
		}
		if id, ok := refs[f.rel]; ok && d.textLost(id) {
			out = append(out, queuedFile{file: f, knownID: id, lost: true})
		}
	}
	return out, true, nil
}

// queuedFile is a file to import: new, tracked (knownID) and not a reference yet, or one whose text is lost.
type queuedFile struct {
	file    archiveFile
	knownID string
	target  *importTarget
	lost    bool
}

// toImport lists the files to import: lost texts first, then the files that are new in the archive, then those
// not imported yet. all is false if it stopped for the user.
func (d *Daemon) toImport(w archiveWalk, added []archiveFile) (queue []queuedFile, all bool, err error) {
	schemes, err := d.learnedSchemes()
	if err != nil {
		return nil, false, err
	}
	queue, allLost, err := d.lostTexts(w)
	if err != nil {
		return nil, false, err
	}
	for _, f := range added {
		queue = append(queue, queuedFile{file: f, target: d.importTarget(f.rel, schemes)})
	}
	more, all, err := d.notImported(w, schemes)
	return append(queue, more...), allLost && all, err
}

// importQueued imports a file the reconciliation has found, or reads the lost text of a reference again.
func (d *Daemon) importQueued(ctx context.Context, q queuedFile, res *IndexArchiveResult) error {
	if !q.lost {
		return d.importFile(ctx, q.file, q.knownID, q.target, TriggerSync, res)
	}
	err := d.rekeyFile(ctx, q.file, q.knownID, res)
	changed := errors.Is(err, errChangedSinceScan) || errors.Is(err, fs.ErrNotExist) // a later pass looks at it
	if ctx.Err() == nil && !changed && d.cachedText(q.knownID) == "" {
		d.run.sync.unreadable[q.knownID] = true
	}
	return err
}
