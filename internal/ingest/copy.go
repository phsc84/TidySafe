package ingest

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/fsx/mutate"
)

// The copy of an upload in the inbox (§22.4.3).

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
