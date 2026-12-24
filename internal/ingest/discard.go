package ingest

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/fsx/mutate"
)

// The originals of documents the user has deleted or taken back (§22.4.7, I16 d): the agent moves them
// from _ingested/YYYY-MM/ into the Mac's Trash. The daemon names path and content; the agent checks
// both. It deletes nothing.

var monthRE = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}$`)

// retry is an original that could not be moved.
type retry struct {
	attempts int
	next     time.Time
}

func (a *Agent) discard(ctx context.Context, list []control.IngestDiscard) {
	for _, it := range list {
		if a.stopped() || ctx.Err() != nil {
			return
		}
		r := a.discards[it.DonePath]
		if r != nil && a.clk.Now().Before(r.next) {
			continue
		}
		status, err := a.toTrash(it)
		if status == "" {
			continue // its content is not on this Mac yet
		}
		if status == control.DiscardFailed {
			a.log.Error("original not moved to the Trash", "file_id", it.FileID, "error", reason(err))
			first := r == nil
			if first {
				r = &retry{}
				a.discards[it.DonePath] = r
			}
			r.next = a.clk.Now().Add(backoff[min(r.attempts, len(backoff)-1)])
			r.attempts++
			if !first {
				continue // journaled once
			}
		} else {
			delete(a.discards, it.DonePath)
		}
		if a.call(ctx, "ingest_discarded", control.IngestDiscardedArgs{DonePath: it.DonePath, Status: status}, nil) != nil {
			return // named again with the next heartbeat; then it is missing
		}
	}
}

// toTrash moves one original. "" means: later.
func (a *Agent) toTrash(it control.IngestDiscard) (status string, err error) {
	src := a.p.Ingest.Source
	month, name, ok := a.donePlace(it.DonePath)
	if !ok {
		return control.DiscardMissing, nil
	}
	if err := fsx.CheckDirChain(src, a.p.Ingest.DoneSubdir+"/"+month); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return control.DiscardMissing, nil
		}
		return control.DiscardChanged, nil
	}
	from := filepath.Join(src, a.p.Ingest.DoneSubdir, month, name)
	info, err := a.opts.Lstat(from)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return control.DiscardMissing, nil
	case err != nil:
		return control.DiscardFailed, err
	case info.Dataless:
		return "", nil
	case !info.Regular() || info.Nlink != 1:
		return control.DiscardChanged, nil
	}
	f, err := openNoFollow(from)
	if err != nil {
		return control.DiscardFailed, err
	}
	hash, err := hashFile(f)
	f.Close()
	if err != nil {
		return control.DiscardFailed, err
	}
	if now, err := a.opts.Lstat(from); hash != it.FileID || err != nil || now.Identity != info.Identity {
		return control.DiscardChanged, nil
	}
	if err := a.moveToTrash(from, name); err != nil {
		return control.DiscardFailed, err
	}
	return control.DiscardTrashed, nil
}

// donePlace takes the path of an original apart. ok is false if this agent moves no originals there.
func (a *Agent) donePlace(p string) (month, name string, ok bool) {
	seg := strings.Split(p, "/")
	if len(seg) != 3 || seg[0] != a.p.Ingest.DoneSubdir || !monthRE.MatchString(seg[1]) {
		return "", "", false
	}
	month, name = seg[1], seg[2]
	return month, name, name != "" && name != "." && name != ".." && !strings.Contains(name, "\x00")
}

// moveToTrash moves the file under its name, with a number if the Trash already has one.
func (a *Agent) moveToTrash(from, name string) (err error) {
	trash := a.opts.Trash
	if trash == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		trash = filepath.Join(home, ".Trash")
	}
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 1; n <= maxSuffix; n++ {
		to := name
		if n > 1 {
			to = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		err = mutate.RenameNoReplace(from, filepath.Join(trash, to))
		if errors.Is(err, mutate.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		if serr := mutate.SyncDir(filepath.Dir(from)); serr != nil {
			a.log.Warn("upload folder not synced", "error", reason(serr))
		}
		return nil
	}
	return err
}
