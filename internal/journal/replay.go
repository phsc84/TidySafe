package journal

import (
	"fmt"
	"strings"
	"time"
)

// Replay calls fn for every record with seq > after, in order, across all monthly files of dir.
// Lines are parsed strictly (canonical form, hash) and the chain is checked (seq continuity,
// prev_hash), so a replayed index never projects a broken journal (§15.4, §16.3 reindex).
// It only reads; it does not take the journal lock.
func Replay(dir string, after int64, fn func(Record) error) error {
	files, err := monthFiles(dir)
	if err != nil {
		return fmt.Errorf("journal: %w", err)
	}
	var prev *Record
	for _, f := range files {
		recs, err := readFileRecords(f)
		if err != nil {
			return err
		}
		for i := range recs {
			r := recs[i]
			switch {
			case prev == nil && r.Seq == 1 && r.PrevHash != GenesisHash:
				return fmt.Errorf("%w: seq 1 does not start at genesis", ErrCorrupt)
			case prev == nil && r.Seq != 1:
				return fmt.Errorf("%w: journal starts at seq %d", ErrCorrupt, r.Seq)
			case prev != nil && (r.Seq != prev.Seq+1 || r.PrevHash != prev.Hash):
				return fmt.Errorf("%w: chain break at seq %d", ErrCorrupt, r.Seq)
			}
			prev = &recs[i]
			if r.Seq <= after {
				continue
			}
			if err := fn(r); err != nil {
				return err
			}
		}
	}
	return nil
}

// NewRecord builds a hashed record without writing it, for tests and tools that synthesize
// journals (e.g. the index property test). Append remains the only way to write a journal.
func NewRecord(ev Event, seq int64, ts time.Time, prevHash string) (Record, error) {
	if prevHash == "" {
		prevHash = GenesisHash
	}
	if len(prevHash) != 64 || strings.Trim(prevHash, "0123456789abcdef") != "" {
		return Record{}, fmt.Errorf("journal: invalid prev_hash %q", prevHash)
	}
	return build(ev, seq, ts, prevHash)
}
