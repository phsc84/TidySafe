// Package journal implements the append-only, hash-chained audit journal (SPEC §15).
package journal

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/journal/event"
)

var (
	// ErrLocked means another process holds the journal lock (I12).
	ErrLocked = errors.New("journal is locked by another process")
	// ErrBroken means a previous write failed; the journal refuses further appends (I7, fail closed).
	ErrBroken = errors.New("journal is broken after a failed write")
	// ErrCorrupt means the journal content is invalid beyond a torn tail.
	ErrCorrupt = errors.New("journal is corrupt")
)

var monthFileRe = regexp.MustCompile(`^\d{4}-\d{2}\.jsonl$`)

// Repair describes a torn tail that was cut off at Open (SPEC §15.4).
type Repair struct {
	File    string
	Bytes   int
	SHA256  string
	SavedAs string
}

// Journal is the single writer of the audit journal.
type Journal struct {
	dir  string
	clk  clock.Clock
	lock *os.File

	mu     sync.Mutex
	seq    int64
	hash   string
	month  string // of the file with the last record
	f      *os.File
	broken bool

	// syncFile is replaceable in tests to simulate fsync failures.
	syncFile func(*os.File) error
}

// Open acquires the lock, repairs a torn tail, verifies the last tailVerify records and
// positions the journal at its tail. If a tail was repaired, a journal_repaired event is appended.
func Open(dir string, clk clock.Clock) (*Journal, *Repair, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	lf, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, nil, err
	}
	if err := lockFile(lf); err != nil {
		lf.Close()
		return nil, nil, err
	}
	j := &Journal{dir: dir, clk: clk, lock: lf, hash: GenesisHash, syncFile: (*os.File).Sync}
	fail := func(err error) (*Journal, *Repair, error) {
		j.Close()
		return nil, nil, err
	}

	files, err := monthFiles(dir)
	if err != nil {
		return fail(err)
	}
	var rep *Repair
	if len(files) > 0 {
		rep, err = j.repairTail(files[len(files)-1])
		if err != nil {
			return fail(err)
		}
	}
	tail, err := readTail(dir, files, tailVerify)
	if err != nil {
		return fail(err)
	}
	if len(tail) > 0 {
		last := tail[len(tail)-1]
		j.seq, j.hash = last.Seq, last.Hash
		if j.month, err = lastMonth(files); err != nil {
			return fail(err)
		}
	}
	if rep != nil {
		if _, err := j.Append(Event{Actor: ActorDaemon, Data: event.JournalRepaired{Bytes: int64(rep.Bytes), SHA256: rep.SHA256}}); err != nil {
			return fail(err)
		}
	}
	return j, rep, nil
}

// tailVerify is the number of records chain-checked at Open (SPEC §15.4).
const tailVerify = 1000

// lastMonth is the month of the newest file with a record.
func lastMonth(files []string) (string, error) {
	for i := len(files) - 1; i >= 0; i-- {
		fi, err := os.Stat(files[i])
		if err != nil {
			return "", err
		}
		if fi.Size() > 0 {
			return strings.TrimSuffix(filepath.Base(files[i]), ".jsonl"), nil
		}
	}
	return "", nil
}

// Close releases the file handles and the lock. Nothing is written after it: another process may hold
// the lock by then.
func (j *Journal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.broken = true
	if j.f != nil {
		j.f.Close()
		j.f = nil
	}
	if j.lock != nil {
		unlockFile(j.lock)
		j.lock.Close()
		j.lock = nil
	}
	return nil
}

// Tail returns the last seq and hash (0 and GenesisHash for an empty journal).
func (j *Journal) Tail() (int64, string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.seq, j.hash
}

// Append writes one record and fsyncs it before returning. Any error leaves the journal broken;
// the caller must halt (SPEC §15.3, I7).
func (j *Journal) Append(ev Event) (Record, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.broken {
		return Record{}, ErrBroken
	}
	rec, err := build(ev, j.seq+1, j.clk.Now(), j.hash)
	if err != nil {
		return Record{}, err // invalid input: not a write failure
	}
	line, err := encodeLine(rec)
	if err != nil {
		return Record{}, err
	}
	// The files are read in the order of their names. After the clock was set back, the records stay in the
	// newest file, or the next start would find the chain broken (C159).
	if err := j.writeLine(max(rec.TS[:7], j.month), line); err != nil {
		j.broken = true
		return Record{}, fmt.Errorf("journal write: %w", err)
	}
	j.seq, j.hash = rec.Seq, rec.Hash
	return rec, nil
}

func (j *Journal) writeLine(month string, line []byte) error {
	if j.f == nil || j.month != month {
		if j.f != nil {
			j.f.Close()
			j.f = nil
		}
		path := filepath.Join(j.dir, month+".jsonl")
		_, statErr := os.Stat(path)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			return err
		}
		if os.IsNotExist(statErr) {
			if err := syncDir(j.dir); err != nil {
				f.Close()
				return err
			}
		}
		j.f, j.month = f, month
	}
	crashMidWrite(j.f, line) // fault injection only (build tag faultinject, §23.1)
	n, err := j.f.Write(line)
	if err != nil {
		return err
	}
	if n != len(line) {
		return fmt.Errorf("short write: %d of %d bytes", n, len(line))
	}
	return j.syncFile(j.f)
}

// repairTail cuts a torn last line (missing newline or unparsable) and saves it under torn/.
func (j *Journal) repairTail(path string) (*Repair, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, nil
	}
	var cut int // index where the torn part starts
	if b[len(b)-1] != '\n' {
		cut = bytes.LastIndexByte(b, '\n') + 1
	} else {
		start := bytes.LastIndexByte(b[:len(b)-1], '\n') + 1
		if _, err := parseLine(b[start : len(b)-1]); err == nil {
			return nil, nil
		}
		cut = start
	}
	torn := b[cut:]
	// The remaining last line must be valid; otherwise this is corruption, not a torn write.
	if cut > 0 {
		prev := bytes.LastIndexByte(b[:cut-1], '\n') + 1
		if _, err := parseLine(b[prev : cut-1]); err != nil {
			return nil, fmt.Errorf("%w: %s: invalid record before tail: %v", ErrCorrupt, filepath.Base(path), err)
		}
	}
	tornDir := filepath.Join(j.dir, "torn")
	if err := os.MkdirAll(tornDir, 0o700); err != nil {
		return nil, err
	}
	name := j.clk.Now().UTC().Format("20060102T150405.000Z") + ".bin"
	saved := filepath.Join(tornDir, name)
	if err := writeFileSync(saved, torn); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := f.Truncate(int64(cut)); err != nil {
		return nil, err
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(torn)
	return &Repair{File: filepath.Base(path), Bytes: len(torn), SHA256: hex.EncodeToString(sum[:]), SavedAs: saved}, nil
}

// monthFiles returns the journal files in chronological order (absolute paths).
func monthFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && monthFileRe.MatchString(e.Name()) {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

// readFileRecords parses all lines of one file strictly.
func readFileRecords(path string) ([]Record, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) > 0 && b[len(b)-1] != '\n' {
		return nil, fmt.Errorf("%w: %s: last line has no newline", ErrCorrupt, filepath.Base(path))
	}
	var recs []Record
	for i, line := range bytes.Split(b, []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		r, err := parseLine(line)
		if err != nil {
			return nil, fmt.Errorf("%w: %s line %d: %v", ErrCorrupt, filepath.Base(path), i+1, err)
		}
		recs = append(recs, r)
	}
	return recs, nil
}

// readTail returns up to n last records across files, chain-checked.
func readTail(dir string, files []string, n int) ([]Record, error) {
	var tail []Record
	for i := len(files) - 1; i >= 0 && len(tail) < n; i-- {
		recs, err := readFileRecords(files[i])
		if err != nil {
			return nil, err
		}
		tail = append(recs, tail...)
	}
	if len(tail) > n {
		tail = tail[len(tail)-n:]
	}
	for i := 1; i < len(tail); i++ {
		if tail[i].Seq != tail[i-1].Seq+1 || tail[i].PrevHash != tail[i-1].Hash {
			return nil, fmt.Errorf("%w: chain break at seq %d", ErrCorrupt, tail[i].Seq)
		}
	}
	if len(tail) > 0 && tail[0].Seq == 1 && tail[0].PrevHash != GenesisHash {
		return nil, fmt.Errorf("%w: seq 1 does not start at genesis", ErrCorrupt)
	}
	return tail, nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func writeFileSync(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}
