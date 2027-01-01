//go:build windows

// Command tidysafe-pc is TidySafe's PC app (SPEC §20, D29): a resident tray app that keeps the
// SSH tunnel to the Mac, polls for notifications and shows the window. It opens no port. The same exe is its own setup and uninstaller (App. I.3).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcapp/win"
	"github.com/phsc84/tidysafe/internal/pcgui"
	"github.com/phsc84/tidysafe/internal/pcsetup"
	buildver "github.com/phsc84/tidysafe/internal/version"
)

var version = "dev" // set via -ldflags "-X main.version=..."

func main() { os.Exit(run(os.Args[1:])) }

const usage = `usage: tidysafe-pc [command]
  (none)                 setup when not set up or started from outside the install folder, else open
  setup [--new-token] [--new-key] [--plan]
  mac-update             Update the Mac…: copy TidySafe to the Mac and run its installer
  edit-rules             Edit rules…: TidySafe on the Mac checks and saves them
  edit-settings          Edit Mac settings…: the same; the installer runs only if it is needed
  run [--logon]          the resident app (Run entry)
  open | quit
  status | diag | test-notify [--balloon] | version
  uninstall              Remove TidySafe…: from this PC, or from the Mac and this PC`

func run(args []string) int {
	if len(args) == 1 && (args[0] == cmdInstallProgram || args[0] == cmdRemoveProgram) {
		return win.ExitCode(elevatedStep(args[0]))
	}
	files, err := pcapp.DataFiles()
	if err != nil {
		win.MessageBox("TidySafe: no data folder: "+err.Error(), true)
		return 1
	}
	cmd := ""
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	if cmd == "" {
		cmd = "open"
		if !isSetUp(files) || !inInstallFolder() {
			cmd = "setup" // install, repair or update (§20.4.1)
		}
	}
	if c, ok := plainCommands[cmd]; ok {
		if !parse(newFlags(cmd), args) {
			return 2
		}
		return c(files)
	}
	if c, ok := flagCommands[cmd]; ok {
		return c(files, args)
	}
	win.MessageBox("TidySafe: unknown command "+cmd+"\n\n"+usage, true)
	return 2
}

// plainCommands take no options.
var plainCommands = map[string]func(pcapp.Files) int{
	"uninstall":     func(f pcapp.Files) int { return windowCommand(pcgui.RequestUninstall, f, pcsetup.Uninstall) },
	"mac-update":    func(f pcapp.Files) int { return windowCommand(pcgui.RequestMacUpdate, f, pcsetup.MacUpdate) },
	"edit-rules":    func(f pcapp.Files) int { return windowCommand(pcgui.RequestEditRules, f, pcsetup.EditRules) },
	"edit-settings": func(f pcapp.Files) int { return windowCommand(pcgui.RequestEditSettings, f, pcsetup.EditSettings) },
	"diag":          func(f pcapp.Files) int { return consoleCommand(f, pcsetup.Diag) },
	"status": func(f pcapp.Files) int {
		return consoleCommand(f, func(_ context.Context, e *pcsetup.Env) error { pcsetup.Status(e); return nil })
	},
	"version": func(f pcapp.Files) int {
		return consoleCommand(f, func(_ context.Context, e *pcsetup.Env) error {
			fmt.Fprintf(e.Out, "tidysafe-pc %s (commit %s, %s)\n", version, commit(), runtime.Version())
			return nil
		})
	},
}

// flagCommands read their options themselves.
var flagCommands = map[string]func(pcapp.Files, []string) int{
	"setup":       setupCommand,
	"test-notify": testNotifyCommand,
	"open":        openCommand,
	"run":         runCommand,
	"quit":        func(pcapp.Files, []string) int { win.PostCommand(win.CmdQuit); return 0 },
}

func setupCommand(files pcapp.Files, args []string) int {
	fs := newFlags("setup")
	var o pcsetup.Options
	fs.BoolVar(&o.NewToken, "new-token", false, "")
	fs.BoolVar(&o.NewKey, "new-key", false, "")
	plan := fs.Bool("plan", false, "")
	if !parse(fs, args) {
		return 2
	}
	if *plan {
		return consoleCommand(files, func(_ context.Context, e *pcsetup.Env) error { return pcsetup.Plan(e, o) })
	}
	return windowCommand(pcgui.RequestSetup, files, func(ctx context.Context, e *pcsetup.Env) error { return pcsetup.Setup(ctx, e, o) })
}

func testNotifyCommand(_ pcapp.Files, args []string) int {
	fs := newFlags("test-notify")
	balloon := fs.Bool("balloon", false, "")
	if !parse(fs, args) {
		return 2
	}
	var err error
	if *balloon {
		err = testBalloon()
	} else {
		_, err = testNotify()
	}
	if err != nil {
		win.MessageBox("TidySafe: "+err.Error(), true)
		return 1
	}
	return 0
}

// openCommand opens the window of the running app, or starts the app.
func openCommand(files pcapp.Files, args []string) int {
	fs := newFlags("open")
	note := fs.Bool("note", false, "") // a click on a notification
	if !parse(fs, args) {
		return 2
	}
	cmd := win.CmdOpen
	if *note {
		cmd = win.CmdOpenNote
	}
	if win.PostCommand(cmd) {
		return 0
	}
	return runApp(files, false, cmd)
}

func runCommand(files pcapp.Files, args []string) int {
	fs := newFlags("run")
	logon := fs.Bool("logon", false, "")
	if !parse(fs, args) {
		return 2
	}
	return runApp(files, *logon, 0)
}

// The two steps setup and uninstall run with administrator rights (C138), in a process of their own that
// does nothing else. They take no paths: the source is this program, the folder comes from Windows.
const (
	cmdInstallProgram = "install-program"
	cmdRemoveProgram  = "remove-program"
)

func elevatedStep(cmd string) error {
	dir, err := win.ProgramDir()
	if err != nil {
		return err
	}
	if cmd == cmdInstallProgram {
		return pcsetup.CopyProgram(selfPath(), dir)
	}
	temp, err := win.SystemTemp()
	if err != nil {
		return err
	}
	parked, err := pcsetup.DeleteProgram(dir, temp)
	if parked != "" {
		win.DeleteAtRestart(parked) //nolint:errcheck // then it stays in the TEMP folder of Windows
	}
	return err
}

// elevate runs one of the steps; Windows asks the user.
func elevate(cmd string) error {
	err := win.RunElevated(selfPath(), cmd)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return pcsetup.ErrNoAdmin
	}
	return err
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parse reads the options of a command, or shows the usage.
func parse(fs *flag.FlagSet, args []string) bool {
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		win.MessageBox(usage, true)
		return false
	}
	return true
}

func isSetUp(f pcapp.Files) bool {
	for _, p := range []string{f.Config(), f.Key(), f.Token()} {
		if _, err := os.Stat(p); err != nil {
			return false
		}
	}
	return true
}

func selfPath() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}

func inInstallFolder() bool {
	dir, err := win.ProgramDir()
	if err != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(filepath.Dir(selfPath())), filepath.Clean(dir))
}

func commit() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return "unknown"
}

// consoleCommand runs a command that writes to the console it was started from (§20.4.1).
func consoleCommand(files pcapp.Files, f func(context.Context, *pcsetup.Env) error) int {
	con, err := win.AttachConsole()
	if err != nil {
		win.MessageBox("TidySafe: no console: "+err.Error(), true)
		return 1
	}
	defer con.Close()
	env := setupEnv(files)
	env.Out = con
	if err := f(context.Background(), env); err != nil {
		fmt.Fprintf(con, "\nERROR: %v\n", err)
		return 1
	}
	return 0
}

func setupEnv(files pcapp.Files) *pcsetup.Env {
	progDir, _ := win.ProgramDir()
	return &pcsetup.Env{Files: files, ProgramDir: progDir, Self: selfPath(), Home: os.Getenv("USERPROFILE"),
		Computer: os.Getenv("COMPUTERNAME"), Version: version, ProgramVersion: win.FileVersion, Sys: system{}}
}

// windowCommand is a maintenance run in the maintenance window (§20.3.1, D35).
func windowCommand(r pcgui.Request, files pcapp.Files, f func(context.Context, *pcsetup.Env) error) int {
	env := setupEnv(files)
	err := pcgui.Maintain(r, func(ctx context.Context, ui pcsetup.UI) error {
		env.UI = ui
		return f(ctx, env)
	})
	if err != nil {
		win.MessageBox("TidySafe: "+err.Error(), true)
		return 1
	}
	return 0
}

// maintenanceCommands start the maintenance window for each request.
var maintenanceCommands = map[pcgui.Request]string{pcgui.RequestMacUpdate: "mac-update", pcgui.RequestEditRules: "edit-rules",
	pcgui.RequestEditSettings: "edit-settings", pcgui.RequestSetup: "setup", pcgui.RequestUninstall: "uninstall"}

// system is pcsetup.System on Windows.
type system struct{}

func (system) Elevated() bool                   { return win.Elevated() }
func (system) Protector() pcapp.Protector       { return win.DPAPI{} }
func (system) InstanceRunning() bool            { return win.FindInstance() != 0 }
func (system) AskQuit() bool                    { return win.PostCommand(win.CmdQuit) }
func (system) WaitGone(d time.Duration) bool    { return win.WaitGone(d) }
func (system) SetRunEntry(c string) error       { return win.SetRunEntry(c) }
func (system) RunEntry() string                 { return win.RunEntry() }
func (system) DeleteRunEntry() error            { return win.DeleteRunEntry() }
func (system) SetProtocol(n, c, i string) error { return win.SetProtocol(n, c, i) }
func (system) ProtocolCommand(n string) string  { return win.ProtocolCommand(n) }
func (system) DeleteProtocol(n string) error    { return win.DeleteProtocol(n) }
func (system) CreateShortcut(l, t, a, d string, toast bool) error {
	return win.CreateShortcut(l, t, a, d, toast)
}
func (system) RefreshIcons(files ...string) { win.RefreshIcons(files...) }
func (system) SetAppEntry(a pcsetup.AppEntry) error {
	return win.SetAppEntry(a.Version, a.Icon, a.Folder, a.Uninstall, a.SizeKB)
}
func (system) DeleteAppEntry() error                  { return win.DeleteAppEntry() }
func (system) DeleteTraces() error                    { return win.DeleteTraces() }
func (system) InstallProgram() error                  { return elevate(cmdInstallProgram) }
func (system) RemoveProgram() error                   { return elevate(cmdRemoveProgram) }
func (system) TestNotify() (string, error)            { return testNotify() }
func (system) ClearNotifications() error              { return win.ClearToasts() }
func (system) Start(exe string, args ...string) error { return win.StartProgram(exe, args...) }
func (system) Folders() (string, string, error) {
	f, err := win.KnownFolders()
	return f.Desktop, f.Programs, err
}

const testTitle, testText = "TidySafe", "Notifications work. A click on a TidySafe notification opens the window."

// testNotify shows the test notification as a toast, else as a balloon (setup step 9,
// test-notify, §20.7.4); it says how it was shown.
func testNotify() (string, error) {
	err := win.ShowToast(pcapp.KindTest, testTitle, testText)
	switch {
	case err == nil:
		return "toast", nil
	case errors.Is(err, pcapp.ErrNotificationsOff):
		return "", err
	}
	if berr := testBalloon(); berr != nil {
		return "", fmt.Errorf("toast: %v; balloon: %w", err, berr)
	}
	return "balloon (toast: " + err.Error() + ")", nil
}

// testBalloon shows one balloon from a short-lived icon (the fallback, test-notify --balloon).
func testBalloon() error {
	t := win.NewTestTray()
	return t.Run(func() {
		t.SetIcon(pcapp.IconConnected, "TidySafe")
		t.Balloon(testTitle, testText)
		time.Sleep(8 * time.Second)
		t.Close()
	})
}

// shell is pcapp.Shell on Windows.
type shell struct {
	*win.Tray
	window *pcgui.Window
}

func (s shell) Alert(text string)                            { go win.MessageBox(text, false) }
func (s shell) Toast(k pcapp.Kind, title, text string) error { return win.ShowToast(k, title, text) }
func (s shell) OpenWindow(dashboard bool)                    { s.window.Open(dashboard) }

// runApp is the resident app (§20.4.2); open is the command to start with, 0 = none.
func runApp(files pcapp.Files, logon bool, open int) int {
	running, err := win.AcquireInstance()
	if err != nil {
		win.MessageBox("TidySafe could not start: "+err.Error(), true)
		return 1
	}
	if running {
		if open != 0 {
			for range 20 { // the other instance may still be creating its window
				if win.PostCommand(open) {
					break
				}
				time.Sleep(250 * time.Millisecond)
			}
		}
		return 0
	}
	os.MkdirAll(files.Dir, 0o700)
	logw := pcapp.NewRotatingLog(files.Log(), 0)
	defer logw.Close()
	log := slog.New(slog.NewTextHandler(logw, nil))
	log.Info("start", "version", version, "logon", logon)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app, sup := loadApp(files, log)
	maintain := func(r pcgui.Request) {
		if err := win.StartProgram(selfPath(), maintenanceCommands[r]); err != nil {
			log.Error("maintenance window", "command", maintenanceCommands[r], "error", err.Error())
		}
	}
	window := pcgui.NewWindow(pcgui.Options{App: app, Mac: pcapp.NewClient(sup.Current, app.Cfg.UIAddr(), app.Token),
		Reconnect: sup.Reconnect, Maintain: maintain, ConfigPath: files.Config(), Log: log})
	var tray *win.Tray
	h := trayHandlers(ctx, app, log, maintain)
	h.Reconnect, h.EditPCSettings = sup.Reconnect, window.OpenPCSettings
	h.Quit = func() { log.Info("quit"); cancel(); tray.Close() }
	tray = win.NewTray(h)
	app.Shell = shell{Tray: tray, window: window}
	app.Init()
	err = tray.Run(func() {
		win.WatchAddressChanges(app.AddressChanged)
		go app.Run(ctx, sup, logon)
		switch open {
		case win.CmdOpen:
			go app.Open(ctx)
		case win.CmdOpenNote:
			go app.OpenNote(ctx)
		}
	})
	if err != nil {
		log.Error("start failed", "error", err.Error())
		win.MessageBox("TidySafe could not start: "+err.Error(), true)
		return 1
	}
	return 0
}

// loadApp reads the settings and the key and makes the app with its connection. What cannot be read
// is shown by the app.
func loadApp(files pcapp.Files, log *slog.Logger) (*pcapp.App, *pcapp.Supervisor) {
	app := &pcapp.App{Files: files, Version: version, Clock: clock.System{}, Log: log}
	cfg, err := pcapp.LoadConfig(files.Config())
	app.Cfg = cfg
	var key []byte
	if err != nil {
		app.DataErr = fmt.Errorf("%w; run setup again", err)
	} else if k, err := pcapp.LoadKey(win.DPAPI{}, files.Key()); err != nil {
		app.DataErr = err
	} else {
		key = k
	}
	app.LoadToken = func() (string, error) { return pcapp.LoadToken(win.DPAPI{}, files.Token()) }
	hostKey, _ := cfg.HostPublicKey()
	sup := &pcapp.Supervisor{Clock: clock.System{}, OnUp: app.OnUp, OnDown: app.OnDown,
		Dialer: &pcapp.SSHDialer{Addr: cfg.SSHAddr(), HostKey: hostKey, Key: key, UIAddr: cfg.UIAddr()}}
	app.Tunnel, app.Reconnect = sup.Current, sup.Reconnect
	return app, sup
}

// trayHandlers is what the menu of the tray icon does, without Quit, Reconnect and the settings of this PC.
func trayHandlers(ctx context.Context, app *pcapp.App, log *slog.Logger, maintain func(pcgui.Request)) win.Handlers {
	saved := func(err error) {
		if err != nil {
			log.Warn("config.json not written", "error", err.Error())
		}
	}
	return win.Handlers{
		Open:                 func() { app.Open(ctx) },
		OpenNote:             func() { app.OpenNote(ctx) },
		Resume:               app.Resume,
		SetShowNotifications: func(on bool) { saved(app.SetShowNotifications(on)) },
		SetOpenAtLogon:       func(on bool) { saved(app.SetOpenAtLogon(on)) },
		Settings: func() (showNotifications, openAtLogon bool) {
			c := app.Settings()
			return c.ShowNotifications, c.OpenAtLogon
		},
		Status:       func() string { return app.View().Status },
		OpenLog:      func() { win.ShellOpen(app.Files.Log()) },
		EditRules:    func() { maintain(pcgui.RequestEditRules) },
		EditSettings: func() { maintain(pcgui.RequestEditSettings) },
		UpdateMac:    func() { maintain(pcgui.RequestMacUpdate) },
		About: func() {
			mac := app.MacVersion()
			if mac == "" {
				mac = "unknown (not connected)"
			}
			win.MessageBox(fmt.Sprintf("TidySafe\n\nPC app:  %s\nMac:  %s\n\n%s", buildver.Text(version, time.Local), buildver.Text(mac, time.Local), app.Files.Dir), false)
		},
		BalloonResult: func(title string, err error) {
			if err != nil {
				log.Warn("balloon not accepted by Windows", "title", title, "error", err.Error())
				return
			}
			log.Info("balloon accepted by Windows", "title", title)
		},
		IconResult: func(err error) {
			if err != nil {
				log.Warn("tray icon not updated, trying again", "error", err.Error())
				return
			}
			log.Info("tray icon updated after a retry")
		},
	}
}
