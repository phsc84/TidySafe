package pipeline

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
)

// Documents for the interface (§18.3.3): the original and its page images. Both are only read; page
// images are written to state/cache/preview (§6.3).

// ErrNoDocument says that there is no such file, no such page, or that the file cannot be shown.
var ErrNoDocument = errors.New("pipeline: document not available")

var fileIDRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Text returns the cached text of a document, "" if there is none. Any goroutine may call it.
func (d *Daemon) Text(fileID string) string {
	if !fileIDRE.MatchString(fileID) {
		return ""
	}
	return d.cachedText(fileID)
}

// OpenDocument opens the file at its place in the index, after checking that it is a regular
// file with one link and the content fileID, and returns it with its name. Any goroutine may
// call it.
func (d *Daemon) OpenDocument(fileID string) (*os.File, string, error) {
	if !fileIDRE.MatchString(fileID) {
		return nil, "", ErrNoDocument
	}
	var root, rel, original string
	err := d.Read(func(db *sql.DB) error {
		return db.QueryRow(`SELECT COALESCE(root, ''), COALESCE(rel_path, ''), original_name FROM files WHERE file_id = ?`, fileID).Scan(&root, &rel, &original)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNoDocument
	}
	if err != nil {
		return nil, "", err
	}
	p := d.View().Policy.Paths
	base := map[string]string{executor.RootInbox: p.Inbox, executor.RootReview: p.Review, executor.RootDuplicates: p.Duplicates, executor.RootArchive: p.ArchiveRoot,
		executor.RootTrash: filepath.Join(p.Review, executor.TrashDir)}[root]
	if base == "" {
		return nil, "", ErrNoDocument
	}
	full, err := fsx.Join(base, rel)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrNoDocument, err)
	}
	if dir := path.Dir(rel); dir != "." {
		if err := fsx.CheckDirChain(base, dir); err != nil { // no symlinked folder (I3)
			return nil, "", fmt.Errorf("%w: %v", ErrNoDocument, err)
		}
	}
	if info, err := fsx.Lstat(full); err != nil || !info.Regular() || info.Nlink != 1 {
		return nil, "", ErrNoDocument // moved or replaced by the user (§12.7)
	}
	f, err := openNoFollow(full)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrNoDocument, err)
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil || hex.EncodeToString(h.Sum(nil)) != fileID {
		f.Close()
		return nil, "", ErrNoDocument
	}
	name := original
	if root == executor.RootArchive {
		name = path.Base(rel)
	}
	return f, name, nil
}

// Preview returns page n (1–5) of a document as PNG. The pages are rendered once by the worker,
// which runs all tools (§5.2: one at a time), and cached. Any goroutine may call it.
func (d *Daemon) Preview(ctx context.Context, fileID string, n int) ([]byte, error) {
	if !fileIDRE.MatchString(fileID) || n < 1 || n > extract.MaxPreviewPages {
		return nil, ErrNoDocument
	}
	page := filepath.Join(d.previewDir(fileID), strconv.Itoa(n)+".png")
	if b, err := os.ReadFile(page); err == nil {
		return b, nil
	}
	if _, err := d.submitTo(ctx, d.quick, func() (any, error) { return nil, d.renderPreview(fileID) }); err != nil { // it moves nothing
		return nil, err
	}
	b, err := os.ReadFile(page)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoDocument // fewer pages
	}
	return b, err
}

func (d *Daemon) previewDir(fileID string) string {
	return filepath.Join(d.stateDir, "cache", "preview", fileID)
}

// renderPreview fills the preview directory of a file. A document the tools cannot render is
// remembered until the next start, so that reloading a page does not block the worker again.
func (d *Daemon) renderPreview(fileID string) error {
	dst := d.previewDir(fileID)
	if _, err := os.Stat(dst); err == nil {
		return nil // rendered for another page meanwhile
	}
	if d.run.noPreview[fileID] {
		return ErrNoDocument
	}
	work, src, ftype, err := d.workingCopy(fileID)
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	pages, err := d.run.extractor.Preview(context.Background(), work, src, ftype)
	if err != nil {
		d.log.Warn("no preview", "file_id", fileID, "error", err.Error())
		d.run.noPreview[fileID] = true
		return ErrNoDocument
	}
	out := filepath.Join(work, "out")
	if err := os.Mkdir(out, 0o700); err != nil {
		return err
	}
	for i, p := range pages {
		if err := os.Rename(filepath.Join(work, p), filepath.Join(out, strconv.Itoa(i+1)+".png")); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.Rename(out, dst) // complete or not at all
}

// workingCopy copies a document, checked by its hash, into a folder of its own below state/tmp. The caller removes
// the folder.
func (d *Daemon) workingCopy(fileID string) (work, src string, ftype extract.FileType, err error) {
	f, _, err := d.OpenDocument(fileID)
	if err != nil {
		return "", "", "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", "", "", err
	}
	head := make([]byte, 16)
	k, _ := f.ReadAt(head, 0)
	ftype = extract.DetectType(head[:k])
	if ftype == "" || fi.Size() > int64(d.cfg.Policy.Runtime.MaxFileSizeMB)<<20 {
		return "", "", "", ErrNoDocument
	}
	work, err = os.MkdirTemp(filepath.Join(d.stateDir, "tmp"), "preview-")
	if err != nil {
		return "", "", "", err
	}
	src = "src." + ftype.Ext()
	w, err := os.OpenFile(filepath.Join(work, src), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, err = io.Copy(w, f)
		if cerr := w.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		os.RemoveAll(work)
		return "", "", "", err
	}
	return work, src, ftype, nil
}

// ResolveItem runs Resolve in the worker, for the interface.
func (d *Daemon) ResolveItem(ctx context.Context, reviewID, action string, values *ResolveValues, version int64, actorID string) (ResolveResult, error) {
	v, err := d.submitChange(ctx, func() (any, error) { return d.Resolve(reviewID, action, values, version, actorID) })
	res, _ := v.(ResolveResult)
	return res, err
}

// FileItem is ResolveItem for the window: the document goes to the place the user saw, or nowhere
// (ErrTargetChanged). wanted gets the archive path right before the move is journaled.
func (d *Daemon) FileItem(ctx context.Context, reviewID, action string, values *ResolveValues, version int64, actorID string, wanted func(rel string) bool) (ResolveResult, error) {
	v, err := d.submitChange(ctx, func() (any, error) { return d.resolve(reviewID, action, values, version, actorID, wanted) })
	res, _ := v.(ResolveResult)
	return res, err
}

// BulkApproveItems runs BulkApprove in the worker, for the interface.
func (d *Daemon) BulkApproveItems(ctx context.Context, items []BulkItem, actorID string) (BulkResult, error) {
	v, err := d.submitChange(ctx, func() (any, error) { return d.BulkApprove(items, actorID) })
	res, _ := v.(BulkResult)
	return res, err
}
