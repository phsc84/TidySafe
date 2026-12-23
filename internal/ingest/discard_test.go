package ingest

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/fsx"
)

func (r *rig) discarded() (out []string) {
	for _, c := range r.calls {
		if s, ok := strings.CutPrefix(c, "ingest_discarded "); ok {
			out = append(out, s)
		}
	}
	return out
}

// beat lets the next heartbeat come.
func (r *rig) beat() { r.clk.Advance(6 * time.Minute); r.round() }

// The original of a deleted document goes to the Trash; nothing else does (I16 d).
func TestDiscard(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	r.settle() // _ingested/2027-01/a.pdf
	const done = "_ingested/2027-01/a.pdf"
	os.WriteFile(filepath.Join(r.trash, "a.pdf"), []byte("older"), 0o600)
	os.WriteFile(filepath.Join(r.source, "_ingested", "2027-01", "other.pdf"), []byte("other"), 0o600)
	r.upload("new.tmp", pdf)
	r.discard = []control.IngestDiscard{{DonePath: done, FileID: sum(pdf)}, {DonePath: "_ingested/2027-01/other.pdf", FileID: sum(pdf)},
		{DonePath: "_ingested/2027-01/gone.pdf", FileID: sum(pdf)}, {DonePath: "new.tmp", FileID: sum(pdf)},
		{DonePath: "_ingested/../new.tmp", FileID: sum(pdf)}, {DonePath: "_ingested/2027-01/../../new.tmp", FileID: sum(pdf)}}
	r.beat()
	if got := strings.Join(r.discarded(), "\n"); got != `{"done_path":"_ingested/2027-01/a.pdf","status":"trashed"}
{"done_path":"_ingested/2027-01/other.pdf","status":"changed"}
{"done_path":"_ingested/2027-01/gone.pdf","status":"missing"}
{"done_path":"new.tmp","status":"missing"}
{"done_path":"_ingested/../new.tmp","status":"missing"}
{"done_path":"_ingested/2027-01/../../new.tmp","status":"missing"}` {
		t.Error(got)
	}
	if s, b := tree(r.source), tree(r.trash); s != "_ingested/2027-01/other.pdf new.tmp" || b != "a (2).pdf a.pdf" {
		t.Errorf("upload folder %q, trash %q", s, b)
	}
}

func TestDiscardLater(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	r.settle()
	r.discard = []control.IngestDiscard{{DonePath: "_ingested/2027-01/a.pdf", FileID: sum(pdf)}}
	stop := r.a.p.Runtime.KillSwitchFile
	os.WriteFile(stop, nil, 0o600)
	r.beat()
	os.Remove(stop)
	r.lstat = func(p string, i fsx.Info) (fsx.Info, error) {
		i.Dataless = strings.HasSuffix(p, "a.pdf")
		return i, nil
	}
	r.beat()
	if len(r.discarded()) != 0 {
		t.Fatalf("kill switch or content in the cloud: %v", r.discarded())
	}
	r.lstat = nil
	os.Rename(r.trash, r.trash+"x") // it cannot be moved: reported once, tried again
	r.beat()
	r.beat()
	if got := r.discarded(); len(got) != 1 || !strings.Contains(got[0], `"failed"`) {
		t.Fatalf("no Trash: %v", got)
	}
	os.Rename(r.trash+"x", r.trash)
	r.clk.Advance(time.Hour)
	r.beat()
	if got := r.discarded(); len(got) != 2 || !strings.Contains(got[1], `"trashed"`) {
		t.Errorf("later: %v", got)
	}
	if _, err := os.Lstat(filepath.Join(r.source, "_ingested", "2027-01", "a.pdf")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("still there")
	}
}
