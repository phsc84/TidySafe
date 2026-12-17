// Package pcsetup is the PC app's setup and uninstall (SPEC §20.3): install or update the program,
// pair the PC with the Mac over the admin login, store key and token with DPAPI, test the
// connection, integrate with Windows and migrate from the C59 scripts. It is the only PC package
// that runs programs: the Windows OpenSSH client and schtasks.exe, with absolute paths and fixed
// argv (§5.1). Windows calls go through System (pcapp/win in the program, fakes in tests).
package pcsetup

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Console is setup's own console window (§20.4.1).
type Console interface {
	io.Writer
	ReadLine() (string, error)
	ReadPassword() (string, error)
	// Files are the console handles for an interactive child (ssh.exe -t, §20.3 step 6).
	Files() (in, out *os.File)
}

// System is what setup needs from Windows.
type System interface {
	Elevated() bool
	Protector() pcapp.Protector
	// UnprotectLegacy decrypts DPAPI data without entropy (the C59 token.xml).
	UnprotectLegacy(blob []byte) ([]byte, error)
	InstanceRunning() bool
	AskQuit() bool
	WaitGone(timeout time.Duration) bool
	SetRunEntry(command string) error
	RunEntry() string
	DeleteRunEntry() error
	SetProtocol(command, icon string) error
	ProtocolCommand() string
	DeleteProtocol() error
	Folders() (desktop, programs, startup string, err error)
	CreateShortcut(lnk, target, args, description string) error
	TestBalloon() error
	// Start starts the installed app with fixed arguments (§20.3 step 11).
	Start(exe string, args ...string) error
}

// Runner runs a Windows tool: "ssh", "scp", "ssh-add" (OpenSSH) or "schtasks", with fixed argv.
// interactive gives the child the console (ssh.exe -t for the installer).
type Runner interface {
	Run(ctx context.Context, tool string, args []string, interactive bool) (stdout []byte, err error)
}

// Env is everything setup works on; tests point it at temp folders and fakes.
type Env struct {
	Files      pcapp.Files
	ProgramDir string // %LOCALAPPDATA%\Programs\TidySafe
	Self       string // the running exe
	Home       string // %USERPROFILE%
	Computer   string // %COMPUTERNAME%
	Version    string
	Sys        System
	Run        Runner
	Con        Console
	// Dial returns the tunnel dialer; nil means the embedded SSH client.
	Dial func(c pcapp.Config, key ed25519.PrivateKey) pcapp.Dialer
	// QuitTimeout is how long setup waits for a running instance (10 s, §20.3 step 1).
	QuitTimeout time.Duration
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

// ask asks a yes/no question; def is the answer for an empty line.
func (e *Env) ask(q string, def bool) bool {
	hint := "[y/N]"
	if def {
		hint = "[Y/n]"
	}
	e.printf("%s %s ", q, hint)
	l, err := e.Con.ReadLine()
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(l)) {
	case "":
		return def
	case "y", "yes", "j", "ja":
		return true
	}
	return false
}
