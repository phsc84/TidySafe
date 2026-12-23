package pcsetup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Plan is setup --plan (§20.3): it writes what setup would do to the caller's console and changes
// nothing. It does not connect to the Mac.
func Plan(e *Env, o Options) error {
	if e.Sys.Elevated() {
		return errors.New("setup must run as your normal Windows user, not as administrator")
	}
	say := func(format string, a ...any) { fmt.Fprintf(e.out(), format+"\n", a...) }
	say("Plan only: nothing is changed.")
	if samePath(e.Self, e.exe()) || sameFile(e.Self, e.exe()) {
		say("Program:   %s is up to date", e.exe())
	} else {
		say("Program:   would close TidySafe if it runs, ask for the permission of an administrator, and copy %s to %s", e.Self, e.exe())
	}
	if old := e.oldExe(); old != "" {
		say("           would delete the earlier copy %s", old)
	}

	cfg, err := pcapp.LoadConfig(e.Files.Config())
	var ce *pcapp.ConfigError
	switch {
	case errors.Is(err, os.ErrNotExist):
		say("Your Mac:  would ask for its address and the short name of the administrator there")
		cfg = pcapp.DefaultConfig()
	case errors.As(err, &ce) && ce.Key == "host_key":
	case err != nil:
		return fmt.Errorf("%w (correct or delete %s)", err, e.Files.Config())
	case cfg.AdminUser == "":
		say("Your Mac:  %s; would ask for the short name of the administrator there", cfg.SSHAddr())
	default:
		say("Your Mac:  %s, user %s", cfg.SSHAddr(), cfg.AdminUser)
	}
	if k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(cfg.HostKey)); err == nil {
		say("Host key:  would compare %s with the one the Mac shows", ssh.FingerprintSHA256(k))
	} else {
		say("Host key:  would show the Mac's fingerprint to compare it at the Mac")
	}

	key := !o.NewKey && exists(e.Files.Key())
	token := !o.NewToken && exists(e.Files.Token())
	if key {
		say("Key:       %s is there", e.Files.Key())
	} else {
		say("Key:       would make a new one")
	}
	if key && token {
		say("The Mac:   would test the connection; if the Mac does not know this PC or has another version, would ask for the Mac password and offer to install")
	} else {
		say("The Mac:   would ask for the Mac password, show what the installer does, run it and connect this PC")
	}
	say("Windows:   would set the start at logon, the link tidysafe:, the shortcuts, and show a test notification")
	say("Start:     %s", filepath.Clean(e.exe()))
	return nil
}

// out is the caller's console; the window has none.
func (e *Env) out() io.Writer {
	if e.Out == nil {
		return io.Discard
	}
	return e.Out
}
