// Package pcsetup is the PC app's setup and uninstall (SPEC §20.3): install or update the program,
// pair the PC with the Mac over the admin login, store key and token with DPAPI, test the
// connection and integrate with Windows; and the other maintenance runs of §20.3.1. It is the only PC
// package that opens SSH session channels, for the admin login with the password typed for the run
// (C111). It runs no program. What the user sees and answers goes through UI, Windows calls go through
// System (pcgui and pcapp/win in the program, fakes in tests).
package pcsetup

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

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
	// SetAppEntry writes the entry in Settings, Apps, Installed apps (§20.3).
	SetAppEntry(a AppEntry) error
	DeleteAppEntry() error
	// DeleteTraces deletes what Windows keeps for the app: its settings for notifications and the tray icon.
	DeleteTraces() error
	Folders() (desktop, programs string, err error)
	// CreateShortcut writes a shortcut; with toast it carries the app ID and the toast activator ID (§20.7.4).
	CreateShortcut(lnk, target, args, description string, toast bool) error
	// RefreshIcons tells Windows to read the icons of the program and its shortcuts again (C198).
	RefreshIcons(files ...string)
	// TestNotify shows the test notification as a toast, else as a balloon, and says how.
	TestNotify() (how string, err error)
	// ClearNotifications removes TidySafe's notifications from the notification center.
	ClearNotifications() error
	// InstallProgram copies this program into the install folder, and RemoveProgram deletes it there, with
	// administrator rights (CopyProgram, DeleteProgram). ErrNoAdmin: the user did not allow it.
	InstallProgram() error
	RemoveProgram() error
	// Start starts the installed app with fixed arguments (§20.3 step 10).
	Start(exe string, args ...string) error
}

// AppEntry is TidySafe in the list of installed apps of Windows.
type AppEntry struct {
	Version, Icon, Folder, Uninstall string
	SizeKB                           uint32
}

// Env is everything setup works on; tests point it at temp folders and fakes.
type Env struct {
	Files      pcapp.Files
	ProgramDir string // C:\Program Files\TidySafe
	Self       string // the running exe
	Home       string // %USERPROFILE%
	Computer   string // %COMPUTERNAME%
	Version    string
	Zone       *time.Location // for the date of a version; nil means the PC's
	Sys        System
	Out        io.Writer // the caller's console: --plan, status, diag
	UI         UI        // the maintenance window (C136)
	track      *track    // the steps of this run (tracked); nil: none
	// Dial returns the tunnel dialer; nil means the embedded SSH client.
	Dial func(c pcapp.Config, key ed25519.PrivateKey) pcapp.Dialer
	// Scan returns the host key the Mac presents in the SSH handshake; nil means ScanHostKey.
	Scan func(ctx context.Context, addr string) (ssh.PublicKey, error)
	// Login is the admin login of maintenance runs; nil means SSHLogin (§20.3.1).
	Login MacLogin
	// Kit is the Mac kit; nil means the embedded one.
	Kit Kit
	// ProgramVersion reads the version of a program file, without starting it; fs.ErrNotExist: there is none.
	ProgramVersion func(exe string) (string, error)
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

func (e *Env) printf(format string, a ...any) { fmt.Fprintf(e.out(), format, a...) }
