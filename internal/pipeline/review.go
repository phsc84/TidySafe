package pipeline

import (
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/naming"
)

// Review actions, undo and correct (M2.3, §14.1, §11.1, §12.1). They run in the worker; the
// control socket (`resolve`, `undo`) and the interface call them. A move always happens before
// its review_resolved or undo record, so a failed move leaves the item unchanged.

// Review actions (§14.1).
const (
	ActionApprove = "approve"
	ActionFile    = "file"
	ActionUnfile  = "unfile"
	ActionReopen  = "reopen"
)

// ReasonUndone is the review reason of a file moved back by undo or Correct (§10.6).
const ReasonUndone = "undone"

// MaxBulkApprove is the limit of one bulk approve (§14.1).
const MaxBulkApprove = 50

// ResolveResult answers one resolution.
type ResolveResult struct {
	ReviewID string `json:"review_id"`
	Seq      int64  `json:"seq"`
	Target   string `json:"target,omitempty"` // archive path for approve/file
}

// reviewItem is a review_items row with its file.
type reviewItem struct {
	id, fileID, status, reason string
	relPath                    sql.NullString
	virtual                    bool
	version                    int64
	proposal                   *decide.Proposal
	fileStatus, fileRoot       string
	fileRel, originalName      string
}

func (d *Daemon) loadItem(id string) (*reviewItem, error) {
	var it reviewItem
	var prop sql.NullString
	var fRoot, fRel sql.NullString
	err := d.ix.DB().QueryRow(`SELECT r.id, r.file_id, r.status, r.reason, r.rel_path, r.virtual, r.version, r.proposal_json,
		f.status, f.root, f.rel_path, f.original_name
		FROM review_items r JOIN files f ON f.file_id = r.file_id WHERE r.id = ?`, id).
		Scan(&it.id, &it.fileID, &it.status, &it.reason, &it.relPath, &it.virtual, &it.version, &prop,
			&it.fileStatus, &fRoot, &fRel, &it.originalName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, control.Errorf(control.CodeNotFound, "unknown review item")
	}
	if err != nil {
		return nil, err
	}
	it.fileRoot, it.fileRel = fRoot.String, fRel.String
	if prop.Valid {
		var p decide.Proposal
		if json.Unmarshal([]byte(prop.String), &p) == nil {
			it.proposal = &p
		}
	}
	return &it, nil
}

// gateErr maps the move gate to the control errors (the UI answers 423).
func (d *Daemon) gateErr() error {
	switch d.gate() {
	case executor.ReasonHalted:
		return control.Errorf(control.CodeHalted, "daemon is halted")
	case executor.ReasonKillSwitch:
		return control.Errorf(control.CodeKillSwitch, "kill switch present")
	}
	return nil
}

// Resolve applies one review action (§14.1). values is used by `file` only.
func (d *Daemon) Resolve(reviewID, action string, values *ResolveValues, version int64, actorID string) (ResolveResult, error) {
	return d.resolve(reviewID, action, values, version, actorID, nil)
}

// ErrTargetChanged: the document would go to another place than the one the user saw (§18.6.3).
var ErrTargetChanged = control.Errorf(control.CodeConflict, "The target has changed. Check it again.")

// resolve is Resolve; wanted, if set, has to agree to the archive path before anything is written.
func (d *Daemon) resolve(reviewID, action string, values *ResolveValues, version int64, actorID string, wanted func(rel string) bool) (ResolveResult, error) {
	it, err := d.loadItem(reviewID)
	if err != nil {
		return ResolveResult{}, err
	}
	if it.version != version {
		return ResolveResult{}, control.Errorf(control.CodeConflict, "This item changed. Review again.")
	}
	if it.virtual {
		return ResolveResult{}, control.Errorf(control.CodeConflict, "dry run: virtual items are not resolvable")
	}
	switch action {
	case ActionUnfile, ActionReopen:
		from := "open"
		if action == ActionReopen {
			from = "unfiled"
		}
		if it.status != from {
			return ResolveResult{}, control.Errorf(control.CodeConflict, "the item is %s", it.status)
		}
		rec, err := d.appendAs(journal.Event{Event: "review_resolved", Actor: journal.ActorUser, ActorID: actorID, FileID: it.fileID,
			Data: map[string]any{"review_id": it.id, "action": action, "values": map[string]any{}, "corrected": false, "version": it.version + 1}})
		if err != nil {
			return ResolveResult{}, err
		}
		return ResolveResult{ReviewID: it.id, Seq: rec.Seq}, nil
	case ActionApprove, ActionFile:
	default:
		return ResolveResult{}, control.Errorf(control.CodeBadRequest, "unknown action")
	}
	if it.status != "open" {
		return ResolveResult{}, control.Errorf(control.CodeConflict, "the item is %s", it.status)
	}
	if err := d.gateErr(); err != nil {
		return ResolveResult{}, err
	}
	if d.cfg.Policy.Runtime.Mode == config.ModeDryRun {
		return ResolveResult{}, control.Errorf(control.CodeConflict, "dry run: nothing moves")
	}
	if it.fileStatus != "review" || it.fileRoot != executor.RootReview {
		return ResolveResult{}, control.Errorf(control.CodeConflict, "the file is not in review")
	}
	v := ResolveValues{}
	if action == ActionApprove {
		p := it.proposal
		if p == nil || p.Category == "" || p.Issuer == "" || p.Date == "" {
			return ResolveResult{}, FieldErrors{"proposal": "incomplete: correct and file instead"}
		}
		v = ResolveValues{Category: p.Category, Issuer: p.Issuer, Date: p.Date, Payment: p.Payment, Suffix: p.Suffix}
	} else if values != nil {
		v = *values
	}
	return d.fileFromReview(it, action, v, actorID, wanted)
}

// fileFromReview validates the values, moves review → archive (op resolve) and journals
// review_resolved with the learned scheme and issuer_text (§14.1, §11.1, §10.8).
func (d *Daemon) fileFromReview(it *reviewItem, action string, v ResolveValues, actorID string, wanted func(rel string) bool) (ResolveResult, error) {
	p := d.cfg.Policy
	own, err := OwnSchemes(d.ix.DB(), p, it.fileID)
	if err != nil {
		return ResolveResult{}, err
	}
	kept, known := schemeOf(p, v.Category, it.proposal, own) // stays learned
	v, date, errs := CheckValues(p, v, known, d.clk.Now())
	if len(errs) > 0 {
		return ResolveResult{}, errs
	}
	cat, name := p.Categories[v.Category], v.Name

	text := d.cachedText(it.fileID)
	ibans := extract.IBANs(text)
	dir, names, errs := TargetNames(p, v, date, it.proposal, own, text, extOf(it.fileRel))
	if len(errs) > 0 {
		return ResolveResult{}, errs
	}

	src := executor.Loc{Root: executor.RootReview, Path: it.fileRel}
	expect, err := d.checkedIdentity(src, it.fileID)
	if err != nil {
		return ResolveResult{}, err
	}
	req := executor.MoveRequest{Op: executor.OpResolve, FileID: it.fileID, Src: src, Expect: expect,
		DstDir: dir, Names: names, Mode: p.Runtime.Mode, Actor: journal.ActorUser, ActorID: actorID}
	if wanted != nil {
		req.Wanted = func(dst executor.Loc) bool { return wanted(dst.Path) }
	}
	res, err := d.move(req)
	if err != nil {
		return ResolveResult{}, err
	}
	if err := moveErr(res); err != nil {
		return ResolveResult{}, err
	}

	corrected := v.Dir != "" || v.Name != "" || it.proposal == nil ||
		it.proposal.Category != v.Category || it.proposal.Issuer != v.Issuer || it.proposal.Date != v.Date || it.proposal.Payment != v.Payment
	data := map[string]any{"review_id": it.id, "action": action,
		"values":    map[string]any{"category": v.Category, "issuer": v.Issuer, "date": v.Date, "dir": v.Dir, "name": v.Name},
		"corrected": corrected, "version": it.version + 1, "dir_pattern": kept.Dir, "name_pattern": kept.Name,
		"issuer_text": d.userIssuerText(v.Issuer, text, it.proposal)}
	if v.Payment != "" {
		data["values"].(map[string]any)["payment"] = v.Payment
	}
	if v.Suffix != "" { // only this document: never part of a learned scheme
		data["values"].(map[string]any)["suffix"] = v.Suffix
	}
	if action == ActionApprove && it.proposal != nil && it.proposal.IssuerText != "" {
		data["issuer_text"] = it.proposal.IssuerText // an approval enters nothing new (C31)
	}
	if v.LearnScheme && (v.Dir != "" || v.Name != "") {
		if v.Dir != "" {
			data["dir_pattern"] = naming.DirPattern(dir, folderDate(p, v.Category, text, date))
		}
		if v.Name != "" {
			data["name_pattern"] = naming.NamePattern(name, naming.SchemeParams{Date: date, Issuer: v.Issuer,
				Label: cat.Label, AccountLabel: accountLabel(ibans, p.Accounts), Payment: v.Payment})
		}
	}
	rec, err := d.appendAs(journal.Event{Event: "review_resolved", Actor: journal.ActorUser, ActorID: actorID, FileID: it.fileID, Data: data})
	if err != nil {
		return ResolveResult{}, err
	}
	return ResolveResult{ReviewID: it.id, Seq: rec.Seq, Target: res.Dst.Path}, nil
}

// moveErr maps an executor outcome of a user move to a control error (nil for ok).
func moveErr(res executor.MoveResult) error {
	switch res.Status {
	case executor.StatusOK:
		return nil
	case "":
		return control.Errorf(control.CodeHalted, "daemon is halted")
	case executor.StatusDeferred:
		switch res.Reason {
		case executor.ReasonHalted:
			return control.Errorf(control.CodeHalted, "daemon is halted")
		case executor.ReasonKillSwitch:
			return control.Errorf(control.CodeKillSwitch, "kill switch present")
		}
		return control.Errorf(control.CodeConflict, "cannot move now: %s", res.Reason)
	case executor.StatusRejected:
		if res.Reason == executor.ReasonNotWanted {
			return ErrTargetChanged
		}
	case executor.StatusDuplicate:
		return control.Errorf(control.CodeConflict, "an identical file is already at the target")
	case executor.StatusFailed:
		if res.Reason == executor.ReasonNameExhausted {
			return FieldErrors{"name": "all names up to _99 are taken in that folder"}
		}
	}
	return control.Errorf(control.CodeConflict, "the move failed (%s)", executor.ReasonActionFailed)
}

// checkedIdentity returns the identity of the file at loc after checking that it is a regular
// file with one link and the content fileID (§12.7: a file the user moved or changed is not
// moved by a user op; reconciliation updates the location later).
func (d *Daemon) checkedIdentity(loc executor.Loc, fileID string) (fsx.Identity, error) {
	root := map[string]string{executor.RootReview: d.cfg.Policy.Paths.Review, executor.RootArchive: d.cfg.Policy.Paths.ArchiveRoot,
		executor.RootTrash: trashDir(d.cfg.Policy)}[loc.Root]
	p, err := fsx.Join(root, loc.Path)
	if err != nil {
		return fsx.Identity{}, control.Errorf(control.CodeConflict, "the move failed (%s)", executor.ReasonActionFailed)
	}
	info, err := fsx.Lstat(p)
	if err != nil || !info.Regular() || info.Nlink != 1 {
		return fsx.Identity{}, control.Errorf(control.CodeConflict, "the file is no longer where the index has it (%s)", executor.ReasonActionFailed)
	}
	if sum, err := executor.FileSHA256(p); err != nil || sum != fileID {
		return fsx.Identity{}, control.Errorf(control.CodeConflict, "the file changed (%s)", executor.ReasonActionFailed)
	}
	return info.Identity, nil
}

// cachedAccountLabel is the own account a document names, from its cached text ("" if none).
func (d *Daemon) cachedAccountLabel(fileID string) string {
	return accountLabel(extract.IBANs(d.cachedText(fileID)), d.cfg.Policy.Accounts)
}

// cachedText reads the normalized text from the cache (§8.3); "" if there is none.
func (d *Daemon) cachedText(fileID string) string {
	f, err := os.Open(d.textFile(fileID))
	if err != nil {
		return ""
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(zr, extract.MaxTextBytes))
	return string(b)
}

// BulkResult answers bulk approve: the items done, in order, and the first error.
type BulkResult struct {
	Done   []ResolveResult `json:"done"`
	Failed string          `json:"failed,omitempty"` // review_id of the item that stopped it
	Error  string          `json:"error,omitempty"`
	Err    error           `json:"-"` // the same for the UI
}

// BulkApprove approves up to 50 items one by one, each logged individually; it stops at the
// first error (§14.1).
func (d *Daemon) BulkApprove(ids []string, versions []int64, actorID string) (BulkResult, error) {
	if len(ids) == 0 || len(ids) > MaxBulkApprove || len(ids) != len(versions) {
		return BulkResult{}, control.Errorf(control.CodeBadRequest, "1–%d ids with one version each", MaxBulkApprove)
	}
	var out BulkResult
	for i, id := range ids {
		r, err := d.Resolve(id, ActionApprove, nil, versions[i], actorID)
		if err != nil {
			out.Failed, out.Error, out.Err = id, err.Error(), err
			return out, nil
		}
		out.Done = append(out.Done, r)
	}
	return out, nil
}

// UndoResult answers undo and Correct.
type UndoResult struct {
	ReviewID string `json:"review_id"`
	Seq      int64  `json:"seq"`
}

// Undo moves an archived file back to review (op undo, §12.1) and opens a review item with its
// current values pre-filled (§14.1 Correct). target is a seq of one of the file's events or a
// file_id; via is "cli" or "ui".
func (d *Daemon) Undo(target, via, actorID string) (UndoResult, error) {
	fileID := target
	var targetSeq int64
	if seq, err := strconv.ParseInt(target, 10, 64); err == nil && len(target) < 17 {
		var fid sql.NullString
		err := d.ix.DB().QueryRow(`SELECT file_id FROM events WHERE seq = ?`, seq).Scan(&fid)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !fid.Valid) {
			return UndoResult{}, control.Errorf(control.CodeNotFound, "no file event with that seq")
		}
		if err != nil {
			return UndoResult{}, err
		}
		fileID, targetSeq = fid.String, seq
	}
	var status, method, cat, issuer, issuerText, docDate, root, rel, original, dirPattern, namePattern, payment sql.NullString
	var archivedSeq sql.NullInt64
	err := d.ix.DB().QueryRow(`SELECT status, method, category, issuer, issuer_text, doc_date, root, rel_path, original_name, archived_seq,
		dir_pattern, name_pattern, payment FROM files WHERE file_id = ?`, fileID).Scan(&status, &method, &cat, &issuer, &issuerText, &docDate, &root, &rel, &original, &archivedSeq,
		&dirPattern, &namePattern, &payment)
	if errors.Is(err, sql.ErrNoRows) {
		return UndoResult{}, control.Errorf(control.CodeNotFound, "unknown file")
	}
	if err != nil {
		return UndoResult{}, err
	}
	if status.String != "archived" || root.String != executor.RootArchive {
		return UndoResult{}, control.Errorf(control.CodeConflict, "the file is %s, not archived", status.String)
	}
	if targetSeq == 0 {
		targetSeq = archivedSeq.Int64
	}
	if err := d.gateErr(); err != nil {
		return UndoResult{}, err
	}
	if d.cfg.Policy.Runtime.Mode == config.ModeDryRun {
		return UndoResult{}, control.Errorf(control.CodeConflict, "dry run: nothing moves")
	}
	src := executor.Loc{Root: executor.RootArchive, Path: rel.String}
	expect, err := d.checkedIdentity(src, fileID)
	if err != nil {
		return UndoResult{}, err
	}
	res, err := d.move(executor.MoveRequest{Op: executor.OpUndo, FileID: fileID, Src: src, Expect: expect,
		Names: []string{naming.ReviewName(fileID, original.String, extOf(rel.String))}, Mode: d.cfg.Policy.Runtime.Mode,
		Actor: journal.ActorUser, ActorID: actorID})
	if err != nil {
		return UndoResult{}, err
	}
	if err := moveErr(res); err != nil {
		return UndoResult{}, err
	}
	reviewID, err := d.nextReviewID()
	if err != nil {
		return UndoResult{}, err
	}
	rec, err := d.appendAs(journal.Event{Event: "undo", Actor: journal.ActorUser, ActorID: actorID, FileID: fileID,
		Data: map[string]any{"target_seq": targetSeq, "review_id": reviewID, "via": via}})
	if err != nil {
		return UndoResult{}, err
	}
	prop := &decide.Proposal{Method: method.String, Category: cat.String, Issuer: issuer.String, Date: docDate.String, IssuerText: issuerText.String,
		DirPattern: dirPattern.String, NamePattern: namePattern.String, Payment: payment.String,
		Suffix: d.noteOf(fileID, cat.String, baseName(rel.String))}
	if _, err := d.appendEvent("review_created", fileID, map[string]any{"review_id": reviewID, "reason": ReasonUndone,
		"fields": []string{}, "proposal": prop, "virtual": false}); err != nil {
		return UndoResult{}, err
	}
	return UndoResult{ReviewID: reviewID, Seq: rec.Seq}, nil
}

// noteOf is the free suffix in the name of a filed document, so that undo and Correct keep it:
// from the name of an invoice, else from its last resolution (C48).
func (d *Daemon) noteOf(fileID, category, base string) string {
	if d.cfg.Policy.HasPayment(category) {
		if paid, ok := naming.ParsePaid(base, d.cfg.Policy.Payments); ok {
			return paid.Note
		}
	}
	return one[string](d, `SELECT data->>'$.values.suffix' FROM events WHERE file_id = ? AND event = 'review_resolved' ORDER BY seq DESC LIMIT 1`, fileID)
}

// nextReviewID continues after the highest review ID in the index (M1.10).
func (d *Daemon) nextReviewID() (string, error) {
	var max sql.NullString
	if err := d.ix.DB().QueryRow(`SELECT MAX(id) FROM review_items`).Scan(&max); err != nil {
		return "", err
	}
	n := 0
	if max.Valid {
		n, _ = strconv.Atoi(strings.TrimPrefix(max.String, "rv-"))
	}
	return fmt.Sprintf("rv-%06d", n+1), nil
}
