package index

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"

	"github.com/phsc84/tidysafe/internal/journal"
)

// ErrNoIndex: the index database does not exist yet (it is built at the next start).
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
	db.QueryRow(`SELECT value FROM meta WHERE key = 'last_seq'`).Scan(&seqStr)
	db.QueryRow(`SELECT value FROM meta WHERE key = 'last_hash'`).Scan(&hash)
	if seqStr != "" {
		if indexSeq, err = strconv.ParseInt(seqStr, 10, 64); err != nil {
			return 0, 0, fmt.Errorf("index: meta.last_seq %q", seqStr)
		}
	}
	err = journal.Replay(journalDir, 0, func(r journal.Record) error { journalSeq = r.Seq; return nil })
	if err != nil {
		return indexSeq, journalSeq, &MismatchError{Detail: MismatchJournalCorrupt, IndexSeq: indexSeq, JournalSeq: journalSeq, Err: err}
	}
	switch {
	case indexSeq > journalSeq:
		return indexSeq, journalSeq, &MismatchError{Detail: MismatchIndexAhead, IndexSeq: indexSeq, JournalSeq: journalSeq}
	case indexSeq > 0:
		h, err := journal.HashAt(journalDir, indexSeq)
		if err != nil || h != hash {
			return indexSeq, journalSeq, &MismatchError{Detail: MismatchHashDiffers, IndexSeq: indexSeq, JournalSeq: journalSeq, Err: err}
		}
	}
	return indexSeq, journalSeq, nil
}
