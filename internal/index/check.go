package index

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"

	"github.com/phsc84/tidysafe/internal/journal"
)

// ErrNoIndex says that the index database does not exist yet (it is built at the next start).
var ErrNoIndex = errors.New("index: no index database")

// CheckReadOnly is S7 for doctor: without the journal lock and without writing, it verifies that
// the index tail is a record of the journal and not ahead of it. The daemon may be running, so
// the journal can be a few records ahead of the index; that is fine. Returns *MismatchError on
// disagreement.
func CheckReadOnly(dbPath, journalDir string) (indexSeq, journalSeq int64, err error) {
	if _, err := os.Stat(dbPath); errors.Is(err, fs.ErrNotExist) {
		return 0, 0, ErrNoIndex
	}
	db, err := OpenReadOnly(dbPath)
	if err != nil {
		return 0, 0, err
	}
	defer db.Close()
	var seqStr, hash string
	if seqStr, err = metaGet(context.Background(), db, "last_seq"); err != nil {
		return 0, 0, err
	}
	if hash, err = metaGet(context.Background(), db, "last_hash"); err != nil {
		return 0, 0, err
	}
	if seqStr != "" {
		if indexSeq, err = strconv.ParseInt(seqStr, 10, 64); err != nil {
			return 0, 0, fmt.Errorf("index: meta.last_seq %q", seqStr)
		}
	}
	inJournal := "" // the hash of the index tail's record
	err = journal.Replay(journalDir, 0, func(r journal.Record) error {
		if journalSeq = r.Seq; r.Seq == indexSeq {
			inJournal = r.Hash
		}
		return nil
	})
	if err != nil {
		return indexSeq, journalSeq, &MismatchError{Detail: MismatchJournalCorrupt, IndexSeq: indexSeq, JournalSeq: journalSeq, Err: err}
	}
	switch {
	case indexSeq > journalSeq:
		return indexSeq, journalSeq, &MismatchError{Detail: MismatchIndexAhead, IndexSeq: indexSeq, JournalSeq: journalSeq}
	case indexSeq > 0 && inJournal != hash:
		return indexSeq, journalSeq, &MismatchError{Detail: MismatchHashDiffers, IndexSeq: indexSeq, JournalSeq: journalSeq}
	}
	return indexSeq, journalSeq, nil
}
