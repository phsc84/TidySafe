//go:build windows

// Command tidysafe-pc is TidySafe's PC app (SPEC §20, D29): a resident tray app that keeps the
// SSH tunnel to the Mac, serves the local port, polls for notifications and opens the app
// window. The same exe is its own setup and uninstaller (App. I.3).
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
  edit-rules             Edit rules…: the rules in force in Notepad; TidySafe checks and saves them
  edit-settings          Edit settings…: the settings in force in Notepad, then the installer
  run [--logon]          the resident app (Run entry)
  open | quit
  status | diag | test-notify [--balloon] | version
  uninstall [--remove-data]`

func run(args []string) int {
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
	switch cmd {
	case "setup":
		fs := flag.NewFlagSet("setup", flag.ContinueOnError)
		var o pcsetup.Options
		fs.BoolVar(&o.NewToken, "new-token", false, "")
		fs.BoolVar(&o.NewKey, "new-key", false, "")
		fs.BoolVar(&o.Plan, "plan", false, "")
		return consoleCommand("TidySafe setup", files, fs, args, true, func(ctx context.Context, e *pcsetup.Env) error {
			return pcsetup.Setup(ctx, e, o)
		})
	case "uninstall":
		fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
		removeData := fs.Bool("remove-data", false, "")
		return consoleCommand("TidySafe uninstall", files, fs, args, true, func(_ context.Context, e *pcsetup.Env) error {
			return pcsetup.Uninstall(e, *removeData)
		})
	case "mac-update":
		return windowCommand(pcgui.RequestMacUpdate, files, args, pcsetup.MacUpdate)
	case "edit-rules":
		return consoleCommand("TidySafe: edit rules", files, flag.NewFlagSet("edit-rules", flag.ContinueOnError), args, true, pcsetup.EditRules)
	case "edit-settings":
		return consoleCommand("TidySafe: edit settings", files, flag.NewFlagSet("edit-settings", flag.ContinueOnError), args, true, pcsetup.EditSettings)
	case "status":
		return consoleCommand("", files, flag.NewFlagSet("status", flag.ContinueOnError), args, false, func(_ context.Context, e *pcsetup.Env) error {
			pcsetup.Status(e)
			return nil
		})
	case "diag":
		return consoleCommand("", files, flag.NewFlagSet("diag", flag.ContinueOnError), args, false, pcsetup.Diag)
	case "version":
		return consoleCommand("", files, flag.NewFlagSet("version", flag.ContinueOnError), args, false, func(_ context.Context, e *pcsetup.Env) error {
			fmt.Fprintf(e.Con, "tidysafe-pc %s (commit %s, %s)\n", version, commit(), runtime.Version())
			return nil
		})
	case "test-notify":
		fs := flag.NewFlagSet("test-notify", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		balloon := fs.Bool("balloon", false, "")
		if fs.Parse(args) != nil || fs.NArg() != 0 {
			win.MessageBox(usage, true)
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
	case "quit":
		win.PostCommand(win.CmdQuit)
		return 0
	case "open":
		cmd := win.CmdOpen
		if len(args) == 1 && args[0] == "--native" { // for trying, until M6 6.9
			cmd = win.CmdOpenNative
		}
		if win.PostCommand(cmd) {
			return 0
		}
		return runApp(files, false, cmd)
	case "run":
		fs := flag.NewFlagSet("run", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		logon := fs.Bool("logon", false, "")
		if fs.Parse(args) != nil || fs.NArg() != 0 {
			win.MessageBox(usage, true)
			return 2
		}
		return runApp(files, *logon, 0)
	}
	win.MessageBox("TidySafe: unknown command "+cmd+"\n\n"+usage, true)
	return 2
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
	dir, err := pcapp.ProgramDir()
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

// consoleCommand runs a command in a console: its own for setup and uninstall (wait for Enter
// before it closes), else the caller's (§20.4.1).
func consoleCommand(title string, files pcapp.Files, fs *flag.FlagSet, args []string, own bool, f func(context.Context, *pcsetup.Env) error) int {
	var con *win.Console
	var err error
	if own {
		con, err = win.NewConsole(title)
	} else {
		con, err = win.AttachConsole()
	}
	if err != nil {
		win.MessageBox("TidySafe: no console: "+err.Error(), true)
		return 1
	}
	defer con.Close()
	fs.SetOutput(con)
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintln(con, usage)
		if own {
			waitEnter(con)
		}
		return 2
	}
	env := setupEnv(files)
	env.Con, env.Editor = con, pcsetup.Notepad{WinDir: os.Getenv("WINDIR")}
	err = f(context.Background(), env)
	code := 0
	switch {
	case errors.Is(err, pcsetup.ErrStopped):
	case err != nil:
		fmt.Fprintf(con, "\nERROR: %v\n", err)
		code = 1
	case own:
		fmt.Fprintln(con, "\nDone.")
	}
	if own {
		waitEnter(con)
	}
	return code
}

func setupEnv(files pcapp.Files) *pcsetup.Env {
	progDir, _ := pcapp.ProgramDir()
	return &pcsetup.Env{Files: files, ProgramDir: progDir, Self: selfPath(), Home: os.Getenv("USERPROFILE"),
		Computer: os.Getenv("COMPUTERNAME"), Version: version, Sys: system{}}
}

// windowCommand is a maintenance run in the maintenance window (§20.3.1, D35).
func windowCommand(r pcgui.Request, files pcapp.Files, args []string, f func(context.Context, *pcsetup.Env) error) int {
	if len(args) != 0 {
		win.MessageBox(usage, true)
		return 2
	}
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

func waitEnter(con *win.Console) {
	fmt.Fprint(con, "Press Enter to close this window.")
	con.ReadLine()
}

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
func (system) TestNotify() (string, error)            { return testNotify() }
func (system) ClearNotifications() error              { return win.ClearToasts() }
func (system) ChromeInstalled() bool                  { return win.ChromeInstalled() }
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
	dataDir string
}

func (s shell) Alert(text string)                            { go win.MessageBox(text, false) }
func (s shell) Toast(k pcapp.Kind, title, text string) error { return win.ShowToast(k, title, text) }
func (s shell) OpenWindow(url string) error                  { return win.OpenWindow(url, s.dataDir) }
func (s shell) PortOwner(port int) string                    { return win.PortOwner(port) }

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
	app := &pcapp.App{Files: files, Version: version, Clock: clock.System{}, Log: log}
	cfg, err := pcapp.LoadConfig(files.Config())
	app.Cfg = cfg
	var key []byte
	if err != nil {
		app.DataErr = fmt.Errorf("%w; run setup again", err)
	} else if k, err := pcapp.LoadKey(win.DPAPI{}, files.Key()); err != nil {
		app.DataErr = err
	} else if t, err := pcapp.LoadToken(win.DPAPI{}, files.Token()); err != nil {
		app.DataErr = err
	} else {
		key, app.Token = k, t
	}
	hostKey, _ := cfg.HostPublicKey()
	sup := &pcapp.Supervisor{Clock: clock.System{}, OnUp: app.OnUp, OnDown: app.OnDown,
		Dialer: &pcapp.SSHDialer{Addr: cfg.SSHAddr(), HostKey: hostKey, Key: key, UIAddr: cfg.UIAddr()}}
	lp := &pcapp.LocalPort{Addr: cfg.UIAddr(), Tunnel: sup.Current, Offline: app.OfflineInfo,
		OnListen: app.OnListen, OnRefused: app.OnRefused}
	app.Tunnel, app.Reconnect = sup.Current, sup.Reconnect

	maintain := func(r pcgui.Request) {
		if err := win.StartProgram(selfPath(), maintenanceCommands[r]); err != nil {
			log.Error("maintenance window", "command", maintenanceCommands[r], "error", err.Error())
		}
	}
	window := pcgui.NewWindow(pcgui.Options{App: app, Mac: pcapp.NewClient(sup.Current, cfg.UIAddr(), app.Token),
		Reconnect: sup.Reconnect, Maintain: maintain, Log: log})
	var tray *win.Tray
	tray = win.NewTray(win.Handlers{
		OpenNative: window.Open,
		Open:       func() { app.Open(ctx) },
		Quit:       func() { log.Info("quit"); cancel(); tray.Close() },
		Reconnect:  sup.Reconnect,
		Resume:     app.Resume,
		SetShowNotifications: func(on bool) {
			if err := app.SetShowNotifications(on); err != nil {
				log.Warn("config.json not written", "error", err.Error())
			}
		},
		SetOpenAtLogon: func(on bool) {
			if err := app.SetOpenAtLogon(on); err != nil {
				log.Warn("config.json not written", "error", err.Error())
			}
		},
		Settings:     app.Settings,
		Status:       func() string { return app.View().Status },
		OpenLog:      func() { win.ShellOpen(files.Log()) },
		EditRules:    func() { maintain(pcgui.RequestEditRules) },
		EditSettings: func() { maintain(pcgui.RequestEditSettings) },
		UpdateMac:    func() { maintain(pcgui.RequestMacUpdate) },
		About: func() {
			mac := app.MacVersion()
			if mac == "" {
				mac = "unknown (not connected)"
			}
			win.MessageBox(fmt.Sprintf("TidySafe\n\nPC app:  %s\nMac:  %s\n\n%s", buildver.Text(version, time.Local), buildver.Text(mac, time.Local), files.Dir), false)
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
	})
	app.Shell = shell{Tray: tray, dataDir: files.Dir}
	app.Init()
	err = tray.Run(func() {
		win.WatchAddressChanges(app.AddressChanged)
		go app.Run(ctx, sup, lp, logon)
		switch open {
		case win.CmdOpen:
			go app.Open(ctx)
		case win.CmdOpenNative:
			window.Open()
		}
	})
	if err != nil {
		log.Error("start failed", "error", err.Error())
		win.MessageBox("TidySafe could not start: "+err.Error(), true)
		return 1
	}
	return 0
}
