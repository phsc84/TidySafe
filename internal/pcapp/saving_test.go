package pcapp

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/wire"
)

func TestBelowArchive(t *testing.T) {
	for _, r := range []string{`M:\Archiv`, `M:\`, `M:`, `\\mac\Archiv`} {
		if !ArchiveRootOK(r) || BelowArchive(r, strings.TrimSuffix(r, `\`)+`\Rechnungen\2026\Müller & Co. (1).pdf`) != nil {
			t.Errorf("%q is a folder", r)
		}
	}
	for _, r := range []string{"", `\\?\M:\Archiv`, `\\.\pipe\x`, `\\server`, `\\server\`, "/Volumes/Archiv", `M:Archiv`, `M:\a\..\b`, `M:\NUL`, `1:\x`, `file:\\x\y`} {
		if ArchiveRootOK(r) {
			t.Errorf("%q is accepted", r)
		}
	}
	for _, p := range []string{`M:\Archiv`, `M:\Archiv\`, `M:\Archiv\..\x.pdf`, `M:\Archivx\a.pdf`, `N:\Archiv\a.pdf`, `\\evil\share\a.pdf`, `M:\Archiv\a.pdf:stream`,
		`M:\Archiv\\evil\a.pdf`, `M:\Archiv\con.pdf`, `M:\Archiv\lpt1`, `M:\Archiv\a/b.pdf`, `M:\Archiv\a.pdf.`, `M:\Archiv\a .\b`, "M:\\Archiv\\a\x00.pdf", `\\?\M:\Archiv\a.pdf`, `M:\Archiv\a*.pdf`} {
		if BelowArchive(`M:\Archiv`, p) == nil {
			t.Errorf("%q is opened", p)
		}
	}
}

func FuzzBelowArchive(f *testing.F) {
	f.Add(`M:\Archiv\a.pdf`)
	f.Add(`M:\Archiv\..\a.pdf`)
	f.Fuzz(func(t *testing.T, p string) {
		if BelowArchive(`M:\Archiv`, p) != nil {
			return
		}
		if !strings.EqualFold(p[:10], `M:\Archiv\`) || strings.Contains(p+`\`, `\..\`) || strings.ContainsAny(p[2:], `:/*?`) {
			t.Errorf("%q", p)
		}
	})
}

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{"a.pdf": "a.pdf", `..\..\x.pdf`: ".._.._x.pdf", "": "document", "con.pdf": "_con.pdf", "a:b?.pdf": "a_b_.pdf",
		"x. . ": "x", "a\u202efdp.exe": "afdp.exe", "scan LI78 •••• 3456.pdf": "scan LI78 •••• 3456.pdf"} {
		if got := FileName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := FileName(strings.Repeat("ä", 400) + ".pdf"); len([]rune(got)) != 150 || !strings.HasSuffix(got, ".pdf") {
		t.Error(got)
	}
}

func TestSaveFile(t *testing.T) {
	changed := time.Date(2024, 3, 5, 9, 30, 0, 0, time.UTC)
	dst := filepath.Join(t.TempDir(), "a.pdf")
	if err := SaveFile(dst, true, func(w io.Writer) (time.Time, error) { _, err := io.WriteString(w, "content"); return changed, err }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "content" {
		t.Errorf("%q", b)
	}
	if fi, err := os.Stat(dst); err != nil || !fi.ModTime().Equal(changed) { // C235
		t.Errorf("the file has another time: %v %v", fi.ModTime(), err)
	}
	if runtime.GOOS == "windows" {
		if b, err := os.ReadFile(dst + ":Zone.Identifier"); err != nil || !strings.Contains(string(b), "ZoneId=3") {
			t.Errorf("no mark: %q %v", b, err)
		}
	}
	lost := errors.New("lost")
	if err := SaveFile(dst, true, func(w io.Writer) (time.Time, error) { io.WriteString(w, "ha"); return time.Time{}, lost }); !errors.Is(err, lost) { //nolint:errcheck // half a file
		t.Error(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "content" {
		t.Error("the old file is gone")
	}
	if l, _ := os.ReadDir(filepath.Dir(dst)); len(l) != 1 {
		t.Errorf("%v", l)
	}
}

func TestCleanSection(t *testing.T) {
	s := wire.Settings{Sections: []wire.Section{{Title: "a\nb", Rows: []wire.Fact{{Name: "x\ny", Text: "pdf\njpeg\u202e\x07"}}}}}
	Clean(&s)
	if r := s.Sections[0].Rows[0]; r.Text != "pdf\njpeg" || r.Name != "x y" || s.Sections[0].Title != "a b" {
		t.Errorf("%+v", s)
	}
}

// A document moved back to Downloads replaces nothing, and only the right content stays (C143).
func TestSaveNew(t *testing.T) {
	dir := t.TempDir()
	const sum = "ed7002b439e9ac845f22357d822bac1444730fbdb6016d3ec9432297b9ec9f73" // "content"
	write := func(s string) Source {
		return func(w io.Writer) (time.Time, error) { _, err := io.WriteString(w, s); return time.Time{}, err }
	}
	for _, want := range []string{"a.b.pdf", "a.b (2).pdf", "a.b (3).pdf"} {
		dst, err := SaveNew(dir, "a.b.pdf", sum, write("content"))
		if b, rerr := os.ReadFile(dst); err != nil || rerr != nil || filepath.Base(dst) != want || string(b) != "content" {
			t.Fatalf("%s: %s %v %v %q", want, dst, err, rerr, b)
		}
	}
	if _, err := SaveNew(dir, "x.pdf", sum, write("conten")); !errors.Is(err, ErrContent) {
		t.Errorf("half a document: %v", err)
	}
	if _, err := SaveNew(dir, "x.pdf", sum, func(io.Writer) (time.Time, error) { return time.Time{}, io.ErrUnexpectedEOF }); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("broken off: %v", err)
	}
	if _, err := SaveNew(filepath.Join(dir, "missing"), "x.pdf", sum, write("content")); err == nil {
		t.Error("a folder that does not exist")
	}
	if e, _ := os.ReadDir(dir); len(e) != 3 {
		t.Errorf("left behind: %v", e)
	}
}

// The folder for documents moved back is kept in config.json, and only a full path counts (C231).
func TestMoveBackFolder(t *testing.T) {
	cfg := validConfig(t)
	a := &App{Files: Files{Dir: t.TempDir()}, Cfg: cfg}
	for _, p := range []string{`C:\Users\me\iCloudDrive\Downloads`, `D:\`, `\\server\share`, ""} {
		if err := a.SetMoveBackFolder(p); err != nil {
			t.Errorf("%q: %v", p, err)
		}
		if c, err := LoadConfig(a.Files.Config()); err != nil || c.MoveBackFolder != p || a.Settings().MoveBackFolder != p {
			t.Errorf("%q: %q %v", p, c.MoveBackFolder, err)
		}
	}
	for _, p := range []string{"D:", "Downloads", `D:Downloads`, `C:\a\..\b`, `\\?\C:\a`} {
		if err := a.SetMoveBackFolder(p); !errors.Is(err, ErrPath) || a.Settings().MoveBackFolder != "" {
			t.Errorf("%q: %v", p, err)
		}
		c := cfg
		c.MoveBackFolder = p
		var bad *ConfigError
		if err := c.Validate(); !errors.As(err, &bad) || bad.Key != "move_back_folder" {
			t.Errorf("%q in config.json: %v", p, err)
		}
	}
}

// The settings of this PC count at once, are kept, and the window hears of each change (C232).
func TestSettingsOfThisPC(t *testing.T) {
	a := &App{Files: Files{Dir: t.TempDir()}, Cfg: validConfig(t)}
	told := 0
	a.Watch(func() { told++ })
	for _, err := range []error{a.SetInterval(PollEvery, 30), a.SetInterval(SummaryEvery, 0), a.SetInterval(OfflineAfter, 3600),
		a.SetShowNotifications(false), a.SetOpenAtLogon(false), a.SetArchiveFolder(`\\nas\Archiv`), a.SetArchiveFolder("")} {
		if err != nil {
			t.Error(err)
		}
	}
	c, err := LoadConfig(a.Files.Config())
	if err != nil || c != a.Settings() || told != 7 || c.PollIntervalSeconds != 30 || c.NotifyMinIntervalSeconds != 0 ||
		c.OfflineNotifyAfterSeconds != 3600 || c.ShowNotifications || c.OpenAtLogon || c.ArchiveFolder != "" {
		t.Errorf("%+v %v, told %d times", c, err, told)
	}
	for i, n := range map[Interval]int{PollEvery: 4, SummaryEvery: -1, OfflineAfter: 86401} {
		var bad *ConfigError
		if err := a.SetInterval(i, n); !errors.As(err, &bad) || a.Settings() != c {
			t.Errorf("%d: %v", n, err)
		}
	}
}

// A config.json that could not be read is not replaced by defaults (C232).
func TestSettingsNotRead(t *testing.T) {
	a := &App{Files: Files{Dir: t.TempDir()}, Cfg: DefaultConfig(), DataErr: errors.New("damaged")}
	if err := os.WriteFile(a.Files.Config(), []byte("{damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.SetShowNotifications(false); !errors.Is(err, ErrNotRead) || !a.Settings().ShowNotifications {
		t.Error(err)
	}
	if b, _ := os.ReadFile(a.Files.Config()); string(b) != "{damaged" {
		t.Errorf("%q", b)
	}
}
