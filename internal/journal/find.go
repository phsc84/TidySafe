package journal

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// ErrNotFound says that the journal has no record with this number.
var ErrNotFound = errors.New("journal: no such record")

// Find returns the record with the given number. It reads only the month that holds it, from the first
// line to the record, as strictly as Verify: canonical form, hash and chain. The hash of a record covers
// all records before it; whether those are still unchanged is what Verify checks.
func Find(dir string, seq int64) (Record, error) {
	files, err := monthFiles(dir)
	if err != nil {
		return Record{}, fmt.Errorf("journal: %w", err)
	}
	for i := len(files) - 1; i >= 0; i-- {
		rec, before, err := findInFile(files[i], seq)
		switch {
		case err != nil:
			return Record{}, err
		case !before:
			return rec, nil
		}
	}
	return Record{}, fmt.Errorf("%w: seq %d", ErrNotFound, seq)
}

// findInFile looks for the record in one file; before says that it is in an earlier one.
func findInFile(path string, seq int64) (rec Record, before bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return Record{}, false, fmt.Errorf("journal: %w", err)
	}
	defer f.Close()
	corrupt := func(line int, err error) error {
		return fmt.Errorf("%w: %s line %d: %v", ErrCorrupt, filepath.Base(path), line, err)
	}
	r := bufio.NewReaderSize(f, 64<<10)
	for n := 1; ; n++ {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) && len(line) == 0 {
			if n == 1 {
				return Record{}, true, nil // an empty file
			}
			return Record{}, false, fmt.Errorf("%w: seq %d", ErrNotFound, seq)
		}
		if errors.Is(err, io.EOF) {
			return Record{}, false, corrupt(n, errors.New("last line has no newline"))
		}
		if err != nil {
			return Record{}, false, fmt.Errorf("journal: %w", err)
		}
		next, err := parseLine(line[:len(line)-1])
		if err != nil {
			return Record{}, false, corrupt(n, err)
		}
		if n > 1 && (next.Seq != rec.Seq+1 || next.PrevHash != rec.Hash) {
			return Record{}, false, fmt.Errorf("%w: chain break at seq %d", ErrCorrupt, next.Seq)
		}
		if n == 1 && next.Seq > seq {
			return Record{}, true, nil
		}
		if rec = next; rec.Seq == seq {
			return rec, false, nil
		}
	}
}

// HashAt returns the hash of the record with the given number.
func HashAt(dir string, seq int64) (string, error) {
	rec, err := Find(dir, seq)
	return rec.Hash, err
}
