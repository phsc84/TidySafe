package pipeline

import (
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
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
	found, err := d.find(`SELECT r.id, r.file_id, r.status, r.reason, r.rel_path, r.virtual, r.version, r.proposal_json,
		f.status, f.root, f.rel_path, f.original_name
		FROM review_items r JOIN files f ON f.file_id = r.file_id WHERE r.id = ?`, []any{id},
		&it.id, &it.fileID, &it.status, &it.reason, &it.relPath, &it.virtual, &it.version, &prop,
		&it.fileStatus, &fRoot, &fRel, &it.originalName)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, control.Errorf(control.CodeNotFound, "unknown review item")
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

// ErrTargetChanged says that the document would go to another place than the one the user saw (§18.6.3).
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
		rec, err := d.appendAs(journal.Event{Actor: journal.ActorUser, ActorID: actorID, FileID: it.fileID,
			Data: event.ReviewResolved{ReviewID: it.id, Action: action, Version: it.version + 1}})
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
	own, err := OwnSchemes(d.ix.DB(), p, it.fileID, it.proposal, d.cachedText)
	if err != nil {
		return ResolveResult{}, err
	}
	kept, known := schemeOf(p, v.Category, it.proposal, own) // stays learned
	text := d.cachedText(it.fileID)
	v, date, errs := CheckValues(p, v, known, text, d.clk.Now())
	if len(errs) > 0 {
		return ResolveResult{}, errs
	}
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

	data := event.ReviewResolved{ReviewID: it.id, Action: action, Corrected: corrected(it.proposal, v), Version: it.version + 1,
		Values: event.Values{Filed: &event.Filed{Category: v.Category, Issuer: v.Issuer, Date: v.Date, Dir: v.Dir, Name: v.Name, Payment: v.Payment, Suffix: v.Suffix}},
		Kept:   d.keptOf(it, action, v, date, kept, dir, text)}
	rec, err := d.appendAs(journal.Event{Actor: journal.ActorUser, ActorID: actorID, FileID: it.fileID, Data: data})
	if err != nil {
		return ResolveResult{}, err
	}
	return ResolveResult{ReviewID: it.id, Seq: rec.Seq, Target: res.Dst.Path}, nil
}

// corrected reports whether the user filed other values than those proposed.
func corrected(pr *decide.Proposal, v ResolveValues) bool {
	return v.Dir != "" || v.Name != "" || pr == nil ||
		pr.Category != v.Category || pr.Issuer != v.Issuer || pr.Date != v.Date || pr.Payment != v.Payment
}

// keptOf is what TidySafe learns from a document the user filed into dir: scheme, the one it had,
// or what the user entered instead. The suffix belongs to this document only and is never part of
// a learned scheme.
func (d *Daemon) keptOf(it *reviewItem, action string, v ResolveValues, date dates.Date, scheme Scheme, dir, text string) *event.Kept {
	p := d.cfg.Policy
	kept := &event.Kept{DirPattern: scheme.Dir, NamePattern: scheme.Name, IssuerText: d.userIssuerText(v.Issuer, text, it.proposal)}
	if action == ActionApprove && it.proposal != nil && it.proposal.IssuerText != "" {
		kept.IssuerText = it.proposal.IssuerText // an approval enters nothing new (C31)
	}
	if v.LearnScheme && v.Dir != "" {
		kept.DirPattern = naming.DirPattern(dir, folderDate(p, v.Category, text, date))
	}
	if v.LearnScheme && v.Name != "" {
		kept.NamePattern = naming.FreeDate(naming.NamePattern(v.Name, naming.SchemeParams{Date: date, Issuer: v.Issuer,
			Label: p.Categories[v.Category].Label, AccountLabel: accountLabel(text, p.Accounts), Payment: v.Payment}))
	}
	return kept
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
	return accountLabel(d.cachedText(fileID), d.cfg.Policy.Accounts)
}

// cachedText reads the normalized text from the cache (§8.3); "" if there is none that can be read.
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
	b, err := io.ReadAll(io.LimitReader(zr, extract.MaxTextBytes))
	if err != nil { // damaged: a part of a text would look like all of it (C220)
		return ""
	}
	return string(b)
}

// BulkResult answers bulk approve: the items done, in order, and the first error.
type BulkResult struct {
	Done   []ResolveResult `json:"done"`
	Failed string          `json:"failed,omitempty"` // review_id of the item that stopped it
	Error  string          `json:"error,omitempty"`
	Err    error           `json:"-"` // the same for the UI
}

// BulkItem is an item to approve as the user saw it: its version, and the place (Wanted as for FileItem).
type BulkItem struct {
	ID      string
	Version int64
	Wanted  func(rel string) bool
}

// BulkApprove approves up to 50 items one by one, each logged individually; it stops at the
// first error, also if a document would go to another place than the user saw (§14.1, C221).
func (d *Daemon) BulkApprove(items []BulkItem, actorID string) (BulkResult, error) {
	if len(items) == 0 || len(items) > MaxBulkApprove {
		return BulkResult{}, control.Errorf(control.CodeBadRequest, "1–%d items", MaxBulkApprove)
	}
	var out BulkResult
	for _, it := range items {
		r, err := d.resolve(it.ID, ActionApprove, nil, it.Version, actorID, it.Wanted)
		if err != nil {
			out.Failed, out.Error, out.Err = it.ID, err.Error(), err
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
		if _, err := d.find(`SELECT file_id FROM events WHERE seq = ?`, []any{seq}, &fid); err != nil {
			return UndoResult{}, err
		}
		if !fid.Valid {
			return UndoResult{}, control.Errorf(control.CodeNotFound, "no file event with that seq")
		}
		fileID, targetSeq = fid.String, seq
	}
	var status, root, rel, original sql.NullString
	var archivedSeq sql.NullInt64
	found, err := d.find(`SELECT status, root, rel_path, original_name, archived_seq FROM files WHERE file_id = ?`, []any{fileID},
		&status, &root, &rel, &original, &archivedSeq)
	if err != nil {
		return UndoResult{}, err
	}
	if !found {
		return UndoResult{}, control.Errorf(control.CodeNotFound, "unknown file")
	}
	prop, err := d.currentValues(fileID, baseName(rel.String))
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
		Names: numbered(naming.ReviewName(fileID, original.String, extOf(rel.String))), Mode: d.cfg.Policy.Runtime.Mode,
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
	rec, err := d.appendAs(journal.Event{Actor: journal.ActorUser, ActorID: actorID, FileID: fileID,
		Data: event.Undo{TargetSeq: targetSeq, ReviewID: reviewID, Via: via}})
	if err != nil {
		return UndoResult{}, err
	}
	if _, err := d.appendEvent(fileID, event.ReviewCreated{ReviewID: reviewID, Reason: ReasonUndone,
		Fields: []string{}, Proposal: event.Raw(prop)}); err != nil {
		return UndoResult{}, err
	}
	return UndoResult{ReviewID: reviewID, Seq: rec.Seq}, nil
}

// currentValues are what the index knows about a document, as the proposal of its next review item. base is
// its name in the archive.
func (d *Daemon) currentValues(fileID, base string) (*decide.Proposal, error) {
	var method, cat, issuer, issuerText, docDate, dirPattern, namePattern, payment sql.NullString
	if _, err := d.find(`SELECT method, category, issuer, issuer_text, doc_date, dir_pattern, name_pattern, payment FROM files WHERE file_id = ?`, []any{fileID},
		&method, &cat, &issuer, &issuerText, &docDate, &dirPattern, &namePattern, &payment); err != nil {
		return nil, err
	}
	return &decide.Proposal{Method: method.String, Category: cat.String, Issuer: issuer.String, Date: docDate.String, IssuerText: issuerText.String,
		DirPattern: dirPattern.String, NamePattern: namePattern.String, Payment: payment.String, Suffix: d.noteOf(fileID, cat.String, base)}, nil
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
	var last sql.NullString
	if _, err := d.find(`SELECT MAX(id) FROM review_items`, nil, &last); err != nil {
		return "", err
	}
	n := 0
	if last.Valid {
		var err error
		if n, err = strconv.Atoi(strings.TrimPrefix(last.String, "rv-")); err != nil {
			return "", fmt.Errorf("pipeline: review id: %w", err)
		}
	}
	return fmt.Sprintf("rv-%06d", n+1), nil
}
