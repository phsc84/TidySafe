package pcapp

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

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
	dst := filepath.Join(t.TempDir(), "a.pdf")
	if err := SaveFile(dst, true, func(w io.Writer) error { _, err := io.WriteString(w, "content"); return err }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "content" {
		t.Errorf("%q", b)
	}
	if runtime.GOOS == "windows" {
		if b, err := os.ReadFile(dst + ":Zone.Identifier"); err != nil || !strings.Contains(string(b), "ZoneId=3") {
			t.Errorf("no mark: %q %v", b, err)
		}
	}
	lost := errors.New("lost")
	if err := SaveFile(dst, true, func(w io.Writer) error { io.WriteString(w, "ha"); return lost }); !errors.Is(err, lost) { //nolint:errcheck // half a file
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
