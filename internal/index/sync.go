package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/phsc84/tidysafe/internal/journal"
)

// ErrChainMismatch says that the journal and the index disagree (§15.4, S7). The daemon halts with
// reason chain_mismatch; the user repairs the index with `tidysafe reindex`.
var ErrChainMismatch = errors.New("index: chain_mismatch")

// Mismatch details.
const (
	MismatchIndexAhead     = "index_ahead"     // the index has records the journal does not
	MismatchHashDiffers    = "hash_differs"    // same seq, different record
	MismatchJournalCorrupt = "journal_corrupt" // the journal chain breaks during replay
	MismatchReplayFailed   = "replay_failed"   // a record could not be projected
)

// MismatchError describes a chain_mismatch. It matches ErrChainMismatch with errors.Is.
type MismatchError struct {
	Detail     string // one of the Mismatch* constants
	IndexSeq   int64
	JournalSeq int64
	Err        error // underlying cause, if any
}

func (e *MismatchError) Error() string {
	s := fmt.Sprintf("index: chain_mismatch (%s): index seq %d, journal seq %d", e.Detail, e.IndexSeq, e.JournalSeq)
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *MismatchError) Is(target error) bool { return target == ErrChainMismatch }
func (e *MismatchError) Unwrap() error        { return e.Err }

// SyncResult reports what the startup check did.
type SyncResult struct {
	IndexSeqBefore int64
	JournalSeq     int64
	Replayed       int
}

// renew empties an index that an older version made (projection); it is then filled from the journal. If
// that is broken off, the next start goes on where it ended.
func (ix *Index) renew() error {
	tx, err := ix.db.Begin()
	if err != nil {
		return fmt.Errorf("index: %w", err)
	}
	defer tx.Rollback()
	for _, table := range []string{"meta", "files", "events", "review_items", "attention", "sender_keys", "rule_hits", "approvals",
		"dryrun_memo", "stats_daily", "trash", "upload_discard"} {
		if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
			return fmt.Errorf("index: %w", err)
		}
	}
	if err := ix.setProjection(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("index: %w", err)
	}
	return nil
}

// setProjection notes in an empty index that this version fills it.
func (ix *Index) setProjection(db interface {
	Exec(q string, args ...any) (sql.Result, error)
}) error {
	if _, err := db.Exec(`INSERT INTO meta(key, value) VALUES ('projection', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, projection); err != nil {
		return fmt.Errorf("index: %w", err)
	}
	return nil
}

// SyncWithJournal is the tail check at start (§15.4, S7). journalSeq/journalHash come from the
// opened journal (journal.Open has repaired a torn tail and chain-checked the last 1000
// records). If the index is behind and its tail is a record of this journal, the missing records
// are replayed; any disagreement returns a *MismatchError (ErrChainMismatch).
func (ix *Index) SyncWithJournal(journalDir string, journalSeq int64, journalHash string) (SyncResult, error) {
	iseq, ihash, err := ix.Tail()
	if err != nil {
		return SyncResult{}, err
	}
	res := SyncResult{IndexSeqBefore: iseq, JournalSeq: journalSeq}
	mismatch := func(detail string, cause error) (SyncResult, error) {
		return res, &MismatchError{Detail: detail, IndexSeq: iseq, JournalSeq: journalSeq, Err: cause}
	}
	made, err := metaGet(context.Background(), ix.db, "projection")
	if err != nil {
		return SyncResult{}, err
	}
	switch {
	case iseq > journalSeq:
		return mismatch(MismatchIndexAhead, nil)
	case iseq == journalSeq && iseq > 0 && ihash != journalHash:
		return mismatch(MismatchHashDiffers, nil)
	case iseq == journalSeq && made == projection:
		return res, nil
	}
	// The index is behind: its tail must be the journal's record at that seq.
	if iseq > 0 && iseq < journalSeq {
		h, err := journal.HashAt(journalDir, iseq)
		if err != nil {
			return mismatch(MismatchJournalCorrupt, err)
		}
		if h != ihash {
			return mismatch(MismatchHashDiffers, nil)
		}
	}
	if made != projection {
		if err := ix.renew(); err != nil {
			return res, err
		}
	}
	n, err := ix.CatchUp(journalDir)
	res.Replayed = n
	switch {
	case errors.Is(err, journal.ErrCorrupt):
		return mismatch(MismatchJournalCorrupt, err)
	case err != nil:
		return mismatch(MismatchReplayFailed, err)
	}
	seq, hash, err := ix.Tail()
	if err != nil {
		return res, err
	}
	if seq != journalSeq || hash != journalHash {
		// The journal changed between Open and the replay, or ends differently than reported.
		return mismatch(MismatchHashDiffers, nil)
	}
	return res, nil
}
