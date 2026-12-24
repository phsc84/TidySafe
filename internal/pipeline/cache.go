package pipeline

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/journal"
)

// The text and the page images of a document are private like the document. They go when it is purged
// (§12.8), and CacheDays after it has disappeared in any other way (§12.7, C149).

// CacheDays is how long text and page images of a document stay that is not there any more: it may
// only have been moved outside of TidySafe for a while.
const CacheDays = 30

// dropCache removes text and page images of a document that is gone for good.
func (d *Daemon) dropCache(fileID string) {
	var n int
	if !d.row(`SELECT (SELECT COUNT(*) FROM files WHERE file_id = ?1 AND root IS NOT NULL) + (SELECT COUNT(*) FROM trash WHERE file_id = ?1)`,
		[]any{fileID}, &n) || n > 0 || !fileIDRE.MatchString(fileID) {
		return // it has arrived again
	}
	d.removeCache(fileID)
}

func (d *Daemon) removeCache(fileID string) {
	if err := errors.Join(os.RemoveAll(d.textFile(fileID)), os.RemoveAll(d.previewDir(fileID))); err != nil {
		d.log.Warn("cache not removed", "file_id", fileID)
	}
}

func (d *Daemon) textFile(fileID string) string {
	return filepath.Join(d.stateDir, "cache", "text", fileID+".txt.gz")
}

// cacheTick looks at the start and once a day for texts and page images without a document. It works in
// every mode, because nothing of the user is touched.
func (d *Daemon) cacheTick() {
	now := d.clk.Now()
	if d.halted != nil || d.indexBroken || !d.run.cacheChecked.IsZero() && now.Sub(d.run.cacheChecked) < 24*time.Hour {
		return
	}
	d.run.cacheChecked = now
	stored := d.cachedFiles()
	if len(stored) == 0 {
		return
	}
	limit := now.Add(-CacheDays * 24 * time.Hour)
	err := d.rows(`SELECT f.file_id, COALESCE(f.root, ''), COALESCE(f.rel_path, ''), COALESCE(e.ts, ''),
		EXISTS (SELECT 1 FROM trash t WHERE t.file_id = f.file_id) FROM files f LEFT JOIN events e ON e.seq = f.last_seq`, nil, func(scan func(...any) error) error {
		var id, root, rel, ts string
		var inTrash bool
		if err := scan(&id, &root, &rel, &ts, &inTrash); err != nil {
			return err
		}
		if inTrash || root != "" && !d.leftInbox(root, rel) {
			delete(stored, id)
		} else if at, err := time.Parse(journal.TimeLayout, ts); err == nil && at.After(limit) {
			delete(stored, id)
		}
		return nil
	})
	if err != nil {
		return
	}
	for id, at := range stored { // a text whose document the index does not know: by its own age
		if at.Before(limit) {
			d.removeCache(id)
		}
	}
}

// cachedFiles are the files with something in the cache, and when it was written. What a crash
// left there is removed.
func (d *Daemon) cachedFiles() map[string]time.Time {
	stored := map[string]time.Time{}
	for _, dir := range []string{"text", "preview"} {
		root := filepath.Join(d.stateDir, "cache", dir)
		entries, err := os.ReadDir(root)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			d.log.Warn("cache not checked", "dir", dir)
		}
		for _, e := range entries {
			fi, err := e.Info()
			if err != nil {
				continue
			}
			id := strings.TrimSuffix(e.Name(), ".txt.gz")
			switch {
			case fileIDRE.MatchString(id):
				if fi.ModTime().After(stored[id]) {
					stored[id] = fi.ModTime()
				}
			case strings.HasPrefix(e.Name(), ".tmp-"): // a crash while writing; the worker writes nothing now
				os.RemoveAll(filepath.Join(root, e.Name()))
			}
		}
	}
	return stored
}

// leftInbox: the user has taken the document out of the inbox. No event records that (§8.4).
func (d *Daemon) leftInbox(root, rel string) bool {
	if root != "inbox" {
		return false
	}
	inbox := d.cfg.Policy.Paths.Inbox
	if fi, err := os.Stat(inbox); err != nil || !fi.IsDir() {
		return false // the volume may be missing
	}
	_, err := os.Lstat(filepath.Join(inbox, rel))
	return errors.Is(err, fs.ErrNotExist)
}
