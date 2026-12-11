package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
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
		f = &failure{}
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
// inbox and is retried every 30 s until the circuit breaker halts.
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
	f.fileID = fileID
	if err := d.ensureDetected(e, fileID); err != nil {
		return "error"
	}
	mode := d.moveMode(false)
	res, err := d.move(executor.MoveRequest{Op: executor.OpToReview, FileID: fileID,
		Src: executor.Loc{Root: executor.RootInbox, Path: e.Name}, Expect: e.Info.Identity, Mode: mode,
		Names: []string{naming.ReviewName(fileID, e.Name, extOf(e.Name))}})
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
	d.runEvent("action_result", f.fileID, map[string]any{"intent_seq": f.intentSeq, "op": executor.OpToReview,
		"status": executor.StatusFailed, "dst": executor.Loc{Root: executor.RootInbox, Path: e.Name},
		"error": map[string]any{"code": "blocked"}})
	d.log.Warn("file blocked after repeated errors; run tidysafe retry <file_id>", "file_id", f.fileID)
}

// ensureDetected journals file_detected if the index does not know the file in the inbox yet
// (the error may have happened before detection).
func (d *Daemon) ensureDetected(e scan.Entry, fileID string) error {
	var root, rel sql.NullString
	err := d.ix.DB().QueryRow(`SELECT root, rel_path FROM files WHERE file_id = ?`, fileID).Scan(&root, &rel)
	if err == nil && root.String == executor.RootInbox && rel.String == e.Name {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = d.runEvent("file_detected", fileID, map[string]any{"original_name": e.Name, "size": e.Info.Identity.Size, "type": ""})
	return err
}

func extOf(name string) string {
	return strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
}

// blockedInInbox reports whether the index has a blocked file at inbox/<name>.
func (d *Daemon) blockedInInbox(name string) bool {
	var n int
	d.ix.DB().QueryRow(`SELECT COUNT(*) FROM files WHERE root = 'inbox' AND rel_path = ? AND status = 'blocked'`, name).Scan(&n)
	return n > 0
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
	err := d.ix.DB().QueryRow(`SELECT status, rel_path FROM files WHERE file_id = ?`, fileID).Scan(&status, &rel)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, control.Errorf(control.CodeNotFound, "unknown file_id")
	}
	if err != nil {
		return nil, err
	}
	if status != "blocked" {
		return nil, control.Errorf(control.CodeConflict, "the file is %s, not blocked", status)
	}
	if _, err := d.appendAs(journal.Event{Event: "retry", Actor: journal.ActorUser, ActorID: peer.ActorID(), FileID: fileID}); err != nil {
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

// closeVanished closes open review items whose file is no longer in review/ (§14.1, §8.4:
// vanished → gone). Virtual items (dry run) have no file there and are left alone.
func (d *Daemon) closeVanished() {
	rows, err := d.ix.DB().QueryContext(context.Background(),
		`SELECT id, file_id, rel_path, version FROM review_items WHERE status = 'open' AND virtual = 0 AND rel_path IS NOT NULL`)
	if err != nil {
		return
	}
	type item struct {
		id, fileID, rel string
		version         int64
	}
	var gone []item
	review := d.cfg.Policy.Paths.Review
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.fileID, &it.rel, &it.version) != nil {
			continue
		}
		p, err := fsx.Join(review, it.rel)
		if err != nil {
			continue
		}
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			gone = append(gone, it)
		}
	}
	rows.Close()
	for _, it := range gone {
		d.runEvent("review_resolved", it.fileID, map[string]any{"review_id": it.id, "action": "vanished",
			"values": map[string]any{}, "corrected": false, "version": it.version + 1})
	}
}
