package pipeline

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/scan"
)

// What happens after the decision (§10.6, §12): journal it, then move the document or open a review item.

func (d *Daemon) moveMode(forceDryRun bool) string {
	if forceDryRun {
		return config.ModeDryRun
	}
	return d.cfg.Policy.Runtime.Mode
}

func (d *Daemon) logDecision(fileID string, dec decide.Decision, f extract.Facts, mode string) error {
	data := event.Decision{Decision: dec.Kind, Reason: dec.Reason, Detail: dec.Detail, Fields: nonNil(dec.Fields), Mode: mode}
	if p := dec.Proposal; p != nil {
		data.Date, data.DateSource, data.IssuerText, data.Payment = p.Date, p.DateSource, p.IssuerText, p.Payment
		data.Account = strings.TrimPrefix(accountLabel(f.Text, d.cfg.Policy.Accounts), "_")
	}
	_, err := d.runEvent(fileID, data)
	return err
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// accountLabel is the label of the own account a document belongs to; "" if there is none.
func accountLabel(text string, accounts map[string]string) string {
	return accounts[extract.OwnIBAN(text, accounts)]
}

// execute hands the decision to the executor (§12.1, §13): file → archive, review → review/,
// duplicate → duplicates/, and returns the outcome kind. Review decisions get a review item
// (virtual in dry run, §14.1). Executor outcomes (§10.6): a deferred move waits (file_deferred
// once); a changed source is seen again at the next scan; name_exhausted and action_failed
// send the file to review with the proposal; an identical file already at the target sends it
// to duplicates (§11).
func (d *Daemon) execute(e scan.Entry, fileID string, ftype extract.FileType, dec decide.Decision, f extract.Facts, mode string) (string, error) {
	req, err := d.moveRequest(e, fileID, ftype, dec, f, mode)
	if err != nil || req.Op == "" {
		return dec.Kind, err
	}
	res, err := d.move(req)
	if err != nil {
		return "", err
	}
	switch res.Status {
	case executor.StatusOK, executor.StatusDryRun:
		if dec.Kind == decide.Review {
			return dec.Kind, d.reviewCreated(fileID, dec, res.Status == executor.StatusDryRun)
		}
		return dec.Kind, nil
	case executor.StatusDeferred:
		return d.deferOnce(e.Name, res.Reason), nil
	case executor.StatusRejected:
		if res.Reason == executor.ReasonContentChanged {
			return "", nil // the file changed after the scan: decided again with its new identity
		}
	case "": // halted by a verification failure
		return "", nil
	}
	if req.Op != executor.OpFile {
		return "", fmt.Errorf("pipeline: %s: %s %s", req.Op, res.Status, res.Reason) // per-file error (§12.6)
	}
	// The archive move did not happen: duplicates or review, with their own intent and result.
	if res.Status == executor.StatusDuplicate {
		return d.execute(e, fileID, ftype, decide.Decision{Kind: decide.Duplicate, Reason: decide.ReasonDuplicateArchive}, f, mode)
	}
	reason := res.Reason
	if reason == "" {
		reason = executor.ReasonActionFailed
	}
	return d.execute(e, fileID, ftype, decide.Decision{Kind: decide.Review, Reason: reason, Proposal: dec.Proposal}, f, mode)
}

// moveRequest builds the executor request for a decision; Op is "" when nothing moves.
func (d *Daemon) moveRequest(e scan.Entry, fileID string, ftype extract.FileType, dec decide.Decision, f extract.Facts, mode string) (executor.MoveRequest, error) {
	p := d.cfg.Policy
	req := executor.MoveRequest{FileID: fileID, Src: executor.Loc{Root: executor.RootInbox, Path: e.Name}, Expect: e.Info.Identity, Mode: mode}
	ext := string(ftype.Ext())
	if ftype == "" {
		ext = strings.TrimPrefix(strings.ToLower(filepath.Ext(e.Name)), ".")
	}
	switch dec.Kind {
	case decide.File:
		pr := dec.Proposal
		date, _ := dates.Parse(pr.Date)
		params := withScheme(p, naming.Params{Category: pr.Category, Issuer: pr.Issuer, Date: date, Year: folderYear(p, pr.Category, f.Text, date), Account: accountLabel(f.Text, p.Accounts), Payment: pr.Payment, Note: pr.Suffix, Ext: ext},
			pr.DirPattern, pr.NamePattern)
		names, err := executor.Names(func(suffix string) (string, error) {
			q := params
			q.Suffix = suffix
			_, n, err := naming.Target(q)
			return n, err
		})
		if err != nil {
			return req, err
		}
		dir, _, _ := naming.Target(params)
		req.Op, req.DstDir, req.Names = executor.OpFile, dir, names
	case decide.Review:
		req.Op, req.Names = executor.OpToReview, numbered(naming.ReviewName(fileID, e.Name, ext))
	case decide.Duplicate:
		req.Op, req.Names = executor.OpToDuplicates, numbered(naming.ReviewName(fileID, e.Name, ext)) // a third copy, too (C171)
	}
	return req, nil
}

// reviewCreated journals a review item (§14.1): IDs rv- + 6 digits, virtual in dry run.
func (d *Daemon) reviewCreated(fileID string, dec decide.Decision, virtual bool) error {
	reviewID, err := d.nextReviewID()
	if err != nil {
		return err
	}
	_, err = d.runEvent(fileID, event.ReviewCreated{ReviewID: reviewID, Reason: dec.Reason, Fields: nonNil(dec.Fields),
		Proposal: event.Raw(dec.Proposal), Virtual: virtual})
	return err
}
