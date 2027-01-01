package executor

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/fsx"
)

// Free names at the target, and the limit of moves per hour (§11, §12.3).

var fold = cases.Fold()

func nameKey(name string) string { return fold.String(norm.NFC.String(name)) }

// freeName returns the first candidate whose case-folded NFC key is not in the folder (§11).
// A missing folder is empty (dry run). With checkDup, a taken candidate that holds a regular
// file with the hash fileID means the document is already there: dup (§11, duplicate flow). A folder that
// cannot be read is an error, not empty.
func freeName(dir string, candidates []string, tried map[string]bool, checkDup bool, fileID string) (name string, ok, dup bool, err error) {
	taken := map[string]string{} // key → entry name
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", false, false, err
	}
	for _, e := range entries {
		taken[nameKey(e.Name())] = e.Name()
	}
	for _, c := range candidates {
		k := nameKey(c)
		if tried[k] {
			continue
		}
		existing, isTaken := taken[k]
		if !isTaken {
			return c, true, false, nil
		}
		if checkDup && sameContent(filepath.Join(dir, existing), fileID) {
			return "", false, true, nil
		}
	}
	return "", false, false, nil
}

// asOnDisk is the folder dir below root with the names its folders have there. macOS finds the folder
// "rechnungen" for "Rechnungen", but the reconciliation compares paths letter by letter: a document recorded
// under the other spelling would look like one the user has moved (§12.7, C250).
func asOnDisk(root, dir string) string {
	out := ""
	for _, seg := range strings.Split(dir, "/") {
		parent := filepath.Join(root, filepath.FromSlash(out))
		entries, _ := os.ReadDir(parent) // unreadable: the name as it was asked for
		name := seg
		for _, e := range entries {
			n := norm.NFC.String(e.Name())
			if n == seg {
				name = seg
				break
			}
			if nameKey(n) == nameKey(seg) && sameFolder(filepath.Join(parent, seg), filepath.Join(parent, e.Name())) {
				name = n
			}
		}
		out = path.Join(out, name)
	}
	return out
}

func sameFolder(a, b string) bool {
	x, errA := os.Lstat(a)
	y, errB := os.Lstat(b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}

// sameContent reports whether path is a regular file whose SHA-256 is fileID.
func sameContent(path, fileID string) bool {
	info, err := fsx.Lstat(path)
	if err != nil || !info.Regular() {
		return false
	}
	sum, err := FileSHA256(path)
	return err == nil && sum == fileID
}

// RateLimiter is the sliding 60-minute window of §12.4.
type RateLimiter struct {
	max   int
	times []time.Time
}

// NewRateLimiter allows max moves per hour.
func NewRateLimiter(max int) *RateLimiter { return &RateLimiter{max: max} }

// SetMax changes the limit; what was moved in the last hour still counts.
func (r *RateLimiter) SetMax(max int) { r.max = max }

// Seed loads the times of recent moves (from the index at start, §12.4), in any order.
func (r *RateLimiter) Seed(times []time.Time) {
	r.times = append(r.times, times...)
	sort.Slice(r.times, func(i, j int) bool { return r.times[i].Before(r.times[j]) })
}

func (r *RateLimiter) prune(now time.Time) {
	cut := 0
	for cut < len(r.times) && now.Sub(r.times[cut]) >= time.Hour {
		cut++
	}
	r.times = r.times[cut:]
	for i := len(r.times) - 1; i >= 0 && r.times[i].After(now); i-- { // the clock was set back: they count from now on (C166)
		r.times[i] = now
	}
}

// Allow reports whether another move fits into the last hour.
func (r *RateLimiter) Allow(now time.Time) bool {
	r.prune(now)
	return len(r.times) < r.max
}

// Record counts a move.
func (r *RateLimiter) Record(now time.Time) { r.times = append(r.times, now) }

// Names returns the candidate names for collisions: name, name_2 … name_99 (§11). render
// builds the file name for a suffix.
func Names(render func(suffix string) (string, error)) ([]string, error) {
	var out []string
	for i := 1; i <= 99; i++ {
		suffix := ""
		if i > 1 {
			suffix = fmt.Sprintf("_%d", i)
		}
		n, err := render(suffix)
		if err != nil && len(out) > 0 {
			break // a long name has no room for _10 and above
		}
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}
