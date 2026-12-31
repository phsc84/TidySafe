package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
)

const pdf = "%PDF-1.4 one\n%%EOF\n"

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// rig is an upload folder, an inbox and a scripted daemon.
type rig struct {
	t             *testing.T
	source, inbox string
	clk           *clock.Fake
	a             *Agent
	calls         []string // "cmd key=value …" without heartbeats
	open          []control.IngestOpen
	known         map[string]bool
	seq           int64
	fail          map[string]error                         // answer of a command
	onIntent      func(control.IngestIntentArgs)           // before the answer
	lstat         func(string, fsx.Info) (fsx.Info, error) // changes a stat result
	beats         []control.IngestHeartbeatArgs
	discard       []control.IngestDiscard // answer to the heartbeats
	trash         string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the ingest agent runs on macOS only (SPEC D7)")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, source: filepath.Join(root, "upload"), inbox: filepath.Join(root, "inbox"), known: map[string]bool{}, fail: map[string]error{},
		clk: clock.NewFake(time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC))}
	os.Mkdir(r.source, 0o755)
	os.Mkdir(r.inbox, 0o770)
	r.trash = filepath.Join(root, "Trash")
	os.Mkdir(r.trash, 0o700)
	p := &config.Policy{}
	p.Paths.Inbox = r.inbox
	p.Runtime.MaxFileSizeMB = 1
	p.Runtime.ScanInterval, p.Runtime.StableAfter = config.Duration(30*time.Second), config.Duration(time.Minute)
	p.Runtime.KillSwitchFile = filepath.Join(root, "STOP")
	p.FileTypes = []string{"pdf", "jpeg"}
	p.IgnoreRE = []*regexp.Regexp{regexp.MustCompile(`\.tmp$`)}
	p.Location = time.FixedZone("CET", 3600) // already January there
	p.Ingest = config.Ingest{Enabled: true, Source: r.source, DoneSubdir: "_ingested", MaxFilesPerScan: 50, HeartbeatInterval: config.Duration(5 * time.Minute)}
	r.a = New(Options{Loaded: &config.Loaded{Policy: p}, Version: "v", Clock: r.clk, Call: r.call, Trash: r.trash, Lstat: func(path string) (fsx.Info, error) {
		info, err := fsx.Lstat(path)
		if err == nil && r.lstat != nil {
			return r.lstat(path, info)
		}
		return info, err
	}})
	return r
}

func (r *rig) call(_ context.Context, cmd string, args any) (json.RawMessage, error) {
	if hb, ok := args.(control.IngestHeartbeatArgs); ok {
		r.beats = append(r.beats, hb)
	} else {
		b, _ := json.Marshal(args)
		r.calls = append(r.calls, cmd+" "+string(b))
	}
	if err := r.fail[cmd]; err != nil {
		return nil, err
	}
	var res any
	switch cmd {
	case "ingest_hello":
		in := r.a.p.Ingest
		res = control.IngestHelloResult{Open: r.open, Config: control.IngestConfig{Inbox: r.inbox, Source: in.Source, DoneSubdir: in.DoneSubdir}}
		r.open = nil
	case "ingest_intent":
		a := args.(control.IngestIntentArgs)
		if r.onIntent != nil {
			r.onIntent(a)
		}
		r.seq++
		res = control.IngestIntentResult{Accepted: true, IntentSeq: r.seq, Known: r.known[a.FileID]}
	case "ingest_heartbeat":
		res = control.IngestHeartbeatResult{Discard: r.discard}
	}
	b, _ := json.Marshal(res)
	return b, nil
}

func (r *rig) upload(name, content string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.source, name), []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) round() { r.a.Round(context.Background()) }

// settle sees the files, waits until they are stable and runs again.
func (r *rig) settle() { r.round(); r.clk.Advance(61 * time.Second); r.round() }

func tree(dir string) string {
	var out []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, " ")
}

func (r *rig) want(source, inbox string) {
	r.t.Helper()
	if got := tree(r.source); got != source {
		r.t.Errorf("upload folder: %q, want %q", got, source)
	}
	if got := tree(r.inbox); got != inbox {
		r.t.Errorf("inbox: %q, want %q", got, inbox)
	}
}

// results are the ingest_result calls.
func (r *rig) results() []control.IngestResultArgs {
	var out []control.IngestResultArgs
	for _, c := range r.calls {
		if s, ok := strings.CutPrefix(c, "ingest_result "); ok {
			var a control.IngestResultArgs
			json.Unmarshal([]byte(s), &a)
			out = append(out, a)
		}
	}
	return out
}

func (r *rig) wantResult(want ...control.IngestResultArgs) {
	r.t.Helper()
	if got := r.results(); fmt.Sprint(got) != fmt.Sprint(want) {
		r.t.Errorf("results: %+v\nwant     %+v", got, want)
	}
}

func (r *rig) count(prefix string) int {
	n := 0
	for _, c := range r.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func TestIngestFile(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	r.onIntent = func(a control.IngestIntentArgs) { // I7: nothing has happened before the intent
		r.want("a.pdf", "")
		if a.FileID != sum(pdf) || a.Size != int64(len(pdf)) || a.SrcName != "a.pdf" || a.DstName != "a.pdf" {
			t.Errorf("intent %+v", a)
		}
	}
	r.round()
	r.want("a.pdf", "") // not stable yet
	r.clk.Advance(61 * time.Second)
	r.round()
	r.want("_ingested/2027-01/a.pdf", "a.pdf")
	r.wantResult(control.IngestResultArgs{IntentSeq: 1, Status: "ok", DstName: "a.pdf", DonePath: "_ingested/2027-01/a.pdf"})
	fi, err := os.Stat(filepath.Join(r.inbox, "a.pdf"))
	if b, _ := os.ReadFile(filepath.Join(r.inbox, "a.pdf")); err != nil || string(b) != pdf || fi.Mode().Perm()&0o040 == 0 {
		t.Errorf("inbox copy: %q %v %v", b, fi, err)
	}

	n := len(r.calls)
	r.clk.Advance(time.Hour)
	r.round()
	if len(r.calls) != n {
		t.Errorf("_ingested is scanned: %v", r.calls[n:])
	}
}

func TestNamesAndCollisions(t *testing.T) {
	r := newRig(t)
	os.WriteFile(filepath.Join(r.inbox, "a.pdf"), []byte("other"), 0o640)
	os.MkdirAll(filepath.Join(r.source, "_ingested/2027-01"), 0o755)
	r.upload("_ingested/2027-01/a.pdf", "earlier")
	r.upload("a.pdf", pdf)
	r.upload("Müller\\1.pdf", pdf+"%%EOF") // decomposed umlaut, backslash
	r.settle()
	if b, _ := os.ReadFile(filepath.Join(r.inbox, "a.pdf")); string(b) != "other" {
		t.Error("an inbox file was replaced (I2)")
	}
	if b, _ := os.ReadFile(filepath.Join(r.source, "_ingested/2027-01/a.pdf")); string(b) != "earlier" {
		t.Error("an earlier original was replaced (I2)")
	}
	if b, _ := os.ReadFile(filepath.Join(r.source, "_ingested/2027-01/a (2).pdf")); string(b) != pdf {
		t.Error("the second original has no suffix")
	}
	names := tree(r.inbox)
	if !strings.Contains(names, sum(pdf)[:8]+"_a.pdf") || !strings.Contains(names, "Müller_1.pdf") {
		t.Errorf("inbox: %q", names)
	}
}

func TestNothingToTake(t *testing.T) {
	r := newRig(t)
	r.upload("notes.txt", "x")
	r.upload("big.pdf", strings.Repeat("x", 1<<20+1))
	r.upload("half.pdf", "%PDF-1.4 still loading")
	r.upload("x.tmp", "x")
	r.upload(".DS_Store", "x")
	r.upload(".later.pdf.icloud", "x")
	r.upload("twin.pdf", pdf)
	os.Link(filepath.Join(r.source, "twin.pdf"), filepath.Join(r.source, "twin2.pdf"))
	os.Symlink(filepath.Join(r.source, "big.pdf"), filepath.Join(r.source, "link.pdf"))
	os.Mkdir(filepath.Join(r.source, "folder"), 0o755)
	r.upload("folder/in.pdf", pdf)
	before := tree(r.source)
	r.settle()
	r.clk.Advance(10 * time.Minute)
	r.round()
	r.want(before, "")
	if r.count("ingest_intent") != 0 || r.count("ingest_deferred") != 3 {
		t.Errorf("calls: %v", r.calls)
	}
	for _, c := range []string{`{"src_name":"notes.txt","reason":"unsupported"}`, `{"src_name":"big.pdf","reason":"too_large"}`, `{"src_name":"half.pdf","reason":"not_stable"}`} {
		if r.count("ingest_deferred "+c) != 1 {
			t.Errorf("missing or repeated: %s", c)
		}
	}
	if hb := r.beats[len(r.beats)-1]; hb.NotDownloaded != 1 || hb.Pending != 1 {
		t.Errorf("heartbeat %+v", hb)
	}
}

func TestDataless(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	dataless := true
	r.lstat = func(p string, i fsx.Info) (fsx.Info, error) {
		i.Dataless = dataless && filepath.Base(p) == "a.pdf"
		return i, nil
	}
	r.settle()
	r.settle()
	r.want("a.pdf", "")
	if r.count("ingest_deferred") != 1 || r.count("ingest_intent") != 0 || r.beats[0].NotDownloaded != 1 {
		t.Errorf("calls: %v, beats %v", r.calls, r.beats)
	}
	dataless = false // downloaded
	r.settle()
	r.want("_ingested/2027-01/a.pdf", "a.pdf")
}

func TestRefusedAndUnreachable(t *testing.T) {
	for name, err := range map[string]error{"halted": control.Errorf(control.CodeHalted, "x"), "kill switch": control.Errorf(control.CodeKillSwitch, "x"),
		"unreachable": control.ErrUnreachable} {
		r := newRig(t)
		r.upload("a.pdf", pdf)
		r.upload("b.pdf", pdf)
		r.round()
		r.fail["ingest_intent"] = err
		r.clk.Advance(61 * time.Second)
		r.round()
		if r.count("ingest_intent") != 1 {
			t.Errorf("%s: the round goes on after the refusal: %v", name, r.calls)
		}
		r.fail["ingest_hello"] = err // as a real daemon in that state
		r.round()
		r.want("a.pdf b.pdf", "")
		if len(r.results()) != 0 {
			t.Errorf("%s: %v", name, r.calls)
		}
		r.fail = map[string]error{}
		r.round()
		r.want("_ingested/2027-01/a.pdf _ingested/2027-01/b.pdf", "a.pdf b.pdf")
	}
}

func TestBadRequestDoesNotBlockOthers(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	r.fail["ingest_intent"] = control.Errorf(control.CodeBadRequest, "x")
	r.settle()
	r.round()
	if r.count("ingest_intent") != 1 || r.count("ingest_hello") != 1 {
		t.Errorf("calls: %v", r.calls)
	}
}

func TestKnownIsNotCopied(t *testing.T) {
	r := newRig(t)
	r.known[sum(pdf)] = true
	r.upload("again.pdf", pdf)
	r.settle()
	r.want("_ingested/2027-01/again.pdf", "")
	r.wantResult(control.IngestResultArgs{IntentSeq: 1, Status: "duplicate_skipped", DonePath: "_ingested/2027-01/again.pdf"})
}

func TestChangedWhileCopying(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	r.onIntent = func(control.IngestIntentArgs) { r.upload("a.pdf", pdf+"more") }
	r.settle()
	r.onIntent = nil
	r.want("a.pdf", "") // own temp file removed, original kept
	r.wantResult(control.IngestResultArgs{IntentSeq: 1, Status: "content_changed"})
	r.settle()
	r.want("_ingested/2027-01/a.pdf", "a.pdf")
}

// A newer version that arrives after the copy is an upload of its own and must not vanish into
// _ingested without having been copied.
func TestNewVersionAfterCopy(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	done := false
	r.lstat = func(p string, i fsx.Info) (fsx.Info, error) {
		if _, err := os.Lstat(filepath.Join(r.inbox, "a.pdf")); err == nil && !done && p == filepath.Join(r.source, "a.pdf") {
			done = true
			r.upload("a.pdf", pdf+"v2")
			return fsx.Lstat(p)
		}
		return i, nil
	}
	r.settle()
	r.want("a.pdf", "a.pdf")
	r.wantResult(control.IngestResultArgs{IntentSeq: 1, Status: "ok", DstName: "a.pdf"})
	r.settle()
	r.want("_ingested/2027-01/a.pdf", sum(pdf + "v2")[:8]+"_a.pdf a.pdf")
}

func TestFailureBacksOff(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	for _, n := range []string{"a.pdf", sum(pdf)[:8] + "_a.pdf"} {
		os.WriteFile(filepath.Join(r.inbox, n), []byte("taken"), 0o640)
	}
	before := tree(r.inbox)
	r.settle()
	r.want("a.pdf", before)
	r.wantResult(control.IngestResultArgs{IntentSeq: 1, Status: "failed", Error: "name_exhausted"})
	r.clk.Advance(59 * time.Second)
	r.round()
	if r.count("ingest_intent") != 1 {
		t.Error("retried within the first backoff step")
	}
	os.Remove(filepath.Join(r.inbox, "a.pdf"))
	r.clk.Advance(2 * time.Second)
	r.round()
	if r.count("ingest_intent") != 2 || !strings.HasPrefix(tree(r.source), "_ingested/") {
		t.Errorf("not retried: %v", r.calls)
	}
}

func TestReconcile(t *testing.T) {
	r := newRig(t)
	temp := fsx.IngestTempPrefix + strings.Repeat("0", 26) + fsx.IngestTempSuffix
	os.WriteFile(filepath.Join(r.inbox, temp), []byte("half"), 0o640)
	os.WriteFile(filepath.Join(r.inbox, "mine.part"), []byte("user"), 0o640)
	os.WriteFile(filepath.Join(r.inbox, "x_copied.pdf"), []byte(pdf), 0o640) // copied under the collision name
	r.upload("copied.pdf", pdf)
	r.upload("open.pdf", pdf+"open")
	r.upload("dup.pdf", pdf+"dup")
	r.upload("replaced.pdf", pdf+"newer")
	in := func(seq int64, name, content string, dup, known bool) control.IngestOpen {
		return control.IngestOpen{IntentSeq: seq, SrcName: name, DstName: name, Size: int64(len(content)), FileID: sum(content), Duplicate: dup, Known: known}
	}
	r.open = []control.IngestOpen{in(1, "copied.pdf", pdf, false, false), in(2, "open.pdf", pdf+"open", false, false),
		in(3, "dup.pdf", pdf+"dup", true, true), in(4, "replaced.pdf", pdf+"older", false, true), in(5, "../inbox/mine.part", "user", false, true)}
	r.round()
	r.want("_ingested/2027-01/copied.pdf _ingested/2027-01/dup.pdf open.pdf replaced.pdf", "mine.part x_copied.pdf")
	r.wantResult(
		control.IngestResultArgs{IntentSeq: 1, Status: "recovered_ok", DstName: "copied.pdf", DonePath: "_ingested/2027-01/copied.pdf"},
		control.IngestResultArgs{IntentSeq: 2, Status: "recovered_not_copied"},
		control.IngestResultArgs{IntentSeq: 3, Status: "duplicate_skipped", DonePath: "_ingested/2027-01/dup.pdf"},
		control.IngestResultArgs{IntentSeq: 4, Status: "recovered_ok", DstName: "replaced.pdf"},
		control.IngestResultArgs{IntentSeq: 5, Status: "recovered_ok", DstName: "../inbox/mine.part"})
}

func TestKillSwitchStopsReconcile(t *testing.T) {
	r := newRig(t)
	os.WriteFile(r.a.p.Runtime.KillSwitchFile, nil, 0o640)
	temp := fsx.IngestTempPrefix + strings.Repeat("0", 26) + fsx.IngestTempSuffix
	os.WriteFile(filepath.Join(r.inbox, temp), nil, 0o640)
	r.upload("a.pdf", pdf)
	r.open = []control.IngestOpen{{IntentSeq: 1, SrcName: "a.pdf", DstName: "a.pdf", Size: int64(len(pdf)), FileID: sum(pdf), Known: true}}
	r.round()
	r.want("a.pdf", temp)
	if !r.a.needHello || len(r.results()) != 0 {
		t.Errorf("calls: %v", r.calls)
	}
}

func TestOneAgentPerFolder(t *testing.T) {
	r := newRig(t)
	r.upload("a.pdf", pdf)
	f, _ := os.Open(r.source)
	if err := lockDir(f); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if len(r.calls)+len(r.beats) != 0 {
		t.Errorf("works beside another agent: %v", r.calls)
	}
	f.Close()
	r.settle()
	r.want("_ingested/2027-01/a.pdf", "a.pdf")
}

func TestSourceGoneAndOtherFolders(t *testing.T) {
	r := newRig(t)
	moved := r.source + "2"
	os.Rename(r.source, moved)
	r.round()
	r.round()
	if r.count("ingest_hello") != 1 || r.count(`ingest_hello {"version":"v","source_ok":false}`) != 1 || len(r.beats) != 1 {
		t.Errorf("calls: %v %v", r.calls, r.beats)
	}
	os.Rename(moved, r.source)
	r.upload("a.pdf", pdf)
	r.settle()
	if r.count(`ingest_hello {"version":"v","source_ok":true}`) != 1 {
		t.Errorf("no new hello: %v", r.calls)
	}
	r.want("_ingested/2027-01/a.pdf", "a.pdf")

	r = newRig(t)
	r.upload("a.pdf", pdf)
	r.inbox = r.inbox + "-of-the-daemon"
	r.settle()
	if r.count("ingest_intent") != 0 || r.count("ingest_hello") != 1 || tree(r.source) != "a.pdf" {
		t.Errorf("works with other folders than the daemon: %v", r.calls)
	}
}

func TestExtensionsLikeExtract(t *testing.T) {
	for ext, typ := range extTypes {
		if !extract.ExtensionMatches("x."+ext, extract.FileType(typ)) {
			t.Errorf("%s is not %s for the daemon", ext, typ)
		}
	}
	long := strings.Repeat("a", 250) + ".pdf"
	if got := prefixed(sum("x"), long); len(got) > maxNameBytes || !strings.HasSuffix(got, ".pdf") {
		t.Errorf("prefixed: %q", got)
	}
}
