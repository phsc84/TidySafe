package index

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/phsc84/tidysafe/internal/journal"
)

// catchUpBatch is the number of records CatchUp applies in one transaction.
const catchUpBatch = 500

// CatchUp replays journal records the index does not have yet (§15.4: "if the index is behind,
// replay into it"). Records must continue the index tail; a mismatch is ErrOutOfOrder.
func (ix *Index) CatchUp(journalDir string) (applied int, err error) {
	seq, _, err := ix.Tail()
	if err != nil {
		return 0, err
	}
	var batch []journal.Record
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := ix.ApplyAll(batch); err != nil {
			return err
		}
		applied += len(batch)
		batch = batch[:0]
		return nil
	}
	err = journal.Replay(journalDir, seq, func(r journal.Record) error {
		if batch = append(batch, r); len(batch) < catchUpBatch {
			return nil
		}
		return flush()
	})
	if err != nil {
		return applied, err
	}
	return applied, flush()
}

// Rebuild is `tidysafe reindex` (§16.3): the current database (and its -wal/-shm files) is kept
// as <path>.bak-<ts>, and a new index is built from the whole journal. now names the backup.
func Rebuild(path, journalDir string, now time.Time, opts ...Option) (*Index, error) {
	suffix := ".bak-" + now.UTC().Format("20060102T150405Z")
	for _, ext := range []string{"", "-wal", "-shm"} {
		err := os.Rename(path+ext, path+suffix+ext)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("index: keep old index: %w", err)
		}
	}
	ix, err := Open(path, opts...)
	if err != nil {
		return nil, err
	}
	if _, err := ix.CatchUp(journalDir); err != nil {
		ix.Close()
		return nil, err
	}
	return ix, nil
}
