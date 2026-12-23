package pcapp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/wire"
)

// anchors.log: lines "<RFC 3339 time> <seq> <hash>" (§20.5), the format `tidysafe verify-log
// --anchors-file` reads. The app only appends; only its removal deletes the file (§20.3.3).

var anchorHashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// AnchorLine is one recorded anchor.
type AnchorLine struct {
	Seq  int64
	Hash string
}

// LastAnchor returns the last valid line of anchors.log; bad lists the numbers of lines that could
// not be read (they are skipped and logged, §20.5). A missing file is no error.
func LastAnchor(path string) (last AnchorLine, ok bool, bad []int, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return last, false, nil, nil
	}
	if err != nil {
		return last, false, nil, err
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 {
			bad = append(bad, n)
			continue
		}
		seq, perr := strconv.ParseInt(f[1], 10, 64)
		h := strings.ToLower(f[2])
		if perr != nil || seq < 1 || !anchorHashRe.MatchString(h) {
			bad = append(bad, n)
			continue
		}
		last, ok = AnchorLine{Seq: seq, Hash: h}, true
	}
	return last, ok, bad, sc.Err()
}

// AppendAnchor adds the anchor a at time t.
func AppendAnchor(path string, t time.Time, a wire.Anchor) error {
	h := strings.ToLower(a.Hash)
	if a.Seq < 1 || !anchorHashRe.MatchString(h) {
		return fmt.Errorf("not an anchor: seq %d", a.Seq)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, werr := fmt.Fprintf(f, "%s %d %s\n", t.UTC().Format(time.RFC3339), a.Seq, h)
	return errors.Join(werr, f.Close())
}

// AnchorOutcome is the result of one anchor check.
type AnchorOutcome int

const (
	// AnchorSkipped: network error or 503; nothing appended, no mismatch (§20.5).
	AnchorSkipped AnchorOutcome = iota
	// AnchorOK: the recorded anchor matches (or there was none); the tail was appended.
	AnchorOK
	// AnchorMismatch: a record was rewritten, or the journal was truncated.
	AnchorMismatch
)

// AnchorReader is the part of API the check needs.
type AnchorReader interface {
	Anchor(ctx context.Context, seq int64) (wire.Anchor, error)
}

// AnchorResult is what the app needs from a check.
type AnchorResult struct {
	Outcome  AnchorOutcome
	Tail     wire.Anchor
	At       int64  // the recorded seq that did not match
	Detail   string // for app.log
	BadLines []int
}

// CheckAnchor compares the last line of anchors.log with the journal and appends the tail, so each
// mismatch is reported once (§20.5).
func CheckAnchor(ctx context.Context, api AnchorReader, path string, now time.Time) AnchorResult {
	last, have, bad, err := LastAnchor(path)
	if err != nil {
		return AnchorResult{Outcome: AnchorSkipped, Detail: "anchors.log: " + err.Error()}
	}
	tail, err := api.Anchor(ctx, 0)
	if err != nil {
		return AnchorResult{Outcome: AnchorSkipped, Detail: "anchor: " + err.Error(), BadLines: bad}
	}
	res := AnchorResult{Outcome: AnchorOK, Tail: tail, BadLines: bad}
	if have {
		switch {
		case tail.Seq < last.Seq:
			res.Outcome, res.At, res.Detail = AnchorMismatch, last.Seq, fmt.Sprintf("tail %d is before the recorded seq %d (truncation)", tail.Seq, last.Seq)
		default:
			at, err := api.Anchor(ctx, last.Seq)
			switch {
			case errors.Is(err, ErrNoRecord):
				res.Outcome, res.At, res.Detail = AnchorMismatch, last.Seq, fmt.Sprintf("seq %d is gone (truncation)", last.Seq)
			case err != nil:
				return AnchorResult{Outcome: AnchorSkipped, Detail: "anchor: " + err.Error(), BadLines: bad}
			case !strings.EqualFold(at.Hash, last.Hash):
				res.Outcome, res.At, res.Detail = AnchorMismatch, last.Seq, fmt.Sprintf("hash at seq %d differs (record rewritten)", last.Seq)
			}
		}
	}
	if tail.Seq >= 1 {
		if err := AppendAnchor(path, now, tail); err != nil && res.Detail == "" {
			res.Detail = "anchors.log not written: " + err.Error()
		}
	}
	return res
}
