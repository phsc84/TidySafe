package pcsetup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Edit settings… (§20.3.1, C113): the settings in force in Notepad, then the installer checks and
// installs them. The copy on the PC is removed at the end of the run.

// Editor opens a file for the user to edit; it may return before the user is done.
type Editor interface {
	Open(path string) error
}

// Notepad is notepad.exe from System32, with an absolute path and the file as its only argument
// (§5.1). It does not wait: Notepad with tabs hands the file to a window that is already open.
type Notepad struct{ WinDir string }

func (n Notepad) Open(path string) error {
	return exec.Command(filepath.Join(n.WinDir, "System32", "notepad.exe"), path).Start()
}

// macPolicyHereCmd reads the policy.yaml of the kit, which a first install starts from.
const macPolicyHereCmd = "/bin/cat " + kit + "/policy.yaml"

// EditSettings is the maintenance run Edit settings… (§20.3.1).
func EditSettings(ctx context.Context, e *Env) error {
	cfg, err := pcapp.LoadConfig(e.Files.Config())
	if err != nil {
		return fmt.Errorf("%w; run setup", err)
	}
	e.step("edit the settings (admin login " + cfg.AdminUser + "@" + cfg.Host + ")")
	m, pw, err := e.login(ctx, cfg)
	if err != nil {
		return err
	}
	defer m.Close()
	defer clear(pw)
	inForce, err := m.Output(ctx, macPolicyCmd, nil)
	if err != nil {
		return errors.New("the Mac has no settings in force yet: run setup, or Update the Mac… in the tray")
	}
	text := inForce
	for {
		edited, err := e.editCopy("policy.yaml", "the settings", text)
		if err != nil {
			return err
		}
		if bytes.Equal(edited, inForce) {
			e.done("Nothing changed.")
			return nil
		}
		if err := macWrite(ctx, m, "policy.yaml", edited); err != nil {
			return err
		}
		err = e.runInstaller(ctx, m, pw, "new")
		if err == nil {
			e.done("The new settings are in force.")
			return nil
		}
		e.printf("\n   %v\n", err)
		if !e.ask("Edit again?") {
			return ErrStopped
		}
		text = edited
	}
}

// editCopy writes text to %LOCALAPPDATA%\TidySafe\edit\<name>, opens it in Notepad and returns what
// the user saved. The copy is removed before it returns. what names it for the user.
func (e *Env) editCopy(name, what string, text []byte) ([]byte, error) {
	if e.Editor == nil {
		return nil, errors.New("no editor")
	}
	dir := filepath.Join(e.Files.Dir, "edit")
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	defer func() {
		os.Remove(path)
		os.Remove(dir) // stays while another run has its copy there
	}()
	if err := pcapp.WriteFileAtomic(path, text); err != nil {
		return nil, err
	}
	if err := e.Editor.Open(path); err != nil {
		return nil, fmt.Errorf("Notepad could not be opened: %w", err)
	}
	e.printf("\n   Notepad shows %s. Change what you want, save the file (Ctrl+S) and close Notepad.\n", what)
	e.printf("   Then press Enter here. ")
	if _, err := e.Con.ReadLine(); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// Notepad may add a BOM or \r\n; the Mac wants the file as it was.
	b = bytes.TrimPrefix(b, []byte("\ufeff"))
	if !bytes.Contains(text, []byte("\r\n")) {
		b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	}
	return b, nil
}

// editNewPolicy lets the user fill in a policy.yaml that a first install copied from the example
// (§20.3 step 6), before the installer runs. Unchanged, it stays as it is.
func (e *Env) editNewPolicy(ctx context.Context, m Mac) error {
	e.printf("\n   policy.yaml on the Mac is the example. Fill in your settings now (INSTALL-MAC A8):\n")
	e.printf("   the folders of your archive, your accounts, the mode. The installer fills in what the Mac knows.\n")
	text, err := m.Output(ctx, macPolicyHereCmd, nil)
	if err != nil {
		return err
	}
	edited, err := e.editCopy("policy.yaml", "the settings", text)
	if err != nil || bytes.Equal(edited, text) {
		return err
	}
	return macWrite(ctx, m, "policy.yaml", edited)
}
