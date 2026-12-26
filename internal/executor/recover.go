package executor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"syscall"

	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
)

// Recovery statuses (§12.5).
const (
	StatusRecoveredOK       = "recovered_ok"
	StatusRecoveredNotMoved = "recovered_not_moved"
	StatusRecoveredConflict = "recovered_conflict"
	StatusRecoveredMissing  = "recovered_missing"
)

// ErrRecoveryHalt says that recovery found a conflict or a missing file; the daemon halts with the
// matching reason (recovery_conflict, recovery_missing).
var ErrRecoveryHalt = errors.New("executor: recovery requires a halt")

// Intent is an action_intent read back from the journal.
type Intent struct {
	Seq     int64
	FileID  string
	Actor   string
	ActorID string
	event.ActionIntent
}

// PendingIntents returns the action_intent records without an action_result (by intent_seq),
// in journal order.
func PendingIntents(recs []journal.Record) ([]Intent, error) {
	var intents []Intent
	done := map[int64]bool{}
	for _, r := range recs {
		switch r.Event {
		case "action_intent":
			b, _ := json.Marshal(r.Data)
			var in Intent
			if err := json.Unmarshal(b, &in); err != nil {
				return nil, fmt.Errorf("executor: intent seq %d: %w", r.Seq, err)
			}
			in.Seq, in.Actor = r.Seq, r.Actor
			if r.FileID != nil {
				in.FileID = *r.FileID
			}
			if r.ActorID != nil {
				in.ActorID = *r.ActorID
			}
			intents = append(intents, in)
		case "action_result":
			if n, ok := r.Data["intent_seq"].(json.Number); ok {
				if s, err := n.Int64(); err == nil {
					done[s] = true
				}
			} else if f, ok := r.Data["intent_seq"].(float64); ok {
				done[int64(f)] = true
			}
		}
	}
	var pending []Intent
	for _, in := range intents {
		if !done[in.Seq] {
			pending = append(pending, in)
		}
	}
	return pending, nil
}

// RecoveryResult is the outcome for one intent.
type RecoveryResult struct {
	Intent Intent
	Status string
}

// Recover examines every pending intent (§12.5) and journals an action_result for it:
//
//	source unchanged | destination has the file | status
//	no               | yes                      | recovered_ok
//	yes              | no                       | recovered_not_moved (processed again later)
//	yes              | yes                      | recovered_conflict → halt
//	no               | no                       | recovered_missing → halt
//
// A purge has no destination: without its source it was carried out (recovered_ok).
//
// It returns ErrRecoveryHalt with the first halting status. An intent whose places cannot be read, or whose
// move cannot be made durable, stays without a result, and the recovery ends with that error (C151).
func (x *Executor) Recover(pending []Intent) ([]RecoveryResult, error) {
	var out []RecoveryResult
	var haltErr error
	for _, in := range pending {
		status, err := x.examine(in)
		if err != nil {
			if haltErr != nil { // the user has to look into that one first
				return out, haltErr
			}
			return out, fmt.Errorf("executor: intent seq %d: %w", in.Seq, err)
		}
		data := event.ActionResult{IntentSeq: in.Seq, Op: in.Op, Status: status, Dst: in.Dst}
		if in.Op == OpPurge {
			data.Src, data.Dst = &in.Src, nil
		}
		if err := x.done(journal.Event{Actor: journal.ActorDaemon, FileID: in.FileID, Data: data}); err != nil {
			return out, err
		}
		out = append(out, RecoveryResult{Intent: in, Status: status})
		if (status == StatusRecoveredConflict || status == StatusRecoveredMissing) && haltErr == nil {
			haltErr = fmt.Errorf("%w: %s (intent seq %d)", ErrRecoveryHalt, status, in.Seq)
		}
	}
	return out, haltErr
}

// examine finds out what became of an intent (§12.5). What is recorded as moved lasts: the folders are synced.
func (x *Executor) examine(in Intent) (status string, err error) {
	src, srcThere, err := x.at(in.Src)
	if err != nil {
		return "", err
	}
	srcSame := srcThere && src.Regular() && src.Identity.Ino == in.Expect.Ino && src.Identity.Size == in.Expect.Size
	if srcSame && src.Identity.Dev != in.Expect.Dev { // the disk was mounted again (§12.7): the content decides
		if srcSame, err = x.holds(in.Src, in.FileID); err != nil {
			return "", err
		}
	}
	dstHas := false
	if in.Dst != nil {
		dst, there, err := x.at(*in.Dst)
		if err != nil {
			return "", err
		}
		if there && dst.Regular() {
			if dstHas = dst.Identity.Ino == in.Expect.Ino; !dstHas {
				if dstHas, err = x.holds(*in.Dst, in.FileID); err != nil {
					return "", err
				}
			}
		}
	}
	switch {
	case srcSame && dstHas:
		return StatusRecoveredConflict, nil
	case srcSame:
		return StatusRecoveredNotMoved, nil
	case dstHas:
		return StatusRecoveredOK, errors.Join(x.syncDirOf(in.Src), x.syncDirOf(*in.Dst))
	case x.CheckVolume() != nil: // the disk went away while we looked: no answer (C175)
		return "", errors.New("the archive volume is not available")
	case in.Op == OpPurge:
		return StatusRecoveredOK, x.syncDirOf(in.Src)
	}
	return StatusRecoveredMissing, nil
}

// at looks at a location. "Not there" is an answer, any other error is none.
func (x *Executor) at(l Loc) (info fsx.Info, there bool, err error) {
	p, err := x.abs(l)
	if err != nil {
		return info, false, nil // no such place: nothing can be there
	}
	info, err = fsx.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return info, false, nil
	}
	return info, err == nil, err
}

// holds reports whether the file at l has the content fileID.
func (x *Executor) holds(l Loc, fileID string) (bool, error) {
	p, err := x.abs(l)
	if err != nil {
		return false, err
	}
	sum, err := FileSHA256(p)
	return err == nil && sum == fileID, err
}

// syncDirOf makes a rename or removal at l durable. A folder that is gone needs nothing.
func (x *Executor) syncDirOf(l Loc) error {
	p, err := x.abs(l)
	if err != nil {
		return err
	}
	if err := x.SyncDir(filepath.Dir(p)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
