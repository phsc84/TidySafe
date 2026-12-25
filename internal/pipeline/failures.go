package pipeline

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/scan"
)

// Per-file errors, blocked files, retry and vanished review items (M2.2, §12.6, §8.4, §14.1).

// fileError applies §12.6 to a file whose processing failed unexpectedly: backoff of 1 s, 5 s
// and 30 s; at the next failure one to_review (action_failed); at the failure after that the
// file is blocked (silent until `tidysafe retry`). Consecutive errors trip the circuit breaker.
// It returns the outcome: "error", or review when the step to review moved the file.
func (d *Daemon) fileError(e scan.Entry, err error) string {
	d.log.Error("file processing failed", "name_len", len(e.Name), "error", err.Error())
	f := d.run.failures[e.Name]
	if f == nil {
		f = &failure{identity: e.Info.Identity}
		d.run.failures[e.Name] = f
	}
	f.attempts++
	outcome := "error"
	switch {
	case f.attempts <= len(backoff):
		f.next = d.clk.Now().Add(backoff[f.attempts-1])
	case !f.escalated:
		f.next = d.clk.Now().Add(backoff[len(backoff)-1])
		outcome = d.escalate(e, f)
	default:
		d.block(e, f)
	}
	d.errorCount++
	if d.errorCount >= d.cfg.Policy.Runtime.CircuitBreaker.ConsecutiveErrors {
		d.halt(HaltCircuitBreaker, fmt.Sprintf("%d consecutive errors", d.errorCount))
	}
	return outcome
}

// escalate is the one step to review after the backoff (§12.6). The file is hashed directly
// (the failing path may be the working copy); a file that cannot even be read stays in the
// inbox and is retried every 30 s until the circuit breaker halts. So does a copy of a known document.
func (d *Daemon) escalate(e scan.Entry, f *failure) string {
	path := filepath.Join(d.cfg.Policy.Paths.Inbox, e.Name)
	info, err := fsx.Lstat(path)
	if err != nil || info.Identity != e.Info.Identity {
		return "error" // changed or gone: seen again at the next scan
	}
	fileID, err := executor.FileSHA256(path)
	if err != nil {
		return "error"
	}
	// A second copy of a document that has its place: that one keeps it (C171). The copy is tried again like
	// a file that cannot be read.
	if s := one[string](d, `SELECT status FROM files WHERE file_id = ?`, fileID); s == "archived" || s == "review" {
		return "error"
	}
	f.fileID = fileID
	if err := d.ensureDetected(e, fileID); err != nil {
		return "error"
	}
	mode := d.moveMode(false)
	res, err := d.move(executor.MoveRequest{Op: executor.OpToReview, FileID: fileID,
		Src: executor.Loc{Root: executor.RootInbox, Path: e.Name}, Expect: e.Info.Identity, Mode: mode,
		Names: numbered(naming.ReviewName(fileID, e.Name, extOf(e.Name)))})
	if err != nil {
		return "error"
	}
	switch res.Status {
	case executor.StatusOK, executor.StatusDryRun:
		f.escalated, f.intentSeq = true, res.IntentSeq
		dec := decide.Decision{Kind: decide.Review, Reason: executor.ReasonActionFailed}
		if err := d.reviewCreated(fileID, dec, res.Status == executor.StatusDryRun); err != nil {
			return "error"
		}
		if res.Status == executor.StatusOK {
			delete(d.run.failures, e.Name)
			return decide.Review
		}
		return "error" // dry run: the file stays and fails again → blocked
	case executor.StatusDeferred:
		return "error" // try the step again after 30 s
	}
	d.block(e, f) // the step to review failed as well
	return "error"
}

// block records the file as blocked (§12.6, §16.3: action_result failed, error.code blocked).
func (d *Daemon) block(e scan.Entry, f *failure) {
	f.blocked = true
	if f.fileID == "" {
		return // never hashed: blocked for this daemon run only
	}
	d.runEvent(f.fileID, event.ActionResult{IntentSeq: f.intentSeq, Op: executor.OpToReview, Status: executor.StatusFailed,
		Dst: &event.Loc{Root: executor.RootInbox, Path: e.Name}, Error: &event.Failure{Code: "blocked"}})
	d.log.Warn("file blocked after repeated errors; run tidysafe retry <file_id>", "file_id", f.fileID)
}

// ensureDetected journals file_detected if the index does not know the file in the inbox yet
// (the error may have happened before detection).
func (d *Daemon) ensureDetected(e scan.Entry, fileID string) error {
	var root, rel sql.NullString
	found, err := d.find(`SELECT root, rel_path FROM files WHERE file_id = ?`, []any{fileID}, &root, &rel)
	if err != nil || found && root.String == executor.RootInbox && rel.String == e.Name {
		return err
	}
	_, err = d.runEvent(fileID, event.FileDetected{OriginalName: e.Name, Size: e.Info.Identity.Size})
	return err
}

func extOf(name string) string {
	return strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
}

// heldBack: the file waits for its next attempt, or is blocked until `tidysafe retry` (§12.6, row 3), also from
// before a restart. Another file under the same name, like the next scan of a scanner that always writes
// scan.pdf, is a document of its own (C180).
func (d *Daemon) heldBack(e scan.Entry, path string, now time.Time) bool {
	f := d.run.failures[e.Name]
	if f == nil || f.identity != e.Info.Identity {
		delete(d.run.failures, e.Name)
		blocked := one[string](d, `SELECT file_id FROM files WHERE root = 'inbox' AND rel_path = ? AND status = 'blocked'`, e.Name)
		if blocked == "" {
			return false
		}
		sum, err := executor.FileSHA256(path)
		if err != nil {
			return true // looked at again at the next scan
		}
		if sum != blocked {
			return false
		}
		f = &failure{identity: e.Info.Identity, fileID: blocked, blocked: true} // so that it is read once only
		d.run.failures[e.Name] = f
	}
	return f.blocked || now.Before(f.next)
}

// RetryResult answers `retry`.
type RetryResult struct {
	FileID string `json:"file_id"`
	Name   string `json:"name"`
}

// retry unblocks a file (§17.2, §8.4: blocked → inbox); it is processed at the next scan.
func (d *Daemon) retry(fileID string, peer control.Peer) (any, error) {
	var status string
	var rel sql.NullString
	found, err := d.find(`SELECT status, rel_path FROM files WHERE file_id = ?`, []any{fileID}, &status, &rel)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, control.Errorf(control.CodeNotFound, "unknown file_id")
	}
	if status != "blocked" {
		return nil, control.Errorf(control.CodeConflict, "the file is %s, not blocked", status)
	}
	if _, err := d.appendAs(journal.Event{Actor: journal.ActorUser, ActorID: peer.ActorID(), FileID: fileID, Data: event.Retry{}}); err != nil {
		return nil, err
	}
	if d.run != nil {
		delete(d.run.failures, rel.String)
		for k := range d.run.deferred {
			if strings.HasPrefix(k, rel.String+"\x00") {
				delete(d.run.deferred, k)
			}
		}
	}
	return RetryResult{FileID: fileID, Name: rel.String}, nil
}

// checkReview compares review/ with the review items at each scan. If the folder or its volume cannot be
// reached, every file would look removed: then nothing is said about any of them (C151).
func (d *Daemon) checkReview() {
	if d.run.exec.CheckVolume() != nil {
		return
	}
	if fi, err := os.Lstat(d.cfg.Policy.Paths.Review); err != nil || !fi.IsDir() {
		return
	}
	d.closeVanished()
	d.addMissingItems()
}

// addMissingItems opens the review item of a document that lies in review/ without one, because TidySafe
// was stopped between the move and its review_created (§14.1, C151). Nobody would see it otherwise.
func (d *Daemon) addMissingItems() {
	type doc struct{ fileID, rel string }
	var list []doc
	err := d.rows(`SELECT file_id, rel_path FROM files  WHERE status = 'review' AND root = 'review' AND file_id NOT IN (
		SELECT file_id FROM review_items WHERE virtual = 0 AND status IN ('open', 'unfiled') AND file_id IS NOT NULL) ORDER BY last_seq`, nil, func(scan func(...any) error) error {
		var f doc
		err := scan(&f.fileID, &f.rel)
		list = append(list, f)
		return err
	})
	if err != nil {
		return
	}
	for _, f := range list {
		p, err := fsx.Join(d.cfg.Policy.Paths.Review, f.rel)
		if err != nil {
			continue
		}
		if info, err := fsx.Lstat(p); err != nil || !info.Regular() {
			continue
		}
		dec, err := d.lostDecision(f.fileID, f.rel)
		if err != nil {
			return
		}
		if err := d.reviewCreated(f.fileID, dec, false); err != nil {
			d.log.Error("review item not created", "file_id", f.fileID, "error", errorCode(err))
			return
		}
		d.log.Warn("review item was missing", "file_id", f.fileID)
	}
}

// lostDecision is why a document came to review, from the journal, with what the index knows about it.
func (d *Daemon) lostDecision(fileID, rel string) (decide.Decision, error) {
	dec := decide.Decision{Kind: decide.Review, Reason: executor.ReasonActionFailed}
	var from sql.NullString // where an undo took it from
	if _, err := d.find(`SELECT CASE WHEN data->>'$.op' = 'undo' THEN data->>'$.src.path' END FROM events
		WHERE file_id = ? AND event = 'action_intent' ORDER BY seq DESC LIMIT 1`, []any{fileID}, &from); err != nil {
		return dec, err
	}
	if from.Valid {
		dec.Reason, rel = ReasonUndone, from.String
	} else {
		var kind, reason, fields string
		found, err := d.find(`SELECT data->>'$.decision', data->>'$.reason', COALESCE(data->>'$.fields', '[]') FROM events
			WHERE file_id = ? AND event = 'decision' ORDER BY seq DESC LIMIT 1`, []any{fileID}, &kind, &reason, &fields)
		if err != nil {
			return dec, err
		}
		if found && kind == decide.Review {
			dec.Reason = reason
			if err := json.Unmarshal([]byte(fields), &dec.Fields); err != nil {
				return dec, fmt.Errorf("pipeline: %w", err)
			}
		}
	}
	prop, err := d.currentValues(fileID, baseName(rel))
	if err == nil && (prop.Method != "" || prop.Category != "") { // else it was never classified
		dec.Proposal = prop
	}
	return dec, err
}

// closeVanished closes review items whose file is no longer in review/ (§14.1, §8.4: vanished → gone), also
// those the user left unfiled: the same document would be called a duplicate of nothing (C170). Virtual
// items (dry run) have no file there and are left alone.
func (d *Daemon) closeVanished() {
	review := d.cfg.Policy.Paths.Review
	gone := d.waitingItems(func(it waitingItem) bool {
		p, err := fsx.Join(review, it.rel)
		if err != nil {
			return false
		}
		_, err = os.Lstat(p)
		return errors.Is(err, fs.ErrNotExist)
	})
	if len(gone) == 0 {
		return
	}
	if fi, err := os.Stat(review); err != nil || !fi.IsDir() || d.run.exec.CheckVolume() != nil {
		return // the disk went away while we looked (C168)
	}
	d.closeItems(gone)
}

// closeReplaced closes the item of a document that has arrived again while another file lies in its place in
// review/, e.g. because the user edited it there. The document gets a new item or is filed; the old item
// could never be resolved any more (C185). The file in review/ is not touched.
func (d *Daemon) closeReplaced(fileID string) {
	d.closeItems(d.waitingItems(func(it waitingItem) bool { return it.fileID == fileID }))
}

type waitingItem struct {
	id, fileID, rel string
	version         int64
}

// waitingItems are the review items with a file in review/, open or left unfiled, that which chooses.
func (d *Daemon) waitingItems(which func(waitingItem) bool) (list []waitingItem) {
	err := d.rows(`SELECT id, file_id, rel_path, version FROM review_items WHERE status IN ('open', 'unfiled') AND virtual = 0 AND rel_path IS NOT NULL`, nil, func(scan func(...any) error) error {
		var it waitingItem
		if err := scan(&it.id, &it.fileID, &it.rel, &it.version); err != nil {
			return err
		}
		if which(it) {
			list = append(list, it)
		}
		return nil
	})
	if err != nil {
		return nil
	}
	return list
}

func (d *Daemon) closeItems(list []waitingItem) {
	for _, it := range list {
		d.runEvent(it.fileID, event.ReviewResolved{ReviewID: it.id, Action: "vanished", Version: it.version + 1})
	}
}
