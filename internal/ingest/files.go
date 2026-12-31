package ingest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/fsx/mutate"
)

const (
	maxNameBytes = 255  // APFS
	maxSuffix    = 99   // " (2)" … " (99)" in _ingested
	pdfTail      = 1024 // %%EOF is searched in the last bytes (§8.2)
)

var tempRE = regexp.MustCompile(`^` + regexp.QuoteMeta(fsx.IngestTempPrefix) + `[0-9A-Z]{26}` + regexp.QuoteMeta(fsx.IngestTempSuffix) + `$`)

// extTypes maps extensions to file_types, as in §9.3.
var extTypes = map[string]string{
	"pdf": "pdf", "jpg": "jpeg", "jpeg": "jpeg", "png": "png", "tif": "tiff", "tiff": "tiff", "heic": "heic",
}

var errChanged = errors.New("ingest: the upload changed")

// scan goes through the upload folder once (§22.4.3). Nothing in it is followed or descended.
func (a *Agent) scan(ctx context.Context) {
	in := a.p.Ingest
	entries, err := os.ReadDir(in.Source)
	if err != nil {
		a.say("source", "upload folder not accessible: "+reason(err))
		return
	}
	now := a.clk.Now()
	present := map[string]bool{}
	var ready []string
	pending, notDownloaded := 0, 0
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(strings.ToLower(name), ".icloud") { // older placeholder: .<name>.icloud
			notDownloaded++
			continue
		}
		if strings.HasPrefix(name, ".") || a.ignored(name) {
			continue
		}
		info, err := a.opts.Lstat(filepath.Join(in.Source, name))
		if err != nil || strings.EqualFold(name, in.DoneSubdir) {
			continue // gone
		}
		present[name] = true
		if !info.Regular() || info.Nlink != 1 {
			a.leave(name, info, now)
			continue
		}
		switch a.look(ctx, name, info, now) {
		case uploadNotDownloaded:
			notDownloaded++
		case uploadWaits:
			pending++
		case uploadReady:
			pending++
			ready = append(ready, name)
			a.files[name].queued = true
		}
	}
	for name := range a.files {
		if !present[name] {
			delete(a.files, name)
		}
	}
	a.pending, a.notDownloaded = pending-a.takeAll(ctx, ready), notDownloaded
	a.countLeft(ctx, now)
}

// uploadState is what a scan does with a file of the upload folder.
type uploadState int

const (
	uploadDeferred      uploadState = iota // stays where it is; the daemon knows why
	uploadNotDownloaded                    // the content is still in the cloud
	uploadWaits                            // still being written, or tried again later
	uploadReady
)

// look updates what is known of one file and says what to do with it.
func (a *Agent) look(ctx context.Context, name string, info fsx.Info, now time.Time) uploadState {
	f := a.files[name]
	if f == nil || f.other || f.id != info.Identity {
		reported := map[string]bool{}
		if f != nil {
			reported = f.reported
		}
		f = &fileState{id: info.Identity, seen: now, since: now, reported: reported}
		a.files[name] = f
	}
	f.queued = false
	switch {
	case info.Dataless:
		f.seen, f.since = now, now // the content is still to come
		a.deferred(ctx, name, f, control.IngestNotDownloaded)
		return uploadNotDownloaded
	case now.Sub(f.since) < a.p.Runtime.StableAfter.D():
		return uploadWaits
	case f.id.Size > int64(a.p.Runtime.MaxFileSizeMB)<<20:
		a.deferred(ctx, name, f, control.IngestTooLarge)
		return uploadDeferred
	case !a.supported(name):
		a.deferred(ctx, name, f, control.IngestUnsupported)
		return uploadDeferred
	case now.Before(f.next):
		return uploadWaits
	}
	return uploadReady
}

// takeAll brings the files into the inbox, up to the limit of one scan, and returns how many have
// left the folder.
func (a *Agent) takeAll(ctx context.Context, ready []string) (taken int) {
	for i, name := range ready {
		if i >= a.p.Ingest.MaxFilesPerScan || a.needHello || ctx.Err() != nil {
			break
		}
		a.files[name].queued = false
		gone, err := a.take(ctx, name, a.files[name])
		if gone {
			taken++
			delete(a.files, name)
		}
		if err != nil {
			break
		}
	}
	return taken
}

func (a *Agent) ignored(name string) bool {
	for _, re := range a.p.IgnoreRE {
		if re.MatchString(name) {
			return true
		}
	}
	return false
}

func (a *Agent) supported(name string) bool {
	t := extTypes[strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))]
	for _, ft := range a.p.FileTypes {
		if t != "" && ft == t {
			return true
		}
	}
	return false
}

// deferred reports a waiting upload once per reason.
func (a *Agent) deferred(ctx context.Context, name string, f *fileState, why string) {
	if f.reported[why] || a.needHello {
		return
	}
	if a.call(ctx, "ingest_deferred", control.IngestDeferredArgs{SrcName: name, Reason: why}, nil) != nil {
		a.needHello = true // no daemon: end this round
		return
	}
	f.reported[why] = true
}

// retryLater delays the next attempt, so a lasting problem does not fill the journal.
func (a *Agent) retryLater(f *fileState) {
	f.next = a.clk.Now().Add(backoff[min(f.attempts, len(backoff)-1)])
	f.attempts++
}

// take brings one stable upload into the inbox. gone: the original has left the folder. An error
// ends the round: the daemon refuses, is not reachable or did not get the result.
func (a *Agent) take(ctx context.Context, name string, f *fileState) (gone bool, err error) {
	src, err := a.openUpload(name, f.id)
	if err != nil {
		f.since = a.clk.Now() // changed meanwhile, or not readable: wait again
		a.say("upload", "an upload cannot be read: "+reason(err))
		return false, nil
	}
	defer src.Close()
	if complete, err := pdfComplete(src, name, f.id.Size); err != nil || !complete {
		a.deferred(ctx, name, f, control.IngestNotStable)
		return false, nil
	}
	hash, err := hashFile(src)
	if err != nil {
		f.since = a.clk.Now()
		a.say("upload", "an upload cannot be read: "+reason(err))
		return false, nil
	}

	// Log before act (I7): nothing is written before the daemon has journaled the intent.
	dstName := inboxName(name)
	var intent control.IngestIntentResult
	err = a.call(ctx, "ingest_intent", control.IngestIntentArgs{SrcName: name, Size: f.id.Size, FileID: hash, DstName: dstName}, &intent)
	var pe *control.Error
	if errors.As(err, &pe) && pe.Code == control.CodeBadRequest { // only this file is the problem
		a.retryLater(f)
		return false, nil
	}
	if err != nil {
		a.needHello = true // refused, or the answer is missing: the intent may have been journaled
		return false, err
	}
	if !intent.Accepted {
		return false, errors.New("ingest: not accepted")
	}

	res := control.IngestResultArgs{IntentSeq: intent.IntentSeq, Status: control.IngestOK}
	if intent.Known {
		res.Status = control.IngestDuplicateSkipped
	} else {
		res.DstName, err = a.copyToInbox(src, hash, dstName)
		switch {
		case errors.Is(err, errChanged):
			res.Status = control.IngestContentChanged
			f.since = a.clk.Now()
			return false, a.result(ctx, res)
		case err != nil:
			res.Status, res.Error = control.IngestFailed, "copy"
			if errors.Is(err, mutate.ErrExist) {
				res.Error = "name_exhausted"
			}
			a.log.Error("upload not copied", "file_id", hash, "error", reason(err))
			a.retryLater(f)
			return false, a.result(ctx, res)
		}
	}
	res.DonePath, err = a.moveDone(name, f.id)
	switch {
	case errors.Is(err, errChanged): // a newer version arrived: it stays and is taken as a new upload
		if intent.Known {
			res.Status = control.IngestContentChanged
		}
	case err != nil:
		res.Error = "move_original"
		a.log.Error("original not moved", "file_id", hash, "error", reason(err))
		a.retryLater(f) // then known: only the move is repeated
	}
	return res.DonePath != "", a.result(ctx, res)
}

// inboxName is the file's name in the inbox: NFC and without backslash, as the daemon's paths
// require (§5.3).
func inboxName(name string) string {
	return strings.ReplaceAll(norm.NFC.String(name), `\`, "_")
}

// openUpload opens an upload without following a symlink and checks that it is still the file
// that was listed and that its content is on this Mac.
func (a *Agent) openUpload(name string, want fsx.Identity) (*os.File, error) {
	path := filepath.Join(a.p.Ingest.Source, name)
	if info, err := a.opts.Lstat(path); err != nil || info.Dataless || info.Identity != want {
		return nil, errChanged
	}
	f, err := openNoFollow(path)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil {
		var info fsx.Info
		if info, err = fsx.InfoOf(fi); err == nil && (info.Identity != want || info.Dataless) {
			err = errChanged
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func pdfComplete(f *os.File, name string, size int64) (bool, error) {
	if !strings.EqualFold(filepath.Ext(name), ".pdf") {
		return true, nil
	}
	buf := make([]byte, pdfTail)
	n, err := f.ReadAt(buf, max(size-pdfTail, 0))
	if err != nil && err != io.EOF {
		return false, err
	}
	return bytes.Contains(buf[:n], []byte("%%EOF")), nil
}

// hashFile returns the SHA-256 of the whole file.
func hashFile(f *os.File) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyToInbox copies the open upload to a temp file, checks the copy against hash and gives it
// its name with a no-replace rename. On any error the own temp file is removed again.
func (a *Agent) copyToInbox(src *os.File, hash, name string) (dst string, err error) {
	inbox := a.p.Paths.Inbox
	temp := fsx.IngestTempPrefix + ulid.MustNew(ulid.Timestamp(a.clk.Now()), rand.Reader).String() + fsx.IngestTempSuffix
	tf, err := os.OpenFile(filepath.Join(inbox, temp), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return "", err
	}
	defer func() {
		tf.Close()
		if err != nil {
			a.removeTemp(temp)
		}
	}()
	if err := ownGroup(tf); err != nil {
		return "", err
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	if _, err := io.Copy(tf, src); err != nil {
		return "", err
	}
	if err := tf.Sync(); err != nil {
		return "", err
	}
	got, err := hashFile(tf)
	if err != nil {
		return "", err
	}
	if got != hash {
		return "", errChanged
	}
	a.keepTime(src, filepath.Join(inbox, temp))
	for _, dst := range []string{name, prefixed(hash, name)} {
		err = mutate.RenameNoReplace(filepath.Join(inbox, temp), filepath.Join(inbox, dst))
		if errors.Is(err, mutate.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if serr := mutate.SyncDir(inbox); serr != nil { // the file is there; only its durability is in doubt
			a.log.Warn("inbox not synced", "error", reason(serr))
		}
		return dst, nil
	}
	return "", err
}

// keepTime gives the copy the time of the upload: for the user it is the same document (C235).
func (a *Agent) keepTime(src *os.File, copied string) {
	fi, err := src.Stat()
	if err == nil {
		err = os.Chtimes(copied, time.Time{}, fi.ModTime())
	}
	if err != nil {
		a.log.Warn("time of the upload not kept", "error", reason(err))
	}
}

// prefixed is the name after a collision in the inbox: <file_id[:8]>_<name>.
func prefixed(hash, name string) string {
	if p := hash[:8] + "_" + name; len(p) <= maxNameBytes {
		return p
	}
	return hash[:8] + filepath.Ext(name)
}

// removeTemp removes a temp file of the agent, and nothing else (I16 c).
func (a *Agent) removeTemp(name string) {
	path := filepath.Join(a.p.Paths.Inbox, name)
	if info, err := fsx.Lstat(path); !tempRE.MatchString(name) || err != nil || !info.Regular() {
		return
	}
	if err := os.Remove(path); err != nil {
		a.log.Warn("temp file not removed", "error", reason(err))
	}
}

// moveDone renames the original into <done_subdir>/YYYY-MM/ (I16 b) and returns its path
// relative to the upload folder. The month is the current one in ui.timezone.
func (a *Agent) moveDone(name string, want fsx.Identity) (string, error) {
	src := a.p.Ingest.Source
	dir := a.p.Ingest.DoneSubdir + "/" + a.clk.Now().In(a.p.Location).Format("2006-01")
	if _, err := mutate.Mkdir(src, dir); err != nil {
		return "", err
	}
	from := filepath.Join(src, name)
	if info, err := a.opts.Lstat(from); err != nil || !info.Regular() || info.Identity != want {
		return "", errChanged
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 1; n <= maxSuffix; n++ {
		to := name
		if n > 1 {
			to = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		err := mutate.RenameNoReplace(from, filepath.Join(src, filepath.FromSlash(dir), to))
		if errors.Is(err, mutate.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		for _, d := range []string{filepath.Join(src, filepath.FromSlash(dir)), src} {
			if serr := mutate.SyncDir(d); serr != nil {
				a.log.Warn("upload folder not synced", "error", reason(serr))
			}
		}
		return dir + "/" + to, nil
	}
	return "", mutate.ErrExist
}

// reconcile settles the intents without a result (§22.4.3) and removes leftover temp files.
func (a *Agent) reconcile(ctx context.Context, open []control.IngestOpen) {
	if a.stopped() {
		a.needHello = true
		return
	}
	if entries, err := os.ReadDir(a.p.Paths.Inbox); err == nil {
		for _, e := range entries {
			if tempRE.MatchString(e.Name()) {
				a.removeTemp(e.Name())
			}
		}
	}
	for _, it := range open {
		if a.stopped() || ctx.Err() != nil {
			a.needHello = true
			return
		}
		res := control.IngestResultArgs{IntentSeq: it.IntentSeq, Status: control.IngestRecoveredNotCopied}
		switch {
		case it.Duplicate && it.Known:
			res.Status = control.IngestDuplicateSkipped
		case it.Known || a.inInbox(it):
			res.Status = control.IngestRecoveredOK
			res.DstName = it.DstName
		}
		if res.Status != control.IngestRecoveredNotCopied {
			if id, ok := a.sameUpload(it); ok {
				done, err := a.moveDone(it.SrcName, id)
				if err != nil && !errors.Is(err, errChanged) {
					res.Error = "move_original"
				}
				res.DonePath = done
			}
		}
		if a.result(ctx, res) != nil {
			return
		}
	}
}

// inInbox reports whether the inbox holds a file with the intent's content.
func (a *Agent) inInbox(it control.IngestOpen) bool {
	entries, err := os.ReadDir(a.p.Paths.Inbox)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if _, ok := a.sameContent(a.p.Paths.Inbox, e.Name(), it); ok {
			return true
		}
	}
	return false
}

func (a *Agent) sameUpload(it control.IngestOpen) (fsx.Identity, bool) {
	if it.SrcName == "" || filepath.Base(it.SrcName) != it.SrcName { // one file in the folder, never a path
		return fsx.Identity{}, false
	}
	return a.sameContent(a.p.Ingest.Source, it.SrcName, it)
}

// sameContent reports whether dir/name is a regular file with the intent's size and hash.
func (a *Agent) sameContent(dir, name string, it control.IngestOpen) (fsx.Identity, bool) {
	path := filepath.Join(dir, name)
	info, err := a.opts.Lstat(path)
	if err != nil || !info.Regular() || info.Nlink != 1 || info.Dataless || info.Identity.Size != it.Size {
		return fsx.Identity{}, false
	}
	f, err := openNoFollow(path)
	if err != nil {
		return fsx.Identity{}, false
	}
	defer f.Close()
	hash, err := hashFile(f)
	return info.Identity, err == nil && hash == it.FileID
}
