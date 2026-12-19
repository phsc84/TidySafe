package pcsetup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Uninstall removes the app (§20.3): Run entry, protocol, shortcuts and program; with removeData
// also key, token, configuration, state, app.log and the browser profiles. anchors.log and the
// data folder holding it are always kept.
func Uninstall(e *Env, removeData bool) error {
	e.step("uninstall")
	if e.Sys.InstanceRunning() {
		e.Sys.AskQuit()
		timeout := e.QuitTimeout
		if timeout == 0 {
			timeout = 10 * time.Second
		}
		if !e.Sys.WaitGone(timeout) {
			return errors.New("TidySafe did not quit: close it in the tray (Quit) and run uninstall again")
		}
	}
	var errs []error
	// Before the shortcuts go: the notification center finds TidySafe by its app ID (§20.7.4).
	if err := e.Sys.ClearNotifications(); err != nil {
		e.done("notifications not cleared: " + err.Error())
	}
	errs = append(errs, e.Sys.DeleteRunEntry(), e.Sys.DeleteProtocol())
	if desktop, programs, err := e.Sys.Folders(); err == nil {
		for _, d := range []string{desktop, programs} {
			if err := os.Remove(filepath.Join(d, pcapp.ShortcutName)); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	e.done("notifications, Run entry, protocol and shortcuts removed")

	exe := e.exe()
	if samePath(e.Self, exe) {
		// A running program cannot delete its own file, but it can move it away (same volume).
		tmp := filepath.Join(os.TempDir(), fmt.Sprintf("tidysafe-pc-uninstalled-%d.exe", time.Now().UnixNano()))
		if err := os.Rename(exe, tmp); err != nil {
			errs = append(errs, fmt.Errorf("the program could not be moved to %s: %w", os.TempDir(), err))
		}
	} else if err := os.Remove(exe); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	os.Remove(exe + ".new")
	if err := os.Remove(e.ProgramDir); err == nil || errors.Is(err, os.ErrNotExist) {
		e.done("program removed")
	}

	if removeData {
		f := e.Files
		for _, p := range []string{f.Key(), f.PubKey(), f.Token(), f.Config(), f.State(), f.Log(), f.Log() + ".1"} {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		for _, p := range f.Profiles() {
			if err := os.RemoveAll(p); err != nil || exists(p) {
				errs = append(errs, fmt.Errorf("%s could not be deleted completely: close the TidySafe window and run uninstall --remove-data again", p))
			}
		}
		e.done("key, token, configuration, state, log and browser profiles removed; anchors.log kept in " + f.Dir)
	} else {
		e.done("data kept in " + e.Files.Dir + " (uninstall --remove-data deletes it, except anchors.log)")
	}
	e.printf("On the Mac, remove this PC's line from authorized_keys (docs/INSTALL-MAC.md, Part E).\n")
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
	e.printf("Mac %s, UI port %d\n", cfg.SSHAddr(), cfg.UIPort)
	seq, err := ConnectionTest(ctx, e.dialer(cfg, key), cfg, token)
	if err != nil {
		return err
	}
	e.printf("Connection OK (seq %d)\n", seq)
	return nil
}

// Status prints what is installed and the last state of the app from app.log; no secrets.
func Status(e *Env) {
	e.printf("TidySafe PC app %s\n", e.Version)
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
		e.printf("config:   Mac %s, UI port %d, host key %s, notifications %v, open at logon %v\n",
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

// --- Running the Windows tools (§5.1) ---

// ToolRunner runs the Windows OpenSSH client from System32, with absolute paths.
type ToolRunner struct {
	WinDir string // %WINDIR%
	Con    Console
}

func (r *ToolRunner) path(tool string) (string, error) {
	switch tool {
	case "ssh", "scp":
		return filepath.Join(r.WinDir, "System32", "OpenSSH", tool+".exe"), nil
	}
	return "", fmt.Errorf("tool %q is not allowed (§5.1)", tool)
}

// Run runs the tool. Non-interactive runs get no input; their stderr is part of the error.
func (r *ToolRunner) Run(ctx context.Context, tool string, args []string, interactive bool) ([]byte, error) {
	p, err := r.path(tool)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, p, args...)
	if interactive {
		in, out := r.Con.Files()
		cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, out
		return nil, cmd.Run()
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return out, fmt.Errorf("%w: %s", err, msg)
		}
	}
	return out, err
}
