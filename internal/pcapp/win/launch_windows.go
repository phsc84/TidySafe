//go:build windows

// Copied from DeskSafe's internal/launch (launch_windows.go), SPEC §20.8: a change to one copy is
// made to the other. Differences: no saved window place (the window is always 1000 × 900, less on a low screen, §18.7),
// the arguments are built by appArgs so they can be tested, and an open TidySafe window is
// brought to the front instead of opening another one (§20.4.6, C89: one resident app opens the
// window from many places), also while its page is still loading and right after a start (C99).

package win

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Chrome only (D24, C85, DeskSafe AR-2): its exe and the name of the window's profile folder.
const chromeExe, chromeProfile = "chrome.exe", "Chrome"

// Default window size of the app window in DIPs.
const width, height = 1000, 900

// windowSuffix ends the title of every TidySafe page in the app window ("<page> – TidySafe",
// §18.5, §20.4.5); a normal Chrome window ends with "– Google Chrome".
const windowSuffix = " – TidySafe"

// loadingPrefix begins the title of an app window whose page has no title yet: Chrome names it
// after the URL, host and path joined by "_" ("127.0.0.1_/"; the UI is always at 127.0.0.1,
// D2). While the tunnel is slow this lasts seconds, and the window must still be found (C99).
const loadingPrefix = "127.0.0.1_/"

// appArgs are the arguments of the app window (§20.7.1).
func appArgs(url, dataDir, profile string, height int) []string {
	return []string{"--app=" + url, fmt.Sprintf("--window-size=%d,%d", width, height), "--user-data-dir=" + filepath.Join(dataDir, profile),
		"--no-first-run", "--no-default-browser-check"}
}

// windowHeight is the default height, or what fits between the top of the screen and the taskbar
// (C131). area is the height of the work area in the pixels of dpi; 0 if Windows does not say.
func windowHeight(area, dpi int) int {
	if area <= 0 || dpi <= 0 {
		return height
	}
	return min(height, area*96/dpi)
}

// workArea is the height of the main screen without the taskbar, and the DPI it is counted in.
func workArea() (area, dpi int) {
	const spiGetWorkArea = 0x0030
	if procGetDpiForSystem.Find() != nil { // before Windows 10 1607
		return 0, 0
	}
	var rect windows.Rect
	if call(procSystemParametersInfoW, spiGetWorkArea, 0, uintptr(unsafe.Pointer(&rect)), 0) == 0 {
		return 0, 0
	}
	return int(rect.Bottom - rect.Top), int(call(procGetDpiForSystem))
}

// appWindow is a top-level window: its handle, title and the exe of its process.
type appWindow struct {
	hwnd    windows.HWND
	title   string
	exe     string
	visible bool
}

// launcher is what OpenWindow needs from Windows; tests replace it (§23.5, C86, C89).
type launcher struct {
	find    func(exe string) string // App Paths lookup, "" if not installed
	start   func(path string, args []string) error
	windows func() []appWindow
	front   func(hwnd windows.HWND)
	// brand gives the window TidySafe's app ID and relaunch properties, so the taskbar shows
	// the sharp app icon instead of Chrome's enlarged favicon (§20.7.1, C90).
	brand func(hwnd windows.HWND)
	// wait and every bound the search for a window Chrome is still opening.
	wait, every time.Duration
	// grace: after a start, Open waits this long for the new window instead of starting Chrome
	// again (C99); started holds the time of the last start.
	grace   time.Duration
	now     func() time.Time
	started *startTime
}

// startTime is when Chrome was last started for the window.
type startTime struct {
	mu sync.Mutex
	at time.Time
}

var system = launcher{find: appPath, start: startReaped, windows: topWindows, front: frontWindow, brand: brandWindow,
	wait: 2 * time.Minute, every: 250 * time.Millisecond, // the title comes after the first login
	grace: 10 * time.Second, now: time.Now, started: &startTime{}}

// ChromeInstalled reports whether Chrome is found through App Paths (setup, §20.3, C85).
func ChromeInstalled() bool { return system.find(chromeExe) != "" }

// OpenWindow brings an open TidySafe window to the front, or shows url in a new app window of
// Chrome (§20.4.6, §20.7.1). Without Chrome it returns pcapp.ErrNoChrome and starts nothing.
//
// The window gets its own browser profile in dataDir\Chrome. Without one, a running browser takes
// the window over and ignores the size argument; it also keeps the user's extensions out of the
// page. The browser is started and reaped, never waited for.
func OpenWindow(url, dataDir string) error { return system.open(url, dataDir) }

func (l launcher) open(url, dataDir string) error {
	if w, ok := pickWindow(l.windows()); ok {
		l.brand(w) // also a window opened by an earlier run of the app
		l.front(w)
		return nil
	}
	p := l.find(chromeExe)
	if p == "" {
		return pcapp.ErrNoChrome
	}
	// Chrome was started a moment ago and its window is not there yet: another click waits for it
	// instead of opening a second window (C99).
	l.started.mu.Lock()
	since := l.now().Sub(l.started.at)
	recent := !l.started.at.IsZero() && since < l.grace
	if !recent {
		l.started.at = l.now()
	}
	l.started.mu.Unlock()
	if recent {
		for waited := since; waited < l.grace; waited += l.every {
			if w, ok := pickWindow(l.windows()); ok {
				l.brand(w)
				l.front(w)
				return nil
			}
			time.Sleep(l.every)
		}
		return nil // the start before has not shown a window; the next click starts again
	}
	if err := l.start(p, appArgs(url, dataDir, chromeProfile, windowHeight(workArea()))); err != nil {
		l.started.mu.Lock()
		l.started.at = time.Time{}
		l.started.mu.Unlock()
		return err
	}
	go l.brandWhenShown()
	return nil
}

// brandWhenShown waits for the window Chrome is opening and brands it; the window gets its
// title "… – TidySafe" when the page has loaded.
func (l launcher) brandWhenShown() {
	for waited := time.Duration(0); waited < l.wait; waited += l.every {
		if w, ok := pickWindow(l.windows()); ok {
			l.brand(w)
			return
		}
		time.Sleep(l.every)
	}
}

// pickWindow finds the TidySafe window: visible, of chrome.exe, titled "… – TidySafe", or still
// loading its page ("127.0.0.1_/…", C99).
func pickWindow(ws []appWindow) (windows.HWND, bool) {
	for _, w := range ws {
		if w.visible && strings.EqualFold(filepath.Base(w.exe), chromeExe) &&
			(strings.HasSuffix(w.title, windowSuffix) || strings.HasPrefix(w.title, loadingPrefix)) {
			return w.hwnd, true
		}
	}
	return 0, false
}

func startReaped(path string, args []string) error {
	cmd := exec.Command(path, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() //nolint:errcheck // reap; the browser may hand off to a running instance and exit
	return nil
}

// frontWindow restores a minimized window and gives it the focus; the page in it stays.
func frontWindow(hwnd windows.HWND) {
	if call(procIsIconic, uintptr(hwnd)) != 0 {
		call(procShowWindow, uintptr(hwnd), swRestore)
	}
	call(procSetForegroundWindow, uintptr(hwnd))
}

var (
	enumWindows   []appWindow // filled by enumCallback; guarded by enumMu
	enumMu        = make(chan struct{}, 1)
	enumCallbackP = syscall.NewCallback(func(hwnd windows.HWND, _ uintptr) uintptr {
		w := appWindow{hwnd: hwnd, visible: call(procIsWindowVisible, uintptr(hwnd)) != 0}
		if w.visible {
			var buf [512]uint16
			n := call(procGetWindowTextW, uintptr(hwnd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
			w.title = windows.UTF16ToString(buf[:n])
			w.exe = windowExe(hwnd)
		}
		enumWindows = append(enumWindows, w)
		return 1 // continue
	})
)

// topWindows lists the top-level windows of this session.
func topWindows() []appWindow {
	enumMu <- struct{}{}
	defer func() { <-enumMu }()
	enumWindows = nil
	call(procEnumWindows, enumCallbackP, 0)
	ws := enumWindows
	enumWindows = nil
	return ws
}

// windowExe is the full path of the program that owns a window, "" if unknown.
func windowExe(hwnd windows.HWND) string {
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil || pid == 0 {
		return ""
	}
	return processExe(pid)
}

// processExe is the full path of a process's program, "" if it cannot be asked.
func processExe(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var buf [windows.MAX_LONG_PATH]uint16
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// appPath finds exe through App Paths (machine-wide first, then per user).
func appPath(exe string) string {
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(root, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\`+exe, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		p, _, err := k.GetStringValue("")
		k.Close()
		if err == nil && p != "" {
			return p
		}
	}
	return ""
}

// PortOwner names the program listening on 127.0.0.1:port or 0.0.0.0:port, "" if Windows does not
// say (§20.4.6, C84). It reads the IPv4 listener table (GetExtendedTcpTable).
func PortOwner(port int) string {
	const afInet, tcpTableOwnerPIDListener = 2, 3
	var size uint32
	call(procGetExtendedTcpTable, 0, uintptr(unsafe.Pointer(&size)), 0, afInet, tcpTableOwnerPIDListener, 0)
	if size == 0 {
		return ""
	}
	buf := make([]byte, size+1024)
	size = uint32(len(buf))
	if r := call(procGetExtendedTcpTable, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, afInet, tcpTableOwnerPIDListener, 0); r != 0 {
		return ""
	}
	pid, ok := listenerPID(buf, port)
	if !ok {
		return ""
	}
	if exe := processExe(pid); exe != "" {
		return filepath.Base(exe)
	}
	return fmt.Sprintf("process %d", pid)
}

// listenerPID reads a MIB_TCPTABLE_OWNER_PID: a count, then rows of six uint32 (state, local
// address, local port in network order, remote address, remote port, owner PID).
func listenerPID(table []byte, port int) (uint32, bool) {
	u32 := func(off int) uint32 {
		return uint32(table[off]) | uint32(table[off+1])<<8 | uint32(table[off+2])<<16 | uint32(table[off+3])<<24
	}
	if len(table) < 4 {
		return 0, false
	}
	n := int(u32(0))
	for i := 0; i < n && 4+(i+1)*24 <= len(table); i++ {
		row := 4 + i*24
		addr := table[row+4 : row+8]
		p := int(table[row+8])<<8 | int(table[row+9])
		local := (addr[0] == 127 && addr[1] == 0 && addr[2] == 0 && addr[3] == 1) || u32(row+4) == 0
		if p == port && local {
			return u32(row + 20), true
		}
	}
	return 0, false
}

var (
	procSHGetPropertyStoreForWindow = shell32.NewProc("SHGetPropertyStoreForWindow")
	pkeyRelaunchCommand             = propertyKey{fmtidAppUserModel, 2} // PKEY_AppUserModel_RelaunchCommand
	pkeyRelaunchIcon                = propertyKey{fmtidAppUserModel, 3} // PKEY_AppUserModel_RelaunchIconResource
	pkeyRelaunchName                = propertyKey{fmtidAppUserModel, 4} // PKEY_AppUserModel_RelaunchDisplayNameResource
)

// brandWindow sets the window's app ID to TidySafe's (the Start menu shortcut's, §20.3 step 9)
// with the relaunch command, name and icon, through the window's property store (C90). Chrome
// builds an app window's icon from a small favicon and enlarges it (blurry at 150 %); with these
// properties the taskbar shows TidySafe's own icon (app.ico, up to 256 px) and groups the window
// as TidySafe. The relaunch properties are set before the app ID, as Windows requires.
func brandWindow(hwnd windows.HWND) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	withCOM(windows.COINIT_APARTMENTTHREADED, func() error { //nolint:errcheck // cosmetic; the window works without it
		var ps unsafe.Pointer
		if hr := call(procSHGetPropertyStoreForWindow, uintptr(hwnd), uintptr(unsafe.Pointer(&iidIPropertyStore)), uintptr(unsafe.Pointer(&ps))); hr != 0 || ps == nil {
			return fmt.Errorf("SHGetPropertyStoreForWindow: HRESULT %#x", hr)
		}
		defer comCall(ps, 2)
		for _, p := range []struct {
			key *propertyKey
			val string
		}{
			{&pkeyRelaunchCommand, `"` + exe + `" open`},
			{&pkeyRelaunchName, "TidySafe"},
			{&pkeyRelaunchIcon, exe + ",0"},
			{&pkeyAppUserModelID, pcapp.AppID},
		} {
			s := ptr(p.val)
			pv := propVariant{VT: vtLPWSTR, Val: unsafe.Pointer(s)}
			comCall(ps, 6, uintptr(unsafe.Pointer(p.key)), uintptr(unsafe.Pointer(&pv))) // SetValue
			runtime.KeepAlive(s)
		}
		comCall(ps, 7) // Commit
		return nil
	})
}

// windowAppID reads a window's app ID ("" if none); tests use it.
func windowAppID(hwnd windows.HWND) string {
	var id string
	withCOM(windows.COINIT_APARTMENTTHREADED, func() error { //nolint:errcheck // test helper
		var ps unsafe.Pointer
		if hr := call(procSHGetPropertyStoreForWindow, uintptr(hwnd), uintptr(unsafe.Pointer(&iidIPropertyStore)), uintptr(unsafe.Pointer(&ps))); hr != 0 || ps == nil {
			return nil
		}
		defer comCall(ps, 2)
		var pv propVariant
		if comCall(ps, 5, uintptr(unsafe.Pointer(&pkeyAppUserModelID)), uintptr(unsafe.Pointer(&pv))) == 0 && pv.VT == vtLPWSTR && pv.Val != nil {
			id = windows.UTF16PtrToString((*uint16)(pv.Val))
		}
		call(procPropVariantClear, uintptr(unsafe.Pointer(&pv)))
		return nil
	})
	return id
}
