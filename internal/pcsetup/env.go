// Package pcsetup is the PC app's setup and uninstall (SPEC §20.3): install or update the program,
// pair the PC with the Mac over the admin login, store key and token with DPAPI, test the
// connection and integrate with Windows; and the other maintenance runs (Update the Mac, Edit
// settings, §20.3.1). It is the only PC package that opens SSH session channels, for the admin
// login with the password typed for the run (C111), and that runs a program: notepad.exe (§5.1). Windows calls go through System (pcapp/win in the program, fakes in tests).
package pcsetup

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Console is setup's own console window (§20.4.1).
type Console interface {
	io.Writer
	ReadLine() (string, error)
	ReadPassword() (string, error)
}

// System is what setup needs from Windows.
type System interface {
	Elevated() bool
	Protector() pcapp.Protector
	InstanceRunning() bool
	AskQuit() bool
	WaitGone(timeout time.Duration) bool
	SetRunEntry(command string) error
	RunEntry() string
	DeleteRunEntry() error
	SetProtocol(name, command, icon string) error
	ProtocolCommand(name string) string
	DeleteProtocol(name string) error
	Folders() (desktop, programs string, err error)
	// CreateShortcut writes a shortcut; with toast it carries the app ID and the toast activator ID (§20.7.4).
	CreateShortcut(lnk, target, args, description string, toast bool) error
	// TestNotify shows the test notification as a toast, else as a balloon, and says how.
	// ChromeInstalled: Google Chrome is found through App Paths (§20.7.1, C85).
	ChromeInstalled() bool
	TestNotify() (how string, err error)
	// ClearNotifications removes TidySafe's notifications from the notification center.
	ClearNotifications() error
	// Start starts the installed app with fixed arguments (§20.3 step 10).
	Start(exe string, args ...string) error
}

// Env is everything setup works on; tests point it at temp folders and fakes.
type Env struct {
	Files      pcapp.Files
	ProgramDir string // %LOCALAPPDATA%\Programs\TidySafe
	Self       string // the running exe
	Home       string // %USERPROFILE%
	Computer   string // %COMPUTERNAME%
	Version    string
	Zone       *time.Location // for the date of a version; nil means the PC's
	Sys        System
	Con        Console
	UI         UI // the maintenance window (C136)
	// Dial returns the tunnel dialer; nil means the embedded SSH client.
	Dial func(c pcapp.Config, key ed25519.PrivateKey) pcapp.Dialer
	// Scan returns the host key the Mac presents in the SSH handshake; nil means ScanHostKey.
	Scan func(ctx context.Context, addr string) (ssh.PublicKey, error)
	// Login is the admin login of maintenance runs; nil means SSHLogin (§20.3.1).
	Login MacLogin
	// Kit is the Mac kit; nil means the embedded one.
	Kit Kit
	// Editor opens the copy of policy.yaml or rules.yaml (Notepad, C113, C132).
	Editor Editor
	// QuitTimeout is how long setup waits for a running instance (10 s, §20.3 step 1).
	QuitTimeout time.Duration
	// TestTimeout is how long the daemon has to answer after an installation (30 s).
	TestTimeout time.Duration
}

func (e *Env) exe() string { return filepath.Join(e.ProgramDir, pcapp.ExeName) }

func (e *Env) dialer(c pcapp.Config, key ed25519.PrivateKey) pcapp.Dialer {
	if e.Dial != nil {
		return e.Dial(c, key)
	}
	hk, _ := c.HostPublicKey()
	return &pcapp.SSHDialer{Addr: c.SSHAddr(), HostKey: hk, Key: key, UIAddr: c.UIAddr()}
}

func (e *Env) printf(format string, a ...any) { fmt.Fprintf(e.Con, format, a...) }

func (e *Env) step(s string) { e.printf("== %s\n", s) }

func (e *Env) done(s string) { e.printf("   %s\n", s) }

// ask asks a question that is answered by typing yes, as in the Mac installer; anything else,
// an empty line too, is no (§20.3, C82). A stray Enter can never say yes.
func (e *Env) ask(q string) bool {
	e.printf("%s Type yes: ", q)
	l, err := e.Con.ReadLine()
	return err == nil && strings.EqualFold(strings.TrimSpace(l), "yes")
}
