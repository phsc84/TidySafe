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
	var res VerifyResult
	files, err := monthFiles(dir)
	if err != nil {
		return res, err
	}
	want := map[int64]string{}
	for _, a := range anchors {
		want[a.Seq] = a.Hash
	}
	var prev *Record
	for _, path := range files {
		name := filepath.Base(path)
		if fromMonth != "" && name < fromMonth+".jsonl" {
			continue
		}
		recs, err := readFileRecords(path)
		if err != nil {
			return res, &VerifyError{Reason: err.Error()}
		}
		res.Files++
		for i := range recs {
			r := recs[i]
			if r.TS[:7]+".jsonl" != name {
				return res, &VerifyError{BadSeq: r.Seq, Reason: "record is in the wrong monthly file"}
			}
			switch {
			case prev == nil && fromMonth == "":
				if r.Seq != 1 || r.PrevHash != GenesisHash {
					return res, &VerifyError{BadSeq: r.Seq, Reason: "journal does not start at seq 1 / genesis"}
				}
			case prev != nil:
				if r.Seq != prev.Seq+1 {
					return res, &VerifyError{BadSeq: r.Seq, Reason: fmt.Sprintf("seq gap after %d", prev.Seq)}
				}
				if r.PrevHash != prev.Hash {
					return res, &VerifyError{BadSeq: r.Seq, Reason: "prev_hash does not match previous record"}
				}
			}
			if h, ok := want[r.Seq]; ok {
				if h != r.Hash {
					return res, &VerifyError{BadSeq: r.Seq, Reason: "anchor hash mismatch (record rewritten)"}
				}
				res.Anchors++
				delete(want, r.Seq)
			}
			if res.Records == 0 {
				res.FirstSeq = r.Seq
			}
			res.Records++
			prev = &recs[i]
		}
	}
	if prev != nil {
		res.LastSeq, res.LastHash = prev.Seq, prev.Hash
	}
	for seq := range want {
		if seq > res.LastSeq {
			return res, &VerifyError{BadSeq: seq, Reason: fmt.Sprintf("anchor beyond tail %d (truncation)", res.LastSeq)}
		}
		// Anchors before the verified range (fromMonth) are skipped.
	}
	return res, nil
}

// HashAt returns the hash of the record with the given seq.
func HashAt(dir string, seq int64) (string, error) {
	files, err := monthFiles(dir)
	if err != nil {
		return "", err
	}
	for i := len(files) - 1; i >= 0; i-- {
		recs, err := readFileRecords(files[i])
		if err != nil {
			return "", err
		}
		if len(recs) == 0 || recs[0].Seq > seq {
			continue
		}
		for _, r := range recs {
			if r.Seq == seq {
				return r.Hash, nil
			}
		}
		break
	}
	return "", fmt.Errorf("seq %d not found", seq)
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
