package pcapp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
)

// ErrPath is a path of the Mac that is not opened (SPEC-gui §18.7).
var ErrPath = errors.New("this is not a path below the archive folder")

// device names Windows keeps for itself, with any extension.
func isDevice(name string) bool {
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	base = strings.TrimRight(base, " ")
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	r := []rune(base)
	return len(r) == 4 && (string(r[:3]) == "COM" || string(r[:3]) == "LPT") && strings.ContainsRune("0123456789¹²³", r[3])
}

func badInName(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || strings.ContainsRune(`<>:"/\|?*`, r)
}

func segmentsOK(path string) bool {
	for _, s := range strings.Split(path, `\`) {
		if s == "" || strings.ContainsFunc(s, badInName) || strings.TrimRight(s, ". ") != s || isDevice(s) {
			return false // also . and ..
		}
	}
	return true
}

// ArchiveRootOK reports whether root can be the folder of the archive on this PC: M:\Archive, M:\ or
// \\server\share. The user is asked before one is used for the first time.
func ArchiveRootOK(root string) bool {
	if rest, ok := strings.CutPrefix(root, `\\`); ok {
		rest = strings.TrimSuffix(rest, `\`)
		return strings.Contains(rest, `\`) && segmentsOK(rest)
	}
	if len(root) < 2 || root[1] != ':' || root[0]|0x20 < 'a' || root[0]|0x20 > 'z' {
		return false
	}
	rest := strings.TrimSuffix(root[2:], `\`)
	return rest == "" || rest[0] == '\\' && segmentsOK(rest[1:])
}

// BelowArchive checks that full is a path below root that can be shown in Explorer: nothing that leads
// out of it, no other drive, stream or device.
func BelowArchive(root, full string) error {
	if !ArchiveRootOK(root) {
		return ErrPath
	}
	base := strings.TrimSuffix(root, `\`) + `\`
	if len(full) <= len(base) || !strings.EqualFold(full[:len(base)], base) || !segmentsOK(full[len(base):]) {
		return ErrPath
	}
	return nil
}

// ArchiveFolder is the folder of the archive the user has agreed to, "" for none.
func (a *App) ArchiveFolder() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Cfg.ArchiveFolder
}

// SetArchiveFolder keeps it.
func (a *App) SetArchiveFolder(root string) error {
	if !ArchiveRootOK(root) {
		return ErrPath
	}
	return a.updateConfig(func(c *Config) { c.ArchiveFolder = root })
}

// moveBackOK reports whether path is a full path; M: alone would mean the current folder of that drive.
func moveBackOK(path string) bool { return ArchiveRootOK(path) && len(path) > len("M:") }

// MoveBackFolder is the folder the user has chosen for documents moved back, "" for Downloads (C231).
func (a *App) MoveBackFolder() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Cfg.MoveBackFolder
}

// SetMoveBackFolder keeps it; "" goes back to Downloads.
func (a *App) SetMoveBackFolder(path string) error {
	if path != "" && !moveBackOK(path) {
		return ErrPath
	}
	return a.updateConfig(func(c *Config) { c.MoveBackFolder = path })
}

// FileName makes a name from the Mac usable for a new file on this PC.
func FileName(name string) string {
	s := strings.Map(func(r rune) rune {
		if badInName(r) {
			return '_'
		}
		return r
	}, CleanText(name))
	if r := []rune(s); len(r) > 150 { // the extension stays
		ext := []rune(filepath.Ext(s))
		if len(ext) > 10 {
			ext = nil
		}
		s = string(r[:150-len(ext)]) + string(ext)
	}
	s = strings.TrimRight(strings.TrimSpace(s), ". ")
	if s == "" {
		return "document"
	}
	if isDevice(s) {
		return "_" + s
	}
	return s
}

// ErrContent says that what arrived is not the document the Mac named.
var ErrContent = errors.New("the content is not the expected document")

// SaveNew saves a document under name in dir, or as "name (2)" … if that is taken; it replaces nothing.
// The content must have the SHA-256 sum, otherwise nothing is left behind. It returns the path.
func SaveNew(dir, name, sum string, get func(io.Writer) error) (string, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 1; n <= 99; n++ {
		dst := filepath.Join(dir, name)
		if n > 1 {
			dst = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, n, ext))
		}
		f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // keeps the name; SaveFile replaces this empty file
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		f.Close()
		h := sha256.New()
		err = SaveFile(dst, true, func(w io.Writer) error {
			if err := get(io.MultiWriter(w, h)); err != nil {
				return err
			}
			if hex.EncodeToString(h.Sum(nil)) != sum {
				return ErrContent
			}
			return nil
		})
		if err != nil {
			os.Remove(dst) // still the empty file
			return "", err
		}
		return dst, nil
	}
	return "", fs.ErrExist
}

// SaveFile writes what get gives into dst: into a temporary file beside it that is renamed at the end,
// so dst is never half a file. untrusted gives it the mark of a file from the Internet, so that other
// programs open it protected.
func SaveFile(dst string, untrusted bool, get func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(dst), ".tidysafe-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err = get(f); err == nil {
		err = f.Sync() // the Mac may give up its copy next
	}
	if err = errors.Join(err, f.Close()); err == nil && untrusted && runtime.GOOS == "windows" {
		// A drive without streams (FAT) cannot keep the mark.
		os.WriteFile(tmp+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o600) //nolint:errcheck // see above
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
