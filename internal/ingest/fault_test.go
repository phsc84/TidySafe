package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/fsx"
)

// lossy is a daemon that journals, and a connection that breaks at the fail-th command: before the daemon
// gets it, or before the agent gets the answer.
type lossy struct {
	r          *rig
	fail       int
	answerLost bool
	seq        int64
	open       map[int64]control.IngestIntentArgs
	known      map[string]bool
}

func (d *lossy) call(_ context.Context, cmd string, args any) (json.RawMessage, error) {
	d.fail--
	if d.fail == 0 && !d.answerLost {
		return nil, control.ErrUnreachable
	}
	var res any
	switch a := args.(type) {
	case control.IngestHelloArgs:
		in := d.r.a.p.Ingest
		h := control.IngestHelloResult{Config: control.IngestConfig{Inbox: d.r.inbox, Source: in.Source, DoneSubdir: in.DoneSubdir}}
		for _, seq := range slices.Sorted(maps.Keys(d.open)) {
			o := d.open[seq]
			h.Open = append(h.Open, control.IngestOpen{IntentSeq: seq, SrcName: o.SrcName, Size: o.Size, FileID: o.FileID, DstName: o.DstName, Known: d.known[o.FileID]})
		}
		res = h
	case control.IngestIntentArgs:
		d.seq++
		d.open[d.seq] = a
		res = control.IngestIntentResult{Accepted: true, IntentSeq: d.seq, Known: d.known[a.FileID]}
	case control.IngestResultArgs:
		if a.Status == control.IngestOK || a.Status == control.IngestRecoveredOK {
			d.known[d.open[a.IntentSeq].FileID] = true
		}
		delete(d.open, a.IntentSeq)
	case control.IngestHeartbeatArgs:
		res = control.IngestHeartbeatResult{}
	}
	if d.fail == 0 {
		return nil, control.ErrUnreachable
	}
	return json.Marshal(res)
}

// TestConnectionBreaksAnywhere: whichever command or answer is lost, each upload arrives in the inbox once
// and its original ends in _ingested once (I7, §22.4.3).
func TestConnectionBreaksAnywhere(t *testing.T) {
	for _, answerLost := range []bool{false, true} {
		for fail := 1; ; fail++ {
			r := newRig(t)
			d := &lossy{r: r, fail: fail, answerLost: answerLost, open: map[int64]control.IngestIntentArgs{}, known: map[string]bool{}}
			r.a.opts.Call = d.call
			r.upload("a.pdf", pdf)
			r.upload("b.pdf", pdf+"b %%EOF")
			r.upload("again.pdf", pdf) // the same document twice
			for range 6 {
				r.settle()
			}
			if tree(r.source) != "_ingested/2027-01/a.pdf _ingested/2027-01/again.pdf _ingested/2027-01/b.pdf" || tree(r.inbox) != "a.pdf b.pdf" || len(d.open) != 0 {
				t.Errorf("command %d lost (answer: %v): upload folder %q, inbox %q, %d open", fail, answerLost, tree(r.source), tree(r.inbox), len(d.open))
			}
			if d.fail > 0 {
				if fail < 8 {
					t.Errorf("only %d commands", fail)
				}
				break
			}
		}
	}
}

func (r *rig) logged(topic, want string) {
	r.t.Helper()
	if got := r.a.logged[topic]; !strings.Contains(got, want) {
		r.t.Errorf("logged about %s: %q, want %q", topic, got, want)
	}
}

func (r *rig) lock(path string, mode fs.FileMode) (unlock func()) {
	r.t.Helper()
	if os.Getuid() == 0 {
		r.t.Skip("root may do everything")
	}
	if err := os.Chmod(path, mode); err != nil {
		r.t.Fatal(err)
	}
	unlock = func() { os.Chmod(path, 0o750) }
	r.t.Cleanup(unlock)
	return unlock
}

// TestCannotRead: an upload or a folder that cannot be read stays as it is and is taken later.
func TestCannotRead(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	unlock := r.lock(filepath.Join(r.source, "a.pdf"), 0)
	r.settle()
	r.logged("upload", "permission denied")
	r.want("a.pdf", "")
	unlock()
	r.settle()
	r.want("_ingested/2027-01/a.pdf", "a.pdf")

	r.upload("b.pdf", pdf+"b %%EOF")
	unlock = r.lock(r.source, 0)
	r.settle()
	r.logged("source", "permission denied")
	unlock()
	os.Rename(r.inbox, r.inbox+"x") // the volume is not mounted
	r.settle()
	r.logged("inbox", "not found")
	r.want("_ingested/2027-01/a.pdf b.pdf", "")
	os.Rename(r.inbox+"x", r.inbox)
	r.settle()
	r.want("_ingested/2027-01/a.pdf _ingested/2027-01/b.pdf", "a.pdf b.pdf")
}

// TestCannotCopyOrMove: the daemon learns what went wrong, nothing is lost, and it works later.
func TestCannotCopyOrMove(t *testing.T) {
	last := func(r *rig) control.IngestResultArgs {
		t.Helper()
		all := r.results()
		if len(all) == 0 {
			t.Fatal("no result")
		}
		return all[len(all)-1]
	}
	r := newRig(t)
	r.upload("a.pdf", pdf)
	unlock := r.lock(r.inbox, 0o550)
	r.settle()
	if res := last(r); res.Status != control.IngestFailed || res.Error != "copy" {
		t.Errorf("the inbox is read-only: %+v", res)
	}
	r.want("a.pdf", "")
	unlock()
	r.clk.Advance(time.Hour)
	r.round()
	r.want("_ingested/2027-01/a.pdf", "a.pdf")

	r = newRig(t)
	r.upload("a.pdf", pdf)
	for _, name := range []string{"a.pdf", prefixed(sum(pdf), "a.pdf")} {
		os.WriteFile(filepath.Join(r.inbox, name), []byte("another one"), 0o600)
	}
	r.settle()
	if res := last(r); res.Status != control.IngestFailed || res.Error != "name_exhausted" {
		t.Errorf("both names are taken: %+v", res)
	}
	if got := tree(r.inbox); strings.Count(got, " ") != 1 {
		t.Errorf("inbox %q", got)
	}

	r = newRig(t)
	r.upload("a.pdf", pdf)
	os.WriteFile(filepath.Join(r.source, "_ingested"), nil, 0o600) // no folder
	r.settle()
	if res := last(r); res.Status != control.IngestOK || res.Error != "move_original" || res.DonePath != "" {
		t.Errorf("the original cannot be moved: %+v", res)
	}
	r.want("_ingested a.pdf", "a.pdf")
	os.Remove(filepath.Join(r.source, "_ingested"))
	r.known[sum(pdf)] = true
	r.clk.Advance(time.Hour)
	r.round()
	if res := last(r); res.Status != control.IngestDuplicateSkipped || res.DonePath != "_ingested/2027-01/a.pdf" {
		t.Errorf("only the move is repeated: %+v", res)
	}
	r.want("_ingested/2027-01/a.pdf", "a.pdf")

	// The daemon knows the content, but meanwhile there is another version.
	r = newRig(t)
	r.upload("a.pdf", pdf)
	r.known[sum(pdf)] = true
	r.onIntent = func(control.IngestIntentArgs) {
		os.Remove(filepath.Join(r.source, "a.pdf"))
		r.upload("a.pdf", pdf+"new %%EOF")
		r.onIntent = nil
	}
	r.settle()
	if res := last(r); res.Status != control.IngestContentChanged || res.DonePath != "" {
		t.Errorf("a new version: %+v", res)
	}
	r.want("a.pdf", "")
}

// TestReconcileCannotMove: the copy is there, the original cannot be moved: recorded, with the error.
func TestReconcileCannotMove(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	os.WriteFile(filepath.Join(r.inbox, "a.pdf"), []byte(pdf), 0o600)
	os.WriteFile(filepath.Join(r.source, "_ingested"), nil, 0o600)
	r.open = []control.IngestOpen{{IntentSeq: 4, SrcName: "a.pdf", Size: int64(len(pdf)), FileID: sum(pdf), DstName: "a.pdf"}}
	r.round()
	r.wantResult(control.IngestResultArgs{IntentSeq: 4, Status: control.IngestRecoveredOK, DstName: "a.pdf", Error: "move_original"})

	// The answer to a result is lost: the rest waits for the next hello.
	r = newRig(t)
	r.open = []control.IngestOpen{{IntentSeq: 4, SrcName: "x.pdf", FileID: sum("x")}, {IntentSeq: 5, SrcName: "y.pdf", FileID: sum("y")}}
	r.fail["ingest_result"] = control.ErrUnreachable
	r.round()
	if len(r.results()) != 1 || !r.a.needHello {
		t.Errorf("%d results, hello again: %v", len(r.results()), r.a.needHello)
	}
}

func TestLimitsOfAScan(t *testing.T) {
	r := newRig(t)
	r.a.p.Ingest.MaxFilesPerScan = 1
	r.upload("a.pdf", pdf)
	r.upload("b.pdf", pdf+"b %%EOF")
	r.settle()
	r.want("_ingested/2027-01/a.pdf b.pdf", "a.pdf")
	if r.a.pending != 1 {
		t.Errorf("pending %d, want 1", r.a.pending)
	}
	os.Remove(filepath.Join(r.source, "b.pdf"))
	r.round()
	if r.a.pending != 0 || len(r.a.files) != 0 {
		t.Errorf("an upload that is gone is remembered: %v", r.a.files)
	}

	// An answer without "accepted" is no permission.
	r.upload("c.pdf", pdf)
	r.a.opts.Call = func(ctx context.Context, cmd string, args any) (json.RawMessage, error) {
		if cmd == "ingest_intent" {
			return json.RawMessage(`{}`), nil
		}
		return r.call(ctx, cmd, args)
	}
	r.settle()
	r.want("_ingested/2027-01/a.pdf c.pdf", "a.pdf")

	// Without a daemon a waiting upload is not reported, and the round ends.
	r = newRig(t)
	r.upload("a.txt", "text")
	r.fail["ingest_deferred"] = control.ErrUnreachable
	r.settle()
	if !r.a.needHello || r.a.files["a.txt"].reported[control.IngestUnsupported] {
		t.Error("counted as reported")
	}
}

func TestDiscardRefusals(t *testing.T) {
	const done = "_ingested/2027-01/a.pdf"
	for _, c := range []struct {
		name    string
		prepare func(r *rig, path string)
		status  string
	}{
		{"no such month", func(r *rig, p string) { os.RemoveAll(filepath.Dir(p)) }, control.DiscardMissing},
		{"the month is a symlink", func(r *rig, p string) {
			os.Rename(filepath.Dir(p), r.source+"x")
			os.Symlink(r.source+"x", filepath.Dir(p))
		}, control.DiscardChanged},
		{"a second name", func(r *rig, p string) { os.Link(p, r.source+"/second.txt") }, control.DiscardChanged},
		{"a folder", func(r *rig, p string) { os.Remove(p); os.Mkdir(p, 0o700) }, control.DiscardChanged},
		{"no information", func(r *rig, p string) {
			r.lstat = func(q string, i fsx.Info) (fsx.Info, error) {
				if q == p {
					return i, errors.New("I/O error")
				}
				return i, nil
			}
		}, control.DiscardFailed},
		{"not readable", func(r *rig, p string) { r.lock(p, 0) }, control.DiscardFailed},
		{"no home", func(r *rig, p string) { r.a.opts.Trash = ""; t.Setenv("HOME", "") }, control.DiscardFailed},
	} {
		r := newRig(t)
		r.upload("a.pdf", pdf)
		r.settle()
		c.prepare(r, filepath.Join(r.source, filepath.FromSlash(done)))
		r.discard = []control.IngestDiscard{{DonePath: done, FileID: sum(pdf)}}
		r.beat()
		if got := r.discarded(); len(got) != 1 || !strings.Contains(got[0], fmt.Sprintf("%q", c.status)) {
			t.Errorf("%s: %v, want %s", c.name, got, c.status)
		}
		if got := tree(r.trash); got != "" {
			t.Errorf("%s: in the trash: %s", c.name, got)
		}
	}

	r := newRig(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.Mkdir(filepath.Join(home, ".Trash"), 0o700)
	r.a.opts.Trash = ""
	r.upload("a.pdf", pdf)
	r.upload("b.pdf", pdf+"b %%EOF")
	r.settle()
	r.discard = []control.IngestDiscard{{DonePath: done, FileID: sum(pdf)}, {DonePath: "_ingested/2027-01/b.pdf", FileID: sum(pdf + "b %%EOF")}}
	r.fail["ingest_discarded"] = control.ErrUnreachable
	r.beat()
	if got := tree(filepath.Join(home, ".Trash")); got != "a.pdf" {
		t.Errorf("after the first answer is lost: %q in the user's trash", got)
	}
	delete(r.fail, "ingest_discarded")
	r.beat()
	if got := tree(filepath.Join(home, ".Trash")); got != "a.pdf b.pdf" {
		t.Errorf("%q in the user's trash", got)
	}
}

// TestPolicyChanges: a new policy is used from the next round on, a damaged one never.
func TestPolicyChanges(t *testing.T) {
	r := newRig(t)
	path := filepath.Join(t.TempDir(), "policy.yaml")
	r.a.opts.PolicyPath = path
	before := r.a.p
	r.round()
	os.WriteFile(path, []byte("ingest: ["), 0o600)
	r.round()
	if r.a.p != before || r.a.needHello {
		t.Error("a damaged policy is used")
	}
	os.WriteFile(path, configs.PolicyExample, 0o600)
	r.a.reloadPolicy()
	if r.a.p == before || !r.a.needHello {
		t.Fatal("the new policy is not used")
	}
	r.a.p.Ingest.Enabled = false
	r.round()
	r.logged("state", "disabled")
	if !r.a.needHello {
		t.Error("no hello after it is switched on again")
	}
}

func TestRunEnds(t *testing.T) {
	r := newRig(t)
	r.a.p.Runtime.ScanInterval = 0
	r.a.p.Ingest.HeartbeatInterval = 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.a.opts.Call = func(_ context.Context, cmd string, args any) (json.RawMessage, error) {
		if len(r.beats) == 3 {
			cancel()
		}
		return r.call(ctx, cmd, args)
	}
	ended := make(chan struct{})
	go func() { r.a.Run(ctx); close(ended) }()
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("Run does not end")
	}
	if len(r.beats) < 4 {
		t.Errorf("%d rounds", len(r.beats))
	}

	r = newRig(t)
	r.a.opts.Call = nil // the socket of the policy, where nobody listens
	r.a.p.Control.Socket = filepath.Join(r.source, "none.sock")
	r.round()
	r.logged("daemon", "not reachable")
	if !r.a.needHello {
		t.Error("counted as registered")
	}
	if a := New(Options{Loaded: r.a.opts.Loaded}); a.clk == nil || a.log == nil || a.opts.Lstat == nil {
		t.Error("New leaves something empty")
	}
}

// TestReasonsHaveNoPaths: names of documents do not get into the log (§22.2).
func TestReasonsHaveNoPaths(t *testing.T) {
	const secret = "/Users/x/Steuern.pdf"
	for want, err := range map[string]error{
		"not reachable":           fmt.Errorf("%s: %w", secret, control.ErrUnreachable),
		"not found":               &fs.PathError{Op: "open", Path: secret, Err: fs.ErrNotExist},
		"permission denied":       &fs.PathError{Op: "open", Path: secret, Err: errors.New("permission denied")},
		"cross-device":            &os.LinkError{Op: "rename", Old: secret, New: secret, Err: errors.New("cross-device")},
		"reached through a symli": fmt.Errorf("%w: %s", fsx.ErrNotCanonical, secret),
		"unexpected error":        errors.New(secret),
	} {
		if got := reason(err); !strings.Contains(got, want) || strings.Contains(got, "Steuern") {
			t.Errorf("reason(%v) = %q, want %q", err, got, want)
		}
	}
}
