package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/fsx/mutate"
)

// When the agent introduces itself again, and what it says.

func TestHelloAgain(t *testing.T) {
	r := newRig(t)
	r.round()
	r.logged("source", "upload folder accessible")
	r.logged("config", "use the same folders")
	if r.a.needHello || r.count("ingest_hello") != 1 {
		t.Fatalf("after the first round: %v", r.calls)
	}

	// The upload folder is gone, and the daemon doesn't get the message: it hears of it later.
	r.fail["ingest_hello"] = control.ErrUnreachable
	os.Rename(r.source, r.source+"x")
	r.round()
	if !r.a.needHello {
		t.Error("a failed hello counts as done")
	}
	delete(r.fail, "ingest_hello")
	r.open = []control.IngestOpen{{IntentSeq: 4, SrcName: "a.pdf", FileID: sum(pdf)}}
	r.round()
	if len(r.results()) != 0 {
		t.Errorf("settled without the upload folder: %v", r.results())
	}
	os.Rename(r.source+"x", r.source)
	r.round()

	// The daemon asks for it with the answer to a heartbeat.
	r.a.opts.Call = func(ctx context.Context, cmd string, args any) (json.RawMessage, error) {
		if cmd == "ingest_heartbeat" {
			return json.RawMessage(`{"hello":true}`), nil
		}
		return r.call(ctx, cmd, args)
	}
	n := r.count("ingest_hello")
	r.beat()
	if !r.a.needHello {
		t.Error("the daemon's question for a hello is ignored")
	}
	r.a.opts.Call = r.call
	r.round()
	if r.count("ingest_hello") != n+1 {
		t.Errorf("%d hellos, want %d", r.count("ingest_hello"), n+1)
	}

	r.a.p.Ingest.Enabled = false
	r.round()
	if !r.a.needHello {
		t.Error("switched off: no hello after it is switched on again")
	}
	r.a.p.Ingest.Enabled = true

	// With the kill switch, nothing is settled; it is asked for again afterwards.
	r.open = []control.IngestOpen{{IntentSeq: 5, SrcName: "a.pdf", FileID: sum(pdf)}}
	os.WriteFile(r.a.p.Runtime.KillSwitchFile, nil, 0o600)
	r.round()
	if !r.a.needHello || len(r.results()) != 0 {
		t.Errorf("kill switch: hello again %v, results %v", r.a.needHello, r.results())
	}
}

func TestOtherFoldersAreSaid(t *testing.T) {
	r := newRig(t)
	r.a.opts.Call = func(ctx context.Context, cmd string, args any) (json.RawMessage, error) {
		if cmd == "ingest_hello" {
			return json.RawMessage(`{"config":{"inbox":"/elsewhere"}}`), nil
		}
		return r.call(ctx, cmd, args)
	}
	r.round()
	r.logged("config", "use different folders")
}

func TestStableAfterExactly(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	r.round()
	r.clk.Advance(r.a.p.Runtime.StableAfter.D() - time.Second)
	r.round()
	r.want("a.pdf", "")
	r.clk.Advance(time.Second)
	r.round()
	r.want("_ingested/2027-01/a.pdf", "a.pdf")
}

func TestSupported(t *testing.T) {
	r := newRig(t) // pdf and jpeg
	for name, want := range map[string]bool{"a.pdf": true, "A.PDF": true, "a.jpg": true, "a.png": false, "a.tif": false, "a.txt": false, "pdf": false} {
		if got := r.a.supported(name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestRetryLater(t *testing.T) {
	r := newRig(t)
	f := &fileState{}
	for i := range len(backoff) + 2 {
		r.a.retryLater(f)
		if got, want := f.next.Sub(r.clk.Now()), backoff[min(i, len(backoff)-1)]; got != want {
			t.Errorf("attempt %d: again after %v, want %v", i+1, got, want)
		}
	}
}

func TestOpenUpload(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	path := filepath.Join(r.source, "a.pdf")
	info, err := fsx.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := r.a.openUpload("a.pdf", info.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := pdfComplete(f, "a.pdf", info.Identity.Size); !ok || err != nil {
		t.Errorf("complete: %v, %v", ok, err)
	}
	f.Close()

	// What cannot be read is an error, never an empty content.
	if _, err := pdfComplete(f, "a.pdf", info.Identity.Size); err == nil {
		t.Error("a file that cannot be read counts as looked at")
	}
	if h, err := hashFile(f); err == nil {
		t.Errorf("a file that cannot be read has the hash %s", h)
	}
	if _, err := r.a.copyToInbox(f, sum(pdf), "a.pdf"); err == nil {
		t.Error("a file that cannot be read was copied")
	}
	r.want("a.pdf", "")

	other := info.Identity
	other.Size++
	for name, c := range map[string]struct {
		want  fsx.Identity
		lstat func(string, fsx.Info) (fsx.Info, error)
	}{
		"another version": {other, nil},
		"replaced between the look and the opening": {other, func(_ string, i fsx.Info) (fsx.Info, error) { i.Identity = other; return i, nil }},
		"in the cloud":   {info.Identity, func(_ string, i fsx.Info) (fsx.Info, error) { i.Dataless = true; return i, nil }},
		"no information": {info.Identity, func(_ string, i fsx.Info) (fsx.Info, error) { return i, errors.New("I/O error") }},
	} {
		r.lstat = c.lstat
		if f, err := r.a.openUpload("a.pdf", c.want); !errors.Is(err, errChanged) {
			t.Errorf("%s: %v, %v", name, f, err)
		}
	}
}

func TestPrefixed(t *testing.T) {
	hash := sum("x")
	fits := strings.Repeat("n", maxNameBytes-len("12345678_.pdf")) + ".pdf"
	if got := prefixed(hash, fits); got != hash[:8]+"_"+fits || len(got) != maxNameBytes {
		t.Errorf("a name that just fits: %q", got)
	}
	if got := prefixed(hash, "n"+fits); got != hash[:8]+".pdf" {
		t.Errorf("a name too long: %q", got)
	}
}

// removeTemp removes a temp file of the agent, and nothing else (I16 c).
func TestRemoveTemp(t *testing.T) {
	r := newRig(t)
	var log bytes.Buffer
	r.a.log = slog.New(slog.NewTextHandler(&log, nil))
	temp := fsx.IngestTempPrefix + "01ARZ3NDEKTSV4RRFFQ69G5FAV" + fsx.IngestTempSuffix
	if !tempRE.MatchString(temp) {
		t.Fatalf("%s is no temp name", temp)
	}
	for _, name := range []string{"a.pdf", temp} {
		os.WriteFile(filepath.Join(r.inbox, name), []byte("x"), 0o600)
		r.a.removeTemp(name)
	}
	r.a.removeTemp(temp) // gone already
	if got := tree(r.inbox); got != "a.pdf" || log.Len() != 0 {
		t.Errorf("inbox %q, log %q", got, log.String())
	}
	os.Mkdir(filepath.Join(r.inbox, temp), 0o700)
	r.a.removeTemp(temp)
	if _, err := os.Lstat(filepath.Join(r.inbox, temp)); err != nil {
		t.Error("a folder was removed")
	}
	os.Remove(filepath.Join(r.inbox, temp))
	os.WriteFile(filepath.Join(r.inbox, temp), []byte("x"), 0o600)
	r.lock(r.inbox, 0o550)
	r.a.removeTemp(temp)
	if !strings.Contains(log.String(), "temp file not removed") {
		t.Errorf("a temp file that stays is not mentioned: %q", log.String())
	}
}

func TestDoneNames(t *testing.T) {
	r := newRig(t)
	dir := filepath.Join(r.source, "_ingested", "2027-01")
	os.MkdirAll(dir, 0o755)
	taken := func(n int) { os.WriteFile(filepath.Join(dir, doneName(n)), []byte("x"), 0o600) }
	for n := 1; n < maxSuffix; n++ {
		taken(n)
	}
	r.upload("a.pdf", pdf)
	info, _ := fsx.Lstat(filepath.Join(r.source, "a.pdf"))
	if got, err := r.a.moveDone("a.pdf", info.Identity); err != nil || got != "_ingested/2027-01/"+doneName(maxSuffix) {
		t.Errorf("the last free name: %q, %v", got, err)
	}
	r.upload("a.pdf", pdf)
	info, _ = fsx.Lstat(filepath.Join(r.source, "a.pdf"))
	if got, err := r.a.moveDone("a.pdf", info.Identity); !errors.Is(err, mutate.ErrExist) {
		t.Errorf("no free name: %q, %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(r.source, "a.pdf")); err != nil {
		t.Error("the original is gone")
	}
}

func TestSameContent(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	it := control.IngestOpen{Size: int64(len(pdf)), FileID: sum(pdf)}
	same := func() bool { _, ok := r.a.sameContent(r.source, "a.pdf", it); return ok }
	if !same() {
		t.Fatal("the same file is not recognized")
	}
	for name, change := range map[string]func(i *fsx.Info){
		"in the cloud":  func(i *fsx.Info) { i.Dataless = true },
		"another size":  func(i *fsx.Info) { i.Identity.Size++ },
		"a second name": func(i *fsx.Info) { i.Nlink = 2 },
		"no file":       func(i *fsx.Info) { i.Mode = fs.ModeSymlink | 0o644 },
	} {
		r.lstat = func(_ string, i fsx.Info) (fsx.Info, error) { change(&i); return i, nil }
		if same() {
			t.Errorf("%s: counts as the same", name)
		}
	}
	r.lstat = func(_ string, i fsx.Info) (fsx.Info, error) { return i, errors.New("I/O error") }
	if same() {
		t.Error("no information: counts as the same")
	}
}

func TestDonePlace(t *testing.T) {
	r := newRig(t)
	for path, want := range map[string]bool{
		"_ingested/2027-01/a.pdf": true, "other/2027-01/a.pdf": false, "_ingested/2027-01": false, "_ingested/2027-01/x/a.pdf": false,
		"_ingested/2027-1/a.pdf": false, "_ingested/2027-01/": false, "_ingested/2027-01/.": false, "_ingested/2027-01/..": false,
		"_ingested/2027-01/a\x00.pdf": false, "": false, "a": false,
	} {
		if _, _, ok := r.a.donePlace(path); ok != want {
			t.Errorf("%q: %v", path, ok)
		}
	}
}

// toTrash moves only the document it was asked for, and says why it did not.
func TestToTrash(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	r.settle()
	path := filepath.Join(r.source, "_ingested", "2027-01", "a.pdf")
	it := control.IngestDiscard{DonePath: "_ingested/2027-01/a.pdf", FileID: sum(pdf)}
	broken := errors.New("I/O error")

	looks := 0
	second := func(change func(*fsx.Info) error) func(string, fsx.Info) (fsx.Info, error) {
		looks = 0
		return func(p string, i fsx.Info) (fsx.Info, error) {
			if p != path {
				return i, nil
			}
			if looks++; looks == 2 {
				return i, change(&i)
			}
			return i, nil
		}
	}
	r.lstat = second(func(*fsx.Info) error { return broken })
	if status, err := r.a.toTrash(it); status != control.DiscardChanged || err != nil {
		t.Errorf("gone while it was read: %s, %v", status, err)
	}
	r.lstat = func(p string, i fsx.Info) (fsx.Info, error) {
		if looks++; p == path && looks%2 == 0 {
			i.Identity.Size++
		}
		return i, nil
	}
	looks = 0
	if status, err := r.a.toTrash(it); status != control.DiscardChanged || err != nil {
		t.Errorf("another version while it was read: %s, %v", status, err)
	}
	r.lstat = func(p string, i fsx.Info) (fsx.Info, error) {
		if p == path {
			return i, broken
		}
		return i, nil
	}
	if status, err := r.a.toTrash(it); status != control.DiscardFailed || !errors.Is(err, broken) {
		t.Errorf("no information: %s, %v", status, err)
	}
	r.lstat = nil
	os.Rename(r.trash, r.trash+"x")
	if status, err := r.a.toTrash(it); status != control.DiscardFailed || err == nil {
		t.Errorf("no Trash: %s, %v", status, err)
	}

	// Once it has worked, the failures are forgotten.
	r.discard = []control.IngestDiscard{it}
	r.beat()
	if len(r.a.discards) != 1 {
		t.Fatalf("failures: %v", r.a.discards)
	}
	os.Rename(r.trash+"x", r.trash)
	r.clk.Advance(time.Hour)
	r.beat()
	if len(r.a.discards) != 0 || tree(r.trash) != "a.pdf" {
		t.Errorf("failures: %v, trash %q", r.a.discards, tree(r.trash))
	}
}

// doneName is the n-th name of a.pdf in _ingested.
func doneName(n int) string {
	if n == 1 {
		return "a.pdf"
	}
	return fmt.Sprintf("a (%d).pdf", n)
}
