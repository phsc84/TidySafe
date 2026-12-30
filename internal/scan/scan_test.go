package scan

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/fsx"
)

var t0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

func TestTracker(t *testing.T) {
	tr := NewTracker(30 * time.Second)
	a := fsx.Identity{Dev: 1, Ino: 2, Size: 10, MTimeNs: 100}
	if tr.Observe("a.pdf", a, t0) {
		t.Error("stable at first sight")
	}
	if tr.Observe("a.pdf", a, t0.Add(29*time.Second)) {
		t.Error("stable before stable_after")
	}
	if !tr.Observe("a.pdf", a, t0.Add(30*time.Second)) {
		t.Error("not stable after stable_after")
	}
	grown := a
	grown.Size = 20 // still being copied
	if tr.Observe("a.pdf", grown, t0.Add(31*time.Second)) {
		t.Error("a changed identity must restart the wait")
	}
	if !tr.Observe("a.pdf", grown, t0.Add(61*time.Second)) {
		t.Error("not stable 30 s after the change")
	}
	tr.Forget("a.pdf")
	if tr.Observe("a.pdf", grown, t0.Add(62*time.Second)) {
		t.Error("Forget did not reset")
	}
	tr.Observe("b.pdf", a, t0)
	tr.Retain([]Entry{{Name: "b.pdf"}})
	if _, ok := tr.m["a.pdf"]; ok {
		t.Error("Retain kept a file that left the inbox")
	}
	if !NewTracker(0).Observe("x", a, t0) {
		t.Error("stable_after 0 must be stable at once")
	}
}

// A file whose writer has checked it does not wait, unless it is another one by then (C226).
func TestTrackerTrust(t *testing.T) {
	tr, now := NewTracker(30*time.Second), time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	id := fsx.Identity{Ino: 1, Size: 10}
	tr.Trust("a.pdf", id)
	tr.Trust("b.pdf", id)
	if !tr.Observe("a.pdf", id, now) {
		t.Error("a trusted file waits")
	}
	if tr.Observe("b.pdf", fsx.Identity{Ino: 1, Size: 11}, now) {
		t.Error("a changed file does not wait")
	}
}

func TestSkipLog(t *testing.T) {
	s := NewSkipLog()
	l1 := Skip{Name: ".DS_Store", Reason: ReasonIgnored, Identity: fsx.Identity{Ino: 1}}
	l2 := Skip{Name: "link.pdf", Reason: ReasonSymlink, Identity: fsx.Identity{Ino: 2}}
	if got := s.New([]Skip{l1, l2}); len(got) != 2 {
		t.Errorf("first scan: %v", got)
	}
	if got := s.New([]Skip{l1, l2}); len(got) != 0 {
		t.Errorf("second scan logs again: %v", got)
	}
	changed := l2
	changed.Identity.Ino = 3 // replaced by another link: new identity
	if got := s.New([]Skip{l1, changed}); len(got) != 1 || got[0] != changed {
		t.Errorf("changed identity: %v", got)
	}
	s.New(nil) // both left the inbox
	if got := s.New([]Skip{l1}); len(got) != 1 {
		t.Errorf("an entry that comes back is logged again: %v", got)
	}
}

func TestPDFComplete(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(content), 0o600)
		return p
	}
	big := "%PDF-1.7\n" + strings.Repeat("x", 5000)
	for name, tc := range map[string]struct {
		content string
		want    bool
	}{
		"complete.pdf":  {big + "\n%%EOF\n", true},
		"truncated.pdf": {big, false},
		"eof-early.PDF": {"%%EOF" + big, false}, // only the tail counts
		"small.pdf":     {"%PDF-1.4 %%EOF", true},
		"photo.jpg":     {"no trailer needed", true},
	} {
		got, err := PDFComplete(write(name, tc.content))
		if err != nil || got != tc.want {
			t.Errorf("%s: %v %v, want %v", name, got, err, tc.want)
		}
	}
}

func TestList(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("identity needs macOS (SPEC D7); run on the Mac")
	}
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(dir, "b.pdf"), []byte("b"), 0o600)
	os.WriteFile(filepath.Join(dir, "a.pdf"), []byte("a"), 0o600)
	os.WriteFile(filepath.Join(dir, ".DS_Store"), nil, 0o600)
	os.WriteFile(filepath.Join(dir, "scan.pdf.part"), nil, 0o600)
	os.Symlink(filepath.Join(dir, "a.pdf"), filepath.Join(dir, "link.pdf"))
	os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	os.WriteFile(filepath.Join(dir, "c.pdf"), []byte("c"), 0o600)
	os.Link(filepath.Join(dir, "c.pdf"), filepath.Join(dir, "d.pdf"))
	ignore := []*regexp.Regexp{regexp.MustCompile(`^\.`), regexp.MustCompile(`\.(part|tmp|crdownload)$`)}
	l, err := List(dir, ignore)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, f := range l.Files {
		files = append(files, f.Name)
	}
	if strings.Join(files, ",") != "a.pdf,b.pdf" {
		t.Errorf("files = %v (sorted; hard-linked c/d excluded)", files)
	}
	got := map[string]string{}
	for _, s := range l.Skips {
		got[s.Name] = s.Reason
	}
	want := map[string]string{".DS_Store": ReasonIgnored, "scan.pdf.part": ReasonIgnored, "link.pdf": ReasonSymlink,
		"sub": ReasonNotRegular, "c.pdf": ReasonHardlink, "d.pdf": ReasonHardlink}
	for name, reason := range want {
		if got[name] != reason {
			t.Errorf("%s: %q, want %q", name, got[name], reason)
		}
	}
	if _, err := List(filepath.Join(dir, "missing"), nil); err == nil {
		t.Error("missing inbox accepted")
	}
}

func TestListOmitsIngestTemp(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("file identities need macOS (SPEC D7)")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, fsx.IngestTempPrefix+strings.Repeat("0", 26)+fsx.IngestTempSuffix), []byte("half"), 0o640)
	l, err := List(dir, nil)
	if err != nil || len(l.Files)+len(l.Skips) != 0 {
		t.Errorf("a temp file of the ingest agent is listed: %+v %v", l, err)
	}
}
