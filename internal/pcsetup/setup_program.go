package pcsetup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Setup: the program itself, its folder and its place in Windows (§20.3).

// --- Step 1: install or update the program ---

// program shows the first page and copies this program, unless it is the installed one.
func (r *setupRun) program(ctx context.Context) error {
	e := r.e
	same := samePath(e.Self, e.exe()) || sameFile(e.Self, e.exe())
	_, cerr := os.Stat(e.Files.Config())
	fresh := errors.Is(cerr, os.ErrNotExist)
	if same && !fresh || r.changed { // changed: a second try
		if r.copied {
			e.track.did(stepProgram)
		}
		return nil
	}
	page := ChoicePage{Title: "Install TidySafe on this PC", Primary: 1, Cancel: -1, Buttons: []string{"Cancel", "Install"}, Blocks: []Block{
		{Text: "TidySafe files your documents on the Mac. This app shows you what it does and asks when a document is not clear."},
		{Kind: BlockFact, Name: "Program", Text: e.ProgramDir},
		{Kind: BlockFact, Name: "Settings", Text: e.Files.Dir},
		{Kind: BlockFact, Name: "Version", Text: e.versionText(e.Version)},
		{Text: "Install copies the program there; Windows asks for the permission of an administrator for that. Then setup connects this PC with your Mac and installs TidySafe on the Mac."}}}
	if !fresh {
		page.Title, page.Buttons[1] = "Update TidySafe on this PC", "Update"
		page.Blocks = page.Blocks[1:3:3] // Program and Settings
		if v := e.installedVersion(); v != "" {
			page.Blocks = append(page.Blocks, Block{Kind: BlockFact, Name: "Current version", Text: v})
		}
		page.Blocks = append(page.Blocks, Block{Kind: BlockFact, Name: "New version", Text: e.versionText(e.Version)},
			Block{Text: "Update replaces the program; Windows asks for the permission of an administrator for that. TidySafe is closed meanwhile and starts again afterwards. Your settings stay as they are."})
	}
	if i, err := e.UI.Choose(ctx, page); err != nil || i != 1 {
		return errors.Join(ErrCancelled, err)
	}
	r.changed = true
	if same {
		return nil
	}
	e.track.Begin(stepProgram)
	if e.Sys.InstanceRunning() && !r.closeApp() {
		r.changed = false
		a, err := e.UI.Result(ctx, ResultPage{Kind: ResultUnchanged, Title: "TidySafe is still open", Again: "Try again",
			Text: []string{"The program can only be replaced when TidySafe is closed. Choose Quit in its menu in the tray, then try again."}})
		return again(a == ActionAgain, err)
	}
	if err := e.Sys.InstallProgram(); err != nil {
		r.changed = false
		if errors.Is(err, ErrNoAdmin) {
			a, err := e.UI.Result(ctx, ResultPage{Kind: ResultUnchanged, Title: "Windows did not get your permission", Again: "Try again",
				Text: []string{"The program folder can only be changed with the permission of an administrator. Nothing was changed. Try again and choose Yes when Windows asks."}})
			return again(a == ActionAgain, err)
		}
		return r.failed(ctx, "The program could not be copied", sentence(err.Error()))
	}
	r.copied = true
	e.track.End()
	return nil
}

// closeApp asks the running app to quit and waits for it.
func (r *setupRun) closeApp() bool {
	r.quit = r.e.quitApp()
	return r.quit
}

func (e *Env) quitApp() bool {
	e.Sys.AskQuit()
	timeout := e.QuitTimeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	return e.Sys.WaitGone(timeout)
}

func sameFile(a, b string) bool {
	x, err1 := os.ReadFile(a)
	y, err2 := os.ReadFile(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

func samePath(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return strings.EqualFold(a, b)
	}
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}

// copyFile copies through a temp file and a rename; the rename is retried for a few seconds,
// because a program that has just quit may still hold its file.
func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".new"
	if err := os.WriteFile(tmp, b, 0o755); err != nil {
		return err
	}
	for i := 0; ; i++ {
		err = os.Rename(tmp, dst)
		if err == nil || i >= 25 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// --- Step 9: integration ---

// notified: Windows took the test notification.
func (e *Env) integrate() (notes []string, notified bool, err error) {
	exe := e.exe()
	run := `"` + exe + `" run --logon`
	if e.Sys.RunEntry() != run {
		if err := e.Sys.SetRunEntry(run); err != nil {
			return nil, false, fmt.Errorf("the start at logon: %w", err)
		}
	}
	if command := `"` + exe + `" open --note`; e.Sys.ProtocolCommand(pcapp.ProtocolOpen) != command {
		if err := e.Sys.SetProtocol(pcapp.ProtocolOpen, command, `"`+exe+`",0`); err != nil {
			return nil, false, fmt.Errorf("the link %s: %w", pcapp.ProtocolOpen, err)
		}
	}
	var size uint32
	if fi, err := os.Stat(exe); err == nil {
		size = uint32(fi.Size() / 1024)
	}
	if err := e.Sys.SetAppEntry(AppEntry{Version: e.versionText(e.Version), Icon: exe, Folder: e.ProgramDir, Uninstall: `"` + exe + `" uninstall`, SizeKB: size}); err != nil {
		return nil, false, fmt.Errorf("the entry in the list of installed apps: %w", err)
	}
	desktop, programs, err := e.Sys.Folders()
	if err != nil {
		return nil, false, err
	}
	changed := []string{exe}
	for _, dir := range []string{desktop, programs} {
		lnk := filepath.Join(dir, pcapp.ShortcutName)
		// Written each time, so a moved or changed shortcut is repaired. The Start menu one carries
		// the app ID and the toast activator ID that toasts need (§20.7.4, C79).
		if err := e.Sys.CreateShortcut(lnk, exe, "open", "TidySafe: documents filed on the Mac", dir == programs); err != nil {
			return nil, false, fmt.Errorf("the shortcut %s: %w", lnk, err)
		}
		changed = append(changed, lnk)
	}
	// Without it, Windows can go on showing the icon of the version before.
	e.Sys.RefreshIcons(changed...)
	_, nerr := e.Sys.TestNotify()
	if nerr != nil {
		notes = append(notes, "Windows shows no notifications of TidySafe. Switch them on under Settings, System, Notifications. Windows says: "+sentence(nerr.Error()))
	}
	return notes, nerr == nil, nil
}
