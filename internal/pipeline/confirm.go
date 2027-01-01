package pipeline

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/naming"
)

// Correct and Confirm on an archived file (M2.9, §14.1, §12.7, §18.6.5). The version of a file is
// the seq of its last event (files.last_seq).

// ConfirmValues are the values of *Confirm*.
type ConfirmValues struct {
	Category    string
	Issuer      string
	Date        string
	LearnScheme bool
}

// ConfirmResult answers *Confirm*.
type ConfirmResult struct {
	Seq int64
	// Recognizable: later documents of the sender can be matched with this one, by its IBAN or by
	// the issuer in its text (§10.8).
	Recognizable bool
	// NoDate: the learned name scheme has no date, so later names differ only by _2, _3 … (§11.1).
	NoDate bool
}

// fileVersion refuses a command for a file that changed since the page was shown.
func (d *Daemon) fileVersion(fileID string, version int64) error {
	var last int64
	found, err := d.find(`SELECT last_seq FROM files WHERE file_id = ?`, []any{fileID}, &last)
	switch {
	case err != nil:
		return err
	case !found:
		return control.Errorf(control.CodeNotFound, "unknown file")
	case last != version:
		return control.Errorf(control.CodeConflict, "This file changed. Look at it again.")
	}
	return nil
}

// Confirm makes an archived file that is only tracked a reference, with values the user entered
// (§12.7). It reads the archive and changes nothing there (I1).
func (d *Daemon) Confirm(fileID string, version int64, v ConfirmValues, actorID string) (ConfirmResult, error) {
	var res ConfirmResult
	if err := d.fileVersion(fileID, version); err != nil {
		return res, err
	}
	var status, root, rel, method string
	if _, err := d.find(`SELECT status, COALESCE(root, ''), COALESCE(rel_path, ''), COALESCE(method, '') FROM files WHERE file_id = ?`,
		[]any{fileID}, &status, &root, &rel, &method); err != nil {
		return res, err
	}
	if status != "archived" || root != executor.RootArchive {
		return res, control.Errorf(control.CodeConflict, "the file is not in the archive")
	}
	if method != "" {
		return res, control.Errorf(control.CodeConflict, "TidySafe already knows what this document is; use Correct to change it")
	}
	if err := d.importGate(); err != nil {
		return res, err
	}
	p := d.cfg.Policy
	date, errs := checkConfirm(p, v, d.cachedText(fileID), d.clk.Now())
	if len(errs) > 0 {
		return res, errs
	}

	text, err := d.readTracked(fileID, rel)
	if err != nil {
		return res, err
	}
	issuerText := d.userIssuerText(v.Issuer, text, nil)
	if issuerText == "" {
		if label, err := naming.Sanitize(v.Issuer); err == nil {
			issuerText = d.importedIssuerText(label, text)
		}
	}
	kept, err := d.confirmedScheme(fileID, rel, text, v, date)
	if err != nil {
		return res, err
	}
	payment := ""
	if p.HasPayment(v.Category) {
		if paid, ok := naming.ParsePaid(baseName(rel), p.Payments); ok {
			payment = paid.Payment
		}
	}
	found := d.classification(path.Base(rel), MethodImported, v.Category, v.Issuer)
	found.DirPattern, found.NamePattern, found.Payment = new(kept.Dir), new(kept.Name), new(payment)
	found.Imported = &event.Imported{Date: date.String(), IssuerText: issuerText}
	rec, err := d.appendAs(journal.Event{Actor: journal.ActorUser, ActorID: actorID, FileID: fileID, Data: found})
	if err := d.recorded(err); err != nil {
		return res, err
	}
	keys, err := d.storedKeys(fileID)
	if err != nil {
		return res, err
	}
	return ConfirmResult{Seq: rec.Seq, Recognizable: issuerText != "" || strings.Contains(keys, `iban"`),
		NoDate: v.LearnScheme && kept.Name != "" && !strings.Contains(kept.Name, "{date}") && !strings.Contains(kept.Name, "{year}")}, nil
}

// checkConfirm checks the values of the form.
func checkConfirm(p *config.Policy, v ConfirmValues, text string, now time.Time) (dates.Date, FieldErrors) {
	errs := FieldErrors{}
	if _, ok := p.Categories[v.Category]; !ok {
		errs["category"] = "unknown category"
	}
	checkIssuer(v.Issuer, errs)
	date, err := dates.Parse(v.Date)
	if err != nil {
		errs["date"] = "use YYYY-MM-DD, or YYYY-MM without a day"
	} else if afterWindow(p, date, now) && !isStart(text, date, dates.Window{Today: dates.FromTime(now.In(p.Location))}) {
		errs["date"] = "is in the future" // it would stay the sender's latest reference (§10.8)
	}
	return date, errs
}

// afterWindow: a date later than the end of the date window is a slip of the pen. It would make the document
// the sender's latest reference for good (§10.8).
func afterWindow(p *config.Policy, d dates.Date, now time.Time) bool {
	return d.String() > dates.FromTime(now.In(p.Location).AddDate(0, 0, p.Extraction.DateWindow.FutureDays)).String()
}

// confirmedScheme is the folder and name scheme the confirmed file stands for: learned from where
// it is, if the user wants that, else the one in use.
func (d *Daemon) confirmedScheme(fileID, rel, text string, v ConfirmValues, date dates.Date) (Scheme, error) {
	p := d.cfg.Policy
	switch {
	case v.LearnScheme:
		return Scheme{Dir: d.dirScheme(path.Dir(rel), v.Category, folderDate(p, v.Category, text, date)),
			Name: naming.FreeDate(d.nameScheme(baseName(rel), v.Category, v.Issuer, date, accountLabel(text, p.Accounts)))}, nil
	case p.Categories[v.Category].SeparateBy != "":
		return d.ownScheme(v.Category, fileID, ""), nil // not that of the sender's other accounts (C42)
	}
	dir, name, err := d.currentScheme(v.Category, v.Issuer)
	return Scheme{Dir: dir, Name: name}, err
}

// readTracked extracts an archived file after checking that it is still the one in the index,
// and returns its text. The extraction is journaled.
func (d *Daemon) readTracked(fileID, rel string) (string, error) {
	if _, err := d.checkedIdentity(executor.Loc{Root: executor.RootArchive, Path: rel}, fileID); err != nil {
		return "", err
	}
	unreadable := control.Errorf(control.CodeConflict, "the file cannot be read as a document, so nothing could be recognized with it")
	abs, err := fsx.Join(d.cfg.Policy.Paths.ArchiveRoot, rel)
	if err != nil {
		return "", err
	}
	info, err := fsx.Lstat(abs)
	if err != nil {
		return "", control.Errorf(control.CodeConflict, "the file is no longer where the index has it")
	}
	if !d.sizeOK(archiveFile{info: info}) {
		return "", unreadable
	}
	work, done, err := d.indexWork()
	if err != nil {
		return "", err
	}
	defer done()
	id, ftype, err := copyAndHash(abs, info, work, true)
	if err != nil || id != fileID {
		return "", control.Errorf(control.CodeConflict, "the file changed; try again in a moment")
	}
	if ftype == "" || !extract.ExtensionMatches(rel, ftype) || !typeAllowed(d.cfg.Policy, ftype) {
		return "", unreadable
	}
	text, err := d.extractArchived(context.Background(), work, fileID, ftype)
	if d.halted != nil { // the journal or the index failed (I7)
		return "", d.gateErr()
	}
	if err != nil {
		d.log.Warn("archive file not confirmed", "error", errorCode(err))
		return "", unreadable
	}
	return text, nil
}

// currentScheme is the scheme of the latest reference with this category and issuer, in any spelling: without it, the
// confirmed document would say that the sender's documents belong in the folder of the category (C257).
func (d *Daemon) currentScheme(category, issuer string) (dirPattern, namePattern string, err error) {
	refs, err := d.queryRefs(`FROM files f WHERE f.category = ? AND `+refWhere+
		` ORDER BY COALESCE(f.doc_date, '') DESC, f.archived_seq DESC`, category)
	if refs = ofIssuer(refs, issuerKey(issuer)); err != nil || len(refs) == 0 {
		return "", "", err
	}
	return refs[0].dirPattern, refs[0].namePattern, nil
}

// ConfirmFile runs Confirm in the worker, for the interface.
func (d *Daemon) ConfirmFile(ctx context.Context, fileID string, version int64, v ConfirmValues, actorID string) (ConfirmResult, error) {
	r, err := d.submit(ctx, func() (any, error) { return d.Confirm(fileID, version, v, actorID) })
	res, _ := r.(ConfirmResult)
	return res, err
}

// CorrectFile moves an archived file back to review (§14.1 Correct), for the interface.
func (d *Daemon) CorrectFile(ctx context.Context, fileID string, version int64, actorID string) (UndoResult, error) {
	r, err := d.submitChange(ctx, func() (any, error) {
		if err := d.fileVersion(fileID, version); err != nil {
			return nil, err
		}
		return d.Undo(fileID, "ui", actorID)
	})
	res, _ := r.(UndoResult)
	return res, err
}
