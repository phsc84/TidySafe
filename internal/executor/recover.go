package executor

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
)

// Recovery statuses (§12.5).
const (
	StatusRecoveredOK       = "recovered_ok"
	StatusRecoveredNotMoved = "recovered_not_moved"
	StatusRecoveredConflict = "recovered_conflict"
	StatusRecoveredMissing  = "recovered_missing"
)

// ErrRecoveryHalt: recovery found a conflict or a missing file; the daemon halts with the
// matching reason (recovery_conflict, recovery_missing).
var ErrRecoveryHalt = errors.New("executor: recovery requires a halt")

// Intent is an action_intent read back from the journal.
type Intent struct {
	Seq     int64
	FileID  string
	Actor   string
	ActorID string
	Op      string `json:"op"`
	Src     Loc    `json:"src"`
	Dst     Loc    `json:"dst"`
	Mode    string `json:"mode"`
	Expect  struct {
		Dev  uint64 `json:"dev"`
		Ino  uint64 `json:"ino"`
		Size int64  `json:"size"`
	} `json:"expect"`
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
// It returns ErrRecoveryHalt with the first halting status.
func (x *Executor) Recover(pending []Intent) ([]RecoveryResult, error) {
	var out []RecoveryResult
	var haltErr error
	for _, in := range pending {
		srcSame := false
		if p, err := x.abs(in.Src); err == nil {
			if info, err := fsx.Lstat(p); err == nil && info.Regular() && info.Identity.Ino == in.Expect.Ino && info.Identity.Size == in.Expect.Size {
				srcSame = info.Identity.Dev == in.Expect.Dev
				if !srcSame { // the disk has another device number since it was mounted again (§12.7): the content decides
					sum, err := FileSHA256(p)
					srcSame = err == nil && sum == in.FileID
				}
			}
		}
		dstHas := false
		if p, err := x.abs(in.Dst); err == nil {
			if info, err := fsx.Lstat(p); err == nil && info.Regular() {
				if info.Identity.Ino == in.Expect.Ino {
					dstHas = true
				} else if sum, err := FileSHA256(p); err == nil && sum == in.FileID {
					dstHas = true
				}
			}
		}
		status := StatusRecoveredMissing
		switch {
		case !srcSame && dstHas:
			status = StatusRecoveredOK
		case srcSame && !dstHas:
			status = StatusRecoveredNotMoved
		case srcSame && dstHas:
			status = StatusRecoveredConflict
		case in.Op == OpPurge:
			status = StatusRecoveredOK
		}
		data := map[string]any{"intent_seq": in.Seq, "op": in.Op, "status": status, "dst": in.Dst}
		if in.Op == OpPurge {
			data["src"], data["dst"] = in.Src, nil
		}
		if _, err := x.Append(journal.Event{Event: "action_result", Actor: journal.ActorDaemon, FileID: in.FileID, Data: data}); err != nil {
			return out, err
		}
		out = append(out, RecoveryResult{Intent: in, Status: status})
		if (status == StatusRecoveredConflict || status == StatusRecoveredMissing) && haltErr == nil {
			haltErr = fmt.Errorf("%w: %s (intent seq %d)", ErrRecoveryHalt, status, in.Seq)
		}
	}
	return out, haltErr
}
