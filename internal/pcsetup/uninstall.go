package pcsetup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Uninstall removes the app from this PC (§20.3), in the maintenance window; removeData ticks the box
// (--remove-data).
func Uninstall(ctx context.Context, e *Env, removeData bool) error {
	const data = "data"
	page := FormPage{Title: "Remove TidySafe from this PC", Button: "Uninstall", Careful: true,
		Text: "TidySafe on the Mac and your documents stay as they are. Windows asks for the permission of an administrator to delete the program.",
		Blocks: []Block{{Text: "This removes the program, its shortcuts, its link, the start at logon and its notifications."},
			{Text: "Without the check mark below, the settings and keys stay, and a new installation connects without questions. The file anchors.log stays in any case: it proves that the journal on the Mac was not changed."},
			{Kind: BlockFact, Name: "Settings", Text: e.Files.Dir}},
		Fields: []FormField{{ID: data, Label: "Also delete the settings and keys of this PC", Box: true}}}
	if removeData {
		page.Fields[0].Value = "yes"
	}
	v, err := e.UI.Form(ctx, page)
	if err != nil {
		return ended(err)
	}
	for {
		p := e.UI.Progress(ProgressPage{Title: "Removing TidySafe", Steps: []InstallStep{{"remove", "Remove the program"}}})
		p.Begin("remove")
		if err = e.uninstall(v[data] == "yes"); err == nil {
			p.Done()
			break
		}
		p.Fail()
		a, rerr := e.UI.Result(ctx, ResultPage{Kind: ResultIncomplete, Title: "TidySafe is not removed completely", Again: "Try again",
			Text: append([]string{"This is left:"}, strings.Split(err.Error(), "\n")...)})
		if rerr != nil || a != ActionAgain {
			return ended(rerr)
		}
	}
	text := "The settings and keys are still in " + e.Files.Dir + "."
	if v[data] == "yes" {
		text = "The settings and keys are deleted. Only anchors.log is left in " + e.Files.Dir + "."
	}
	_, err = e.UI.Result(ctx, ResultPage{Kind: ResultDone, Title: "TidySafe is removed from this PC", Text: []string{text,
		"One thing is left to do on the Mac: this PC may still connect there. INSTALL-MAC.md, Part E, says how to take that away."}})
	return ended(err)
}

// uninstall removes Run entry, protocols, shortcuts and program; with removeData also key, token,
// configuration, state, app.log and what an earlier version left of its browser window. anchors.log and the data folder holding it
// are always kept. It can be run again after an error.
func (e *Env) uninstall(removeData bool) error {
	if e.Sys.InstanceRunning() && !e.quitApp() {
		return errors.New("TidySafe is still open. Choose Quit in its menu in the tray, then try again")
	}
	// The program first: without the permission everything stays as it is.
	var errs []error
	if exists(e.ProgramDir) {
		switch err := e.Sys.RemoveProgram(); {
		case errors.Is(err, ErrNoAdmin):
			return errors.New("the program and everything that belongs to it: Windows did not get the permission to delete the program. Try again and choose Yes when Windows asks")
		case err != nil:
			errs = append(errs, fmt.Errorf("the program in %s: %w", e.ProgramDir, err))
		}
	}
	if err := e.deleteOld(); err != nil {
		errs = append(errs, fmt.Errorf("an earlier copy of the program in %s: %w", e.OldProgramDir, err))
	}
	// Before the shortcuts go: the notification center finds TidySafe by its app ID (§20.7.4).
	e.Sys.ClearNotifications() //nolint:errcheck // they go away by themselves
	errs = append(errs, e.Sys.DeleteRunEntry())
	for _, name := range append([]string{pcapp.ProtocolOpen}, pcapp.OldProtocols...) {
		errs = append(errs, e.Sys.DeleteProtocol(name))
	}
	if desktop, programs, err := e.Sys.Folders(); err == nil {
		for _, d := range []string{desktop, programs} {
			if err := os.Remove(filepath.Join(d, pcapp.ShortcutName)); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}

	if removeData {
		f := e.Files
		for _, p := range []string{f.Key(), f.PubKey(), f.Token(), f.Config(), f.State(), f.Log(), f.Log() + ".1"} {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		if err := f.DeleteProfiles(); err != nil {
			errs = append(errs, fmt.Errorf("the browser data of an earlier version could not be deleted completely: close its TidySafe window, then try again (%w)", err))
		}
	}
	return errors.Join(errs...)
}

// Diag runs the connection test over its own SSH connection; it works while the app runs.
func Diag(ctx context.Context, e *Env) error {
	cfg, err := pcapp.LoadConfig(e.Files.Config())
	if err != nil {
		return fmt.Errorf("%w: run setup", err)
	}
	p := e.Sys.Protector()
	key, err := pcapp.LoadKey(p, e.Files.Key())
	if err != nil {
		return fmt.Errorf("%w: run setup", err)
	}
	token, err := pcapp.LoadToken(p, e.Files.Token())
	if err != nil {
		return fmt.Errorf("%w: run setup", err)
	}
	e.printf("Mac %s, port %d on the Mac\n", cfg.SSHAddr(), cfg.UIPort)
	seq, _, err := ConnectionTest(ctx, e.dialer(cfg, key), cfg, token)
	if err != nil {
		return err
	}
	e.printf("Connection OK (seq %d)\n", seq)
	return nil
}

// Status prints what is installed and the last state of the app from app.log; no secrets.
func Status(e *Env) {
	e.printf("TidySafe PC app, %s (%s)\n", e.versionText(e.Version), e.Version)
	e.printf("program:  %s", e.exe())
	if !exists(e.exe()) {
		e.printf(" (not installed)")
	}
	e.printf("\nrunning:  %v\n", e.Sys.InstanceRunning())
	e.printf("data:     %s\n", e.Files.Dir)
	cfg, err := pcapp.LoadConfig(e.Files.Config())
	if err != nil {
		e.printf("config:   %v\n", err)
	} else {
		fp := "?"
		if k, err := cfg.HostPublicKey(); err == nil {
			fp = ssh.FingerprintSHA256(k)
		}
		e.printf("config:   Mac %s, port %d on the Mac, host key %s, notifications %v, open at logon %v\n",
			cfg.SSHAddr(), cfg.UIPort, fp, cfg.ShowNotifications, cfg.OpenAtLogon)
	}
	p := e.Sys.Protector()
	if _, err := pcapp.LoadKey(p, e.Files.Key()); err != nil {
		e.printf("key:      %v\n", err)
	} else {
		e.printf("key:      readable\n")
	}
	if _, err := pcapp.LoadToken(p, e.Files.Token()); err != nil {
		e.printf("token:    %v\n", err)
	} else {
		e.printf("token:    readable\n")
	}
	if st, ok := pcapp.LoadState(e.Files.State()); ok {
		e.printf("poller:   last seq %d, active %s\n", st.LastSeq, strings.Join(st.Attention, ", "))
	}
	if s := lastLogLines(e.Files.Log(), 5); s != "" {
		e.printf("app.log (last lines):\n%s", s)
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func lastLogLines(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > n {
			lines = lines[1:]
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "  " + strings.Join(lines, "\n  ") + "\n"
}
