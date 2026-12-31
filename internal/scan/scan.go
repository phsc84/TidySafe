// Package scan lists the inbox and tracks file stability (SPEC §8.2). It never changes the
// filesystem: it reads directory entries, Lstat results and, for PDFs, the last 1024 bytes.
package scan

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/fsx"
)

// Skip reasons (§8.2, §10.6 row 1).
const (
	ReasonIgnored    = "ignored"
	ReasonSymlink    = "symlink"
	ReasonHardlink   = "hardlink"
	ReasonNotRegular = "not_regular"
)

// Entry is an eligible file: a regular file with one link that matches no ignore pattern.
type Entry struct {
	Name string // directory entry name in NFC (inbox is not recursive, §1.2)
	Info fsx.Info
}

// Skip is an inbox entry that is not processed.
type Skip struct {
	Name     string
	Reason   string
	Identity fsx.Identity // zero for ignored entries that could not be stat'ed
}

// Listing is the result of one scan, both lists sorted by name (§8.1).
type Listing struct {
	Files []Entry
	Skips []Skip
}

// List reads the inbox: os.ReadDir plus Lstat per entry (§8.2). Symlinks, hard links,
// subdirectories and other non-regular entries are skipped, never followed (I3).
// ignore patterns apply to the base name (§7.1).
func List(inbox string, ignore []*regexp.Regexp) (Listing, error) {
	entries, err := os.ReadDir(inbox) // sorted by name
	if err != nil {
		return Listing{}, fmt.Errorf("scan: %w", err)
	}
	var l Listing
	for _, e := range entries {
		name := norm.NFC.String(e.Name()) // relative paths are NFC (§5.3); APFS finds the file either way
		if strings.HasPrefix(name, fsx.IngestTempPrefix) {
			continue // being written by the ingest agent (§22.4.3)
		}
		info, lerr := fsx.Lstat(filepath.Join(inbox, name))
		if lerr != nil {
			if os.IsNotExist(lerr) {
				continue // vanished between ReadDir and Lstat
			}
			return Listing{}, fmt.Errorf("scan: %w", lerr)
		}
		if matchesAny(ignore, name) {
			l.Skips = append(l.Skips, Skip{Name: name, Reason: ReasonIgnored, Identity: info.Identity})
			continue
		}
		switch {
		case info.Mode&os.ModeSymlink != 0:
			l.Skips = append(l.Skips, Skip{Name: name, Reason: ReasonSymlink, Identity: info.Identity})
		case !info.Regular():
			l.Skips = append(l.Skips, Skip{Name: name, Reason: ReasonNotRegular, Identity: info.Identity})
		case info.Nlink > 1:
			l.Skips = append(l.Skips, Skip{Name: name, Reason: ReasonHardlink, Identity: info.Identity})
		default:
			l.Files = append(l.Files, Entry{Name: name, Info: info})
		}
	}
	return l, nil
}

func matchesAny(res []*regexp.Regexp, name string) bool {
	for _, re := range res {
		if re.MatchString(name) {
			return true
		}
	}
	return false
}

// SkipLog remembers which skips were already logged: each (name, identity, reason) is logged
// once (§8.2). Entries that disappear from the inbox are forgotten.
type SkipLog struct{ seen map[Skip]bool }

// NewSkipLog returns an empty SkipLog.
func NewSkipLog() *SkipLog { return &SkipLog{seen: map[Skip]bool{}} }

// New returns the skips of this listing that were not logged before, and forgets old ones.
func (s *SkipLog) New(skips []Skip) []Skip {
	current := make(map[Skip]bool, len(skips))
	var out []Skip
	for _, sk := range skips {
		current[sk] = true
		if !s.seen[sk] {
			out = append(out, sk)
		}
	}
	s.seen = current
	return out
}

// Tracker is the in-memory stability tracker (§8.2): name → identity and the time it was first
// seen unchanged. A file is stable when its identity has not changed for stableAfter.
type Tracker struct {
	stableAfter time.Duration
	m           map[string]tracked
}

type tracked struct {
	id    fsx.Identity
	since time.Time
}

// NewTracker returns a tracker for the given stable_after.
func NewTracker(stableAfter time.Duration) *Tracker {
	return &Tracker{stableAfter: stableAfter, m: map[string]tracked{}}
}

// SetStableAfter changes how long a file has to be unchanged; what was seen so far still counts.
func (t *Tracker) SetStableAfter(d time.Duration) { t.stableAfter = d }

// Observe records the identity seen now and reports whether it has been unchanged for
// stable_after. A changed identity restarts the wait.
func (t *Tracker) Observe(name string, id fsx.Identity, now time.Time) bool {
	cur, ok := t.m[name]
	if !ok || cur.id != id {
		t.m[name] = tracked{id: id, since: now}
		return t.stableAfter <= 0
	}
	return now.Sub(cur.since) >= t.stableAfter
}

// Trust marks a file as complete that its writer has checked, so it does not wait for stable_after. If its
// identity is another one by the next look, it waits like any other.
func (t *Tracker) Trust(name string, id fsx.Identity) { t.m[name] = tracked{id: id} }

// Forget drops a name, e.g. after the file was moved (§8.3).
func (t *Tracker) Forget(name string) { delete(t.m, name) }

// Retain forgets every name not in present (files that left the inbox).
func (t *Tracker) Retain(present []Entry) {
	keep := make(map[string]bool, len(present))
	for _, e := range present {
		keep[e.Name] = true
	}
	for name := range t.m {
		if !keep[name] {
			delete(t.m, name)
		}
	}
}

// pdfTail is how many trailing bytes are searched for %%EOF (§8.2).
const pdfTail = 1024

// PDFComplete reports whether the last 1024 bytes of a PDF contain "%%EOF" (§8.2): a PDF still
// being copied usually lacks its trailer. Only files named *.pdf are checked; others are complete.
func PDFComplete(path string) (bool, error) {
	if !strings.EqualFold(filepath.Ext(path), ".pdf") {
		return true, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return false, fmt.Errorf("scan: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return false, fmt.Errorf("scan: %w", err)
	}
	off := fi.Size() - pdfTail
	if off < 0 {
		off = 0
	}
	buf := make([]byte, pdfTail)
	n, err := f.ReadAt(buf, off)
	if err != nil && err != io.EOF {
		return false, fmt.Errorf("scan: %w", err)
	}
	return bytes.Contains(buf[:n], []byte("%%EOF")), nil
}
