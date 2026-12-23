package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/naming"
)

// The trash (C143, §12.8): a document that should never have been taken in leaves the review folder,
// because the user deleted it or has it back in Downloads. It can be restored until TrashDays are
// over; then the worker removes it for good.

// TrashDays is how long a document stays in the trash.
const TrashDays = 30

// maxPurge is how many files one step removes, so that commands do not wait.
const maxPurge = 20

func trashDir(p *config.Policy) string { return filepath.Join(p.Paths.Review, executor.TrashDir) }

// numbered are the names for a file in the trash or in review: as they are, then with _2, _3 …
func numbered(name string) []string {
	ext := path.Ext(name)
	names, _ := executor.Names(func(suffix string) (string, error) { return strings.TrimSuffix(name, ext) + suffix + ext, nil })
	return names
}

// Trash moves a waiting document, open or left unfiled, into the trash. op is executor.OpDelete, or
// executor.OpReturn after the PC has checked its copy.
func (d *Daemon) Trash(reviewID, op string, version int64, actorID string) error {
	if op != executor.OpDelete && op != executor.OpReturn {
		return control.Errorf(control.CodeBadRequest, "unknown action")
	}
	it, err := d.loadItem(reviewID)
	if err != nil {
		return err
	}
	switch {
	case it.version != version:
		return control.Errorf(control.CodeConflict, "This item changed. Review again.")
	case it.virtual:
		return control.Errorf(control.CodeConflict, "dry run: virtual items are not resolvable")
	case it.status != "open" && it.status != "unfiled":
		return control.Errorf(control.CodeConflict, "the item is %s", it.status)
	case it.fileStatus != "review" || it.fileRoot != executor.RootReview:
		return control.Errorf(control.CodeConflict, "the file is not in review")
	}
	return d.userMove(op, it.fileID, executor.Loc{Root: executor.RootReview, Path: it.fileRel}, numbered(path.Base(it.fileRel)), actorID)
}

// Restore takes a document out of the trash; it waits for the user again. version is files.last_seq.
func (d *Daemon) Restore(fileID string, version int64, actorID string) (UndoResult, error) {
	var status, root, rel, original, reviewID string
	var seq int64
	err := d.ix.DB().QueryRow(`SELECT f.status, COALESCE(f.root, ''), COALESCE(f.rel_path, ''), f.original_name, f.last_seq,
		COALESCE((SELECT review_id FROM trash WHERE rel_path = f.rel_path AND f.root = 'trash'), '') FROM files f WHERE f.file_id = ?`, fileID).
		Scan(&status, &root, &rel, &original, &seq, &reviewID)
	if errors.Is(err, sql.ErrNoRows) {
		return UndoResult{}, control.Errorf(control.CodeNotFound, "unknown file")
	}
	if err != nil {
		return UndoResult{}, err
	}
	if root != executor.RootTrash || reviewID == "" {
		return UndoResult{}, control.Errorf(control.CodeConflict, "the document is not in the trash")
	}
	if seq != version {
		return UndoResult{}, control.Errorf(control.CodeConflict, "This document changed. Check it again.")
	}
	name := naming.ReviewName(fileID, original, extOf(rel))
	if err := d.userMove(executor.OpRestore, fileID, executor.Loc{Root: executor.RootTrash, Path: rel}, numbered(name), actorID); err != nil {
		return UndoResult{}, err
	}
	return UndoResult{ReviewID: reviewID}, nil
}

// userMove is a move the user asked for, whose result says everything the index has to know.
func (d *Daemon) userMove(op, fileID string, src executor.Loc, names []string, actorID string) error {
	if err := d.gateErr(); err != nil {
		return err
	}
	mode := d.cfg.Policy.Runtime.Mode
	if mode == config.ModeDryRun {
		return control.Errorf(control.CodeConflict, "dry run: nothing moves")
	}
	expect, err := d.checkedIdentity(src, fileID)
	if err != nil {
		return err
	}
	res, err := d.move(executor.MoveRequest{Op: op, FileID: fileID, Src: src, Expect: expect, Names: names, Mode: mode,
		Actor: journal.ActorUser, ActorID: actorID})
	if err != nil {
		return err
	}
	return moveErr(res)
}

// purgeTick removes what has been in the trash for TrashDays (§12.8). Dry run removes nothing (I8). A
// file that is not the document any more stays, and is looked at again after a restart.
func (d *Daemon) purgeTick() {
	if d.gate() != "" || d.journalBroken || d.indexBroken || d.cfg.Policy.Runtime.Mode == config.ModeDryRun {
		return
	}
	var due []trashEntry
	before := d.clk.Now().Add(-TrashDays * 24 * time.Hour).UTC().Format(journal.TimeLayout)
	rows, err := d.ix.DB().Query(`SELECT rel_path, file_id FROM trash WHERE at <= ? ORDER BY at`, before)
	if err != nil {
		d.log.Error("trash not read", "error", err.Error())
		return
	}
	for rows.Next() {
		var e trashEntry
		if rows.Scan(&e.rel, &e.fileID) == nil && !d.run.keepTrash[e.rel] && len(due) < maxPurge {
			due = append(due, e)
		}
	}
	rows.Close()
	for _, e := range due {
		gone, err := d.purge(e, journal.ActorDaemon, "")
		if err != nil {
			return
		}
		if !gone {
			d.run.keepTrash[e.rel] = true
		}
	}
}

type trashEntry struct {
	rel, fileID string
	seq         int64
}

// purge removes one document from the trash for good. gone is false if the file has to stay, because it
// is not the document any more; an error ends the whole step.
func (d *Daemon) purge(e trashEntry, actor, actorID string) (gone bool, err error) {
	res, err := d.run.exec.Purge(e.fileID, e.rel, actor, actorID)
	switch {
	case err != nil:
		d.log.Error("trash not emptied", "file_id", e.fileID, "error", err.Error())
		return false, err
	case res.Status == executor.StatusDeferred:
		return false, moveErr(res)
	case res.Status != executor.StatusOK:
		d.log.Warn("file in the trash not removed", "file_id", e.fileID, "status", res.Status, "reason", res.Reason)
		return false, nil
	}
	d.dropCache(e.fileID)
	return true, nil
}

// EmptyResult is what emptying the trash has done, also when it was broken off.
type EmptyResult struct {
	Removed int
	Kept    int // not the documents any more: they stay
}

// emptyStep purges the next maxPurge documents put into the trash after event after and up to event
// upTo. next is 0 when that was all.
func (d *Daemon) emptyStep(after, upTo int64, res *EmptyResult, actorID string) (next int64, err error) {
	if err := d.gateErr(); err != nil {
		return 0, err
	}
	if d.cfg.Policy.Runtime.Mode == config.ModeDryRun {
		return 0, control.Errorf(control.CodeConflict, "dry run: nothing is removed")
	}
	rows, err := d.ix.DB().Query(`SELECT rel_path, file_id, seq FROM trash WHERE seq > ? AND seq <= ? ORDER BY seq LIMIT ?`, after, upTo, maxPurge)
	if err != nil {
		return 0, err
	}
	var list []trashEntry
	for rows.Next() {
		var e trashEntry
		if err := rows.Scan(&e.rel, &e.fileID, &e.seq); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, e)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	for _, e := range list {
		gone, err := d.purge(e, journal.ActorUser, actorID)
		if err != nil {
			return 0, err
		}
		if gone {
			res.Removed++
		} else {
			res.Kept++
		}
	}
	if len(list) < maxPurge {
		return 0, nil
	}
	return list[len(list)-1].seq, nil
}

// EmptyTrash removes everything from the trash that was put there up to event upTo, the newest the
// user has seen (C144). It works in steps, so that other commands get their turn, and goes on to the
// end when ctx is over.
func (d *Daemon) EmptyTrash(ctx context.Context, upTo int64, actorID string) (EmptyResult, error) {
	type answer struct {
		res EmptyResult
		err error
	}
	done := make(chan answer, 1)
	go func() {
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
		defer cancel()
		var sum EmptyResult
		for after := int64(0); ; {
			step := &EmptyResult{}
			v, err := d.submit(work, func() (any, error) { return d.emptyStep(after, upTo, step, actorID) })
			if work.Err() == nil { // otherwise the step may still be running
				sum.Removed, sum.Kept = sum.Removed+step.Removed, sum.Kept+step.Kept
			}
			next, _ := v.(int64)
			if err != nil || next == 0 {
				done <- answer{sum, err}
				return
			}
			after = next
		}
	}()
	select {
	case a := <-done:
		return a.res, a.err
	case <-ctx.Done():
		return EmptyResult{}, ctx.Err()
	}
}

// dropCache removes text and page images of a document that is gone for good.
func (d *Daemon) dropCache(fileID string) {
	var n int
	if err := d.ix.DB().QueryRow(`SELECT (SELECT COUNT(*) FROM files WHERE file_id = ?1 AND root IS NOT NULL) + (SELECT COUNT(*) FROM trash WHERE file_id = ?1)`,
		fileID).Scan(&n); err != nil || n > 0 || !fileIDRE.MatchString(fileID) {
		return // it has arrived again
	}
	err := errors.Join(os.RemoveAll(filepath.Join(d.stateDir, "cache", "text", fileID+".txt.gz")), os.RemoveAll(d.previewDir(fileID)))
	if err != nil {
		d.log.Warn("cache not removed", "file_id", fileID)
	}
}

// uploadsToDiscard are the uploaded originals of documents in the trash or purged (§22.4.7). The
// user's action is in the journal already, so the agent may act (I7, I16). None while stopped.
func (d *Daemon) uploadsToDiscard() []control.IngestDiscard {
	if !d.ingest.hello || d.gate() != "" || d.indexBroken {
		return nil
	}
	rows, err := d.ix.DB().Query(`SELECT done_path, file_id FROM upload_discard ORDER BY done_path LIMIT 100`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []control.IngestDiscard
	for rows.Next() {
		var i control.IngestDiscard
		if rows.Scan(&i.DonePath, &i.FileID) == nil {
			out = append(out, i)
		}
	}
	return out
}

// ingestDiscarded journals what the agent did with an original. Like ingest_result it is accepted
// while halted, because it has already happened.
func (d *Daemon) ingestDiscarded(a *control.IngestDiscardedArgs, peer control.Peer) error {
	if d.indexBroken {
		return control.Errorf(control.CodeHalted, "the index is not available")
	}
	var fileID string
	err := d.ix.DB().QueryRow(`SELECT file_id FROM upload_discard WHERE done_path = ?`, a.DonePath).Scan(&fileID)
	if errors.Is(err, sql.ErrNoRows) { // restored meanwhile: say what happened to the original all the same
		err = d.ix.DB().QueryRow(`SELECT file_id FROM events WHERE event = 'ingest_result' AND data->>'$.done_path' = ? ORDER BY seq DESC LIMIT 1`, a.DonePath).Scan(&fileID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return control.Errorf(control.CodeNotFound, "no such upload")
	}
	if err != nil {
		return fmt.Errorf("pipeline: %w", err)
	}
	_, err = d.appendIngest("ingest_discarded", fileID, peer, map[string]any{"done_path": a.DonePath, "status": a.Status})
	return err
}

// TrashItem runs Trash in the worker, for the interface: back says that the PC has the document.
func (d *Daemon) TrashItem(ctx context.Context, reviewID string, back bool, version int64, actorID string) error {
	op := executor.OpDelete
	if back {
		op = executor.OpReturn
	}
	_, err := d.submit(ctx, func() (any, error) { return nil, d.Trash(reviewID, op, version, actorID) })
	return err
}

// RestoreFile runs Restore in the worker, for the interface.
func (d *Daemon) RestoreFile(ctx context.Context, fileID string, version int64, actorID string) (UndoResult, error) {
	v, err := d.submit(ctx, func() (any, error) { return d.Restore(fileID, version, actorID) })
	res, _ := v.(UndoResult)
	return res, err
}
