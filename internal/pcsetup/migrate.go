package pcsetup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The C59 scripts' items (§20.3 step 10). The migration removes only what they created (I17).
const oldTask = "TidySafe notify"

var oldScripts = []string{"tidysafe-start.ps1", "tidysafe-notify.ps1", "install-pc.ps1", "config.json", "token.xml", "notify-state.json"}

// oldHostBlock is exactly the block scripts\setup-pc.ps1 appended to ~/.ssh/config.
var oldHostBlock = regexp.MustCompile(`\n?# TidySafe: forward-only tunnel to its web page \(SPEC 20\)\.\nHost tidysafe\n` +
	`    HostName [A-Za-z0-9.:-]+\n    User tidysafe-tunnel\n    IdentityFile ~/\.ssh/tidysafe_tunnel\n    IdentitiesOnly yes\n` +
	`    LocalForward 127\.0\.0\.1:[0-9]+ 127\.0\.0\.1:[0-9]+\n    ExitOnForwardFailure yes\n    ServerAliveInterval 30\n` +
	`    ServerAliveCountMax 3\n    StrictHostKeyChecking yes\n    RequestTTY no\n`)

var hostTidySafe = regexp.MustCompile(`(?m)^\s*Host\s+tidysafe\s*$`)

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// oldItems lists what the migration would remove (for --plan).
func (e *Env) oldItems() []string {
	var out []string
	if _, _, startup, err := e.Sys.Folders(); err == nil && exists(filepath.Join(startup, "TidySafe.lnk")) {
		out = append(out, filepath.Join(startup, "TidySafe.lnk"))
	}
	if exists(e.oldDir()) {
		out = append(out, e.oldDir()+` (anchors.log and the browser profiles are moved first)`)
	}
	if b, err := os.ReadFile(filepath.Join(e.Home, ".ssh", "config")); err == nil && hostTidySafe.Match(b) {
		out = append(out, `the "Host tidysafe" block in ~/.ssh/config`)
	}
	if exists(e.oldKey()) {
		out = append(out, e.oldKey()+" (only if it was imported)")
	}
	return out
}

func (e *Env) migrate(ctx context.Context, imported bool) error {
	old := e.oldDir()
	_, _, startup, ferr := e.Sys.Folders()
	startLnk := ""
	if ferr == nil {
		startLnk = filepath.Join(startup, "TidySafe.lnk")
	}
	cfgPath := filepath.Join(e.Home, ".ssh", "config")
	sshCfg, _ := os.ReadFile(cfgPath)
	if !exists(old) && (startLnk == "" || !exists(startLnk)) && !hostTidySafe.Match(sshCfg) && !exists(e.oldKey()) {
		return nil
	}
	e.step("removing the earlier PC scripts (C59)")

	if _, err := e.Run.Run(ctx, "schtasks", []string{"/Query", "/TN", oldTask}, false); err == nil {
		if _, err := e.Run.Run(ctx, "schtasks", []string{"/Delete", "/TN", oldTask, "/F"}, false); err != nil {
			e.done("the scheduled task \"" + oldTask + "\" could not be removed: " + err.Error())
		} else {
			e.done("scheduled task removed")
		}
	}
	if startLnk != "" && exists(startLnk) {
		if err := os.Remove(startLnk); err == nil {
			e.done("Startup shortcut removed")
		}
	}

	if exists(old) {
		if err := e.moveOldData(old); err != nil {
			return err
		}
		for _, f := range oldScripts {
			os.Remove(filepath.Join(old, f))
		}
		if os.Remove(old) == nil {
			e.done("removed " + old)
		} else {
			e.done("kept " + old + ": it holds files the scripts did not create")
		}
	}

	if hostTidySafe.Match(sshCfg) {
		crlf := bytes.Contains(sshCfg, []byte("\r\n"))
		lf := bytes.ReplaceAll(sshCfg, []byte("\r\n"), []byte("\n"))
		if loc := oldHostBlock.FindIndex(lf); loc != nil {
			out := append(append([]byte{}, lf[:loc[0]]...), lf[loc[1]:]...)
			if loc[0] > 0 && len(out) > 0 && out[len(out)-1] != '\n' {
				out = append(out, '\n')
			}
			if crlf {
				out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
			}
			if err := os.WriteFile(cfgPath, out, 0o600); err != nil {
				return err
			}
			e.done(`"Host tidysafe" removed from ~/.ssh/config`)
		} else {
			e.done(`~/.ssh/config has a "Host tidysafe" block that setup did not write: remove it by hand`)
		}
	}

	if exists(e.oldKey()) {
		if imported {
			if _, err := e.Run.Run(ctx, "ssh-add", []string{"-d", e.oldKey() + ".pub"}, false); err != nil {
				e.done("the old key could not be removed from the ssh-agent (it may not be loaded)")
			}
			os.Remove(e.oldKey())
			os.Remove(e.oldKey() + ".pub")
			e.done("old key files removed (now stored with DPAPI)")
		} else {
			e.done("the old key " + e.oldKey() + " was not imported: remove its line from authorized_keys on the Mac (docs/INSTALL-MAC.md, Part E), then delete the file")
		}
	}
	return nil
}

// moveOldData moves anchors.log and the browser profiles to the data folder. A profile in use
// cannot be moved: the user closes the window and setup tries again.
func (e *Env) moveOldData(old string) error {
	if err := os.MkdirAll(e.Files.Dir, 0o700); err != nil {
		return err
	}
	oldAnchors := filepath.Join(old, "anchors.log")
	if b, err := os.ReadFile(oldAnchors); err == nil {
		// The old lines are older: they go first, so the last line stays the newest anchor.
		lines := strings.TrimRight(strings.ReplaceAll(strings.TrimPrefix(string(b), "\ufeff"), "\r\n", "\n"), "\n")
		cur, _ := os.ReadFile(e.Files.Anchors())
		merged := lines + "\n" + string(cur)
		if lines == "" {
			merged = string(cur)
		}
		if err := os.WriteFile(e.Files.Anchors(), []byte(merged), 0o600); err != nil {
			return err
		}
		os.Remove(oldAnchors)
		e.done("anchors.log moved")
	}
	for _, p := range []string{"Chrome", "Edge"} {
		src, dst := filepath.Join(old, p), filepath.Join(e.Files.Dir, p)
		if !exists(src) {
			continue
		}
		if exists(dst) {
			e.done(fmt.Sprintf("kept %s: the app already has its own %s profile", src, p))
			continue
		}
		for {
			err := os.Rename(src, dst)
			if err == nil {
				e.done(p + " profile moved (with the saved password)")
				break
			}
			e.done(fmt.Sprintf("the %s profile is in use: close the TidySafe window, then press Enter (or type skip)", p))
			l, rerr := e.Con.ReadLine()
			if rerr != nil || strings.EqualFold(strings.TrimSpace(l), "skip") {
				return errors.New("the browser profile was not moved; run setup again after closing the TidySafe window")
			}
		}
	}
	return nil
}
