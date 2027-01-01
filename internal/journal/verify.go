package journal

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
)

// Anchor is a (seq, hash) pair recorded outside the Mac (SPEC §20.5).
type Anchor struct {
	Seq  int64
	Hash string
}

// VerifyResult summarizes a successful verification.
type VerifyResult struct {
	Files    int
	Records  int64
	FirstSeq int64
	LastSeq  int64
	LastHash string
	Anchors  int // anchors checked
}

// VerifyError reports the first failure. BadSeq is 0 when no record could be attributed.
type VerifyError struct {
	BadSeq int64
	Reason string
}

func (e *VerifyError) Error() string {
	if e.BadSeq > 0 {
		return fmt.Sprintf("verification failed at seq %d: %s", e.BadSeq, e.Reason)
	}
	return "verification failed: " + e.Reason
}

// Verify checks every journal file in dir (optionally starting at month "YYYY-MM"):
// strict parsing, canonical form, hashes, seq continuity and the hash chain. Anchors within
// the verified range must match; an anchor beyond the tail indicates truncation.
func Verify(dir, fromMonth string, anchors []Anchor) (VerifyResult, error) {
	files, err := monthFiles(dir)
	if err != nil {
		return VerifyResult{}, err
	}
	c := chain{whole: fromMonth == "", want: map[int64]string{}}
	for _, a := range anchors {
		if h, ok := c.want[a.Seq]; ok && h != a.Hash { // the PC saw both: one of them is not in the journal any more (C249)
			return c.res, &VerifyError{BadSeq: a.Seq, Reason: "two anchors with different hashes (record rewritten)"}
		}
		c.want[a.Seq] = a.Hash
	}
	for _, path := range files {
		name := filepath.Base(path)
		if fromMonth != "" && name < fromMonth+".jsonl" {
			continue
		}
		recs, err := readFileRecords(path)
		if err != nil {
			return c.res, &VerifyError{Reason: err.Error()}
		}
		c.res.Files++
		for i := range recs {
			if reason := c.check(&recs[i], name); reason != "" {
				return c.res, &VerifyError{BadSeq: recs[i].Seq, Reason: reason}
			}
		}
	}
	if c.prev != nil {
		c.res.LastSeq, c.res.LastHash = c.prev.Seq, c.prev.Hash
	}
	for seq := range c.want {
		if seq > c.res.LastSeq {
			return c.res, &VerifyError{BadSeq: seq, Reason: fmt.Sprintf("anchor beyond tail %d (truncation)", c.res.LastSeq)}
		}
		// Anchors before the verified range (fromMonth) are skipped.
	}
	return c.res, nil
}

// chain is the state of Verify between two records.
type chain struct {
	res   VerifyResult
	whole bool             // the first record must be the first of the journal
	want  map[int64]string // the anchors not met yet, by seq
	prev  *Record
	file  string // that of prev
}

// check says what is wrong with r, the next record, in the monthly file name; "" if nothing is.
func (c *chain) check(r *Record, name string) string {
	// Only the first record of a file has to be of its month: the clock may have been set back since (C159).
	if month := r.TS[:7] + ".jsonl"; month > name || month < name && c.file != name {
		return "record is in the wrong monthly file"
	}
	c.file = name
	switch {
	case c.prev == nil && c.whole:
		if r.Seq != 1 || r.PrevHash != GenesisHash {
			return "journal does not start at seq 1 / genesis"
		}
	case c.prev != nil:
		if r.Seq != c.prev.Seq+1 {
			return fmt.Sprintf("seq gap after %d", c.prev.Seq)
		}
		if r.PrevHash != c.prev.Hash {
			return "prev_hash does not match previous record"
		}
	}
	if h, ok := c.want[r.Seq]; ok {
		if h != r.Hash {
			return "anchor hash mismatch (record rewritten)"
		}
		c.res.Anchors++
		delete(c.want, r.Seq)
	}
	if c.res.Records == 0 {
		c.res.FirstSeq = r.Seq
	}
	c.res.Records++
	c.prev = r
	return ""
}

// ParseAnchor parses "SEQ:HASH".
func ParseAnchor(s string) (Anchor, error) {
	seqStr, h, ok := strings.Cut(s, ":")
	if !ok {
		return Anchor{}, errors.New("anchor must be SEQ:HASH")
	}
	return newAnchor(seqStr, h)
}

// ParseAnchorsFile reads the PC's anchors.log: lines "<ISO time> <seq> <hash>".
// Blank lines and lines starting with '#' are ignored. A UTF-8 BOM is tolerated.
func ParseAnchorsFile(r io.Reader) ([]Anchor, error) {
	var out []Anchor
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 {
			return nil, fmt.Errorf("anchors line %d: want '<time> <seq> <hash>'", n)
		}
		a, err := newAnchor(f[1], f[2])
		if err != nil {
			return nil, fmt.Errorf("anchors line %d: %w", n, err)
		}
		out = append(out, a)
	}
	return out, sc.Err()
}

func newAnchor(seqStr, h string) (Anchor, error) {
	seq, err := strconv.ParseInt(seqStr, 10, 64)
	if err != nil || seq < 1 {
		return Anchor{}, fmt.Errorf("invalid seq %q", seqStr)
	}
	h = strings.ToLower(h)
	if !hexHashRe.MatchString(h) {
		return Anchor{}, fmt.Errorf("invalid hash %q", h)
	}
	return Anchor{Seq: seq, Hash: h}, nil
}
