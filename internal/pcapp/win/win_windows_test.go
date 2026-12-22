//go:build windows

package win

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/phsc84/tidysafe/deploy/pc/icons"
	"github.com/phsc84/tidysafe/internal/pcapp"
)

func TestDPAPI(t *testing.T) {
	secret := []byte("ts_example-token-0123456789")
	blob, err := DPAPI{}.Protect(secret)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, secret) {
		t.Fatal("the blob holds the clear text")
	}
	got, err := DPAPI{}.Unprotect(blob)
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("round trip: %q %v", got, err)
	}
	// The app's entropy is part of the blob: without it, it does not open.
	if _, err := dpapi(false, blob, nil); err == nil {
		t.Error("a blob with the app's entropy opened without it")
	}
	blob[len(blob)-1] ^= 1
	if _, err := (DPAPI{}).Unprotect(blob); err == nil {
		t.Error("a damaged blob opened")
	}
	// Key and token files through the real DPAPI.
	dir := t.TempDir()
	k, _ := pcapp.NewKey()
	if err := pcapp.SaveKey(DPAPI{}, filepath.Join(dir, "key.dpapi"), k); err != nil {
		t.Fatal(err)
	}
	if got, err := pcapp.LoadKey(DPAPI{}, filepath.Join(dir, "key.dpapi")); err != nil || !got.Equal(k) {
		t.Errorf("key: %v", err)
	}
}

func TestIcons(t *testing.T) {
	for _, name := range append(slices.Clone(pcapp.IconNames), "app") {
		b, err := icons.FS.ReadFile(name + ".ico")
		if err != nil {
			t.Fatalf("%s.ico missing: %v", name, err)
		}
		for _, size := range []int{16, 20, 24, 32, 48} {
			img, err := pickICO(b, size)
			if err != nil || !bytes.HasPrefix(img, []byte("\x89PNG")) {
				t.Errorf("%s at %d: %v", name, size, err)
			}
			h, err := iconFromICO(b, size)
			if err != nil {
				t.Errorf("%s at %d: %v", name, size, err)
				continue
			}
			call(procDestroyIcon, uintptr(h))
		}
	}
	// The balloon icon is at least the large-icon size: with NIIF_LARGE_ICON and a small icon,
	// Windows drops the balloon without an error. Every state icon holds the balloonSize image,
	// so the balloon stays sharp on high-resolution screens (C77).
	if size := systemSize(smCXIcon, 32); size < 32 || size > balloonSize {
		t.Errorf("large-icon size %d", size)
	}
	for _, name := range pcapp.IconNames {
		b, _ := icons.FS.ReadFile(name + ".ico")
		img, err := pickICO(b, balloonSize)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if c, err := png.DecodeConfig(bytes.NewReader(img)); err != nil || c.Width != balloonSize {
			t.Errorf("%s: balloon image %d px (%v), want %d", name, c.Width, err, balloonSize)
		}
	}
	if h, err := iconFromICOFile(pcapp.IconNames[pcapp.IconConnected], balloonSize); err != nil {
		t.Errorf("balloon icon: %v", err)
	} else {
		call(procDestroyIcon, uintptr(h))
	}
	hs, err := loadIcons(systemSize(smCXSmIcon, 16))
	if err != nil || len(hs) != len(pcapp.IconNames) {
		t.Errorf("state icons: %d, %v", len(hs), err)
	}
	for _, h := range hs {
		call(procDestroyIcon, uintptr(h))
	}
	if _, err := pickICO([]byte("not an icon"), 16); err == nil {
		t.Error("garbage accepted")
	}
}

func TestAppArgs(t *testing.T) {
	got := appArgs("http://127.0.0.1:8484/", `C:\Users\me\AppData\Local\TidySafe`, "Chrome", 900)
	want := []string{"--app=http://127.0.0.1:8484/", "--window-size=1000,900", `--user-data-dir=C:\Users\me\AppData\Local\TidySafe\Chrome`,
		"--no-first-run", "--no-default-browser-check"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

// The window is 900 high, less where the screen is lower (C131).
func TestWindowHeight(t *testing.T) {
	for _, c := range []struct{ area, dpi, want int }{{1032, 96, 900}, {2112, 192, 900}, {1020, 120, 816}, {728, 96, 728}, {0, 0, 900}} {
		if got := windowHeight(c.area, c.dpi); got != c.want {
			t.Errorf("work area %d at %d dpi: %d, want %d", c.area, c.dpi, got, c.want)
		}
	}
	if area, dpi := workArea(); area < 300 || dpi < 96 {
		t.Errorf("work area %d at %d dpi", area, dpi)
	}
}

func TestCreateShortcut(t *testing.T) {
	lnk := filepath.Join(t.TempDir(), "TidySafe.lnk")
	target := filepath.Join(os.Getenv("WINDIR"), "System32", "notepad.exe")
	if err := CreateShortcut(lnk, target, "open", "TidySafe test", false); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(lnk)
	if err != nil || len(b) < 76 || b[0] != 0x4C { // ShellLinkHeader: HeaderSize 0x4C
		t.Fatalf("not a .lnk: %v", err)
	}
	if !strings.Contains(strings.ToLower(string(utf16le(b))), "notepad.exe") {
		t.Error("target not in the shortcut")
	}
}

func utf16le(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i+1 < len(b); i += 2 {
		if b[i+1] == 0 && b[i] != 0 {
			out = append(out, b[i])
		}
	}
	return append(out, b...)
}

func TestInstanceMutex(t *testing.T) {
	// The test binary is no TidySafe instance, so the first call takes the mutex unless the app
	// runs on this PC; the second call in the same process sees it as taken.
	first, err := AcquireInstance()
	if err != nil {
		t.Fatal(err)
	}
	second, err := AcquireInstance()
	if err != nil || !second {
		t.Errorf("second acquire: running %v, %v (first %v)", second, err, first)
	}
}

// The Start menu shortcut carries the app ID and the toast activator ID, read back through
// IPropertyStore; the desktop one carries neither (§20.3 step 9, C79).
func TestShortcutToastIDs(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(os.Getenv("WINDIR"), "System32", "notepad.exe")
	want, _ := windows.GUIDFromString(pcapp.ToastActivatorCLSID)
	for _, c := range []struct {
		toast bool
		id    string
		clsid windows.GUID
	}{{true, pcapp.AppID, want}, {false, "", windows.GUID{}}} {
		lnk := filepath.Join(dir, fmt.Sprintf("toast-%v.lnk", c.toast))
		if err := CreateShortcut(lnk, target, "open", "TidySafe test", c.toast); err != nil {
			t.Fatal(err)
		}
		var id string
		var clsid windows.GUID
		err := withCOM(windows.COINIT_MULTITHREADED, func() (err error) {
			id, clsid, err = ShortcutToastIDs(lnk)
			return err
		})
		if err != nil || id != c.id || clsid != c.clsid {
			t.Errorf("toast %v: app ID %q, CLSID %v, %v", c.toast, id, clsid, err)
		}
	}
	err := withCOM(windows.COINIT_MULTITHREADED, func() error {
		_, _, err := ShortcutToastIDs(filepath.Join(dir, "missing.lnk"))
		return err
	})
	if !errors.Is(err, ErrShortcutNotForToasts) {
		t.Errorf("missing shortcut: %v", err)
	}
}

// The toast is built through WinRT from the fixed template, with tag and group, without showing
// it: this checks the classes, interface IDs and vtable slots on this Windows (C79).
func TestBuildToast(t *testing.T) {
	err := withCOM(windows.COINIT_MULTITHREADED, func() error {
		var w winrt
		defer w.release()
		toast, err := w.buildToast(pcapp.KindSummary, `TidySafe: 3 filed <&>`, "1 by rule")
		if err != nil {
			return err
		}
		t2, err := w.query(toast, &iidToastNotification2, "IToastNotification2")
		if err != nil {
			return err
		}
		for _, c := range []struct {
			slot int
			want string
		}{{7, "summary"}, {9, pcapp.ToastGroup}} { // get_Tag, get_Group
			var h hstring
			if hr := comCall(t2, c.slot, uintptr(unsafe.Pointer(&h))); hr != 0 {
				return fmt.Errorf("slot %d: HRESULT %#x", c.slot, hr)
			}
			var n uint32
			p := call(procWindowsGetStringRawBuffer, uintptr(h), uintptr(unsafe.Pointer(&n)))
			got := windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&p))) // PCWSTR return value
			h.free()
			if got != c.want {
				return fmt.Errorf("slot %d: %q, want %q", c.slot, got, c.want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// *Open* brings an open TidySafe window to the front and starts no browser; without one it starts
// Chrome; windows of other programs and normal Chrome windows are ignored; without Chrome it
// starts nothing (§20.4.6, §20.7.1, C86, C89).
func TestLauncher(t *testing.T) {
	const chrome = `C:\Program Files\Google\Chrome\Application\chrome.exe`
	type run struct {
		fronted windows.HWND
		started []string
		branded chan windows.HWND
	}
	newLauncher := func(found string, ws []appWindow, r *run) launcher {
		return launcher{
			find:    func(exe string) string { return map[string]string{chromeExe: found}[exe] },
			start:   func(p string, a []string) error { r.started = append([]string{p}, a...); return nil },
			windows: func() []appWindow { return ws },
			front:   func(h windows.HWND) { r.fronted = h },
			brand:   func(h windows.HWND) { r.branded <- h },
			wait:    time.Second, every: time.Millisecond,
			grace: 200 * time.Millisecond, now: time.Now, started: &startTime{},
		}
	}
	others := []appWindow{
		{hwnd: 1, title: "Inbox – TidySafe", exe: `C:\Windows\notepad.exe`, visible: true},                        // another program
		{hwnd: 2, title: "Since – TidySafe – Google Chrome", exe: chrome, visible: true},                          // a normal Chrome window
		{hwnd: 3, title: "Since – TidySafe", exe: chrome, visible: false},                                         // hidden
		{hwnd: 4, title: "DeskSafe", exe: `C:\Program Files\Google\Chrome\Application\CHROME.EXE`, visible: true}, // another app window
	}
	r := run{branded: make(chan windows.HWND, 1)}
	if err := newLauncher(chrome, append(slices.Clone(others), appWindow{hwnd: 9, title: "Review – TidySafe", exe: chrome, visible: true}), &r).
		open("http://127.0.0.1:8484/", `C:\data`); err != nil || r.fronted != 9 || r.started != nil {
		t.Errorf("window present: %v, fronted %v, started %v", err, r.fronted, r.started)
	}
	if h := <-r.branded; h != 9 {
		t.Errorf("branded %v, want the fronted window", h)
	}
	// Chrome opens the window a moment later: it is branded when it appears (C90).
	r = run{branded: make(chan windows.HWND, 1)}
	var shown []appWindow
	var shownMu sync.Mutex
	l := newLauncher(chrome, nil, &r)
	l.windows = func() []appWindow { shownMu.Lock(); defer shownMu.Unlock(); return shown }
	go func() {
		time.Sleep(20 * time.Millisecond)
		shownMu.Lock()
		shown = append(slices.Clone(others), appWindow{hwnd: 7, title: "Since – TidySafe", exe: chrome, visible: true})
		shownMu.Unlock()
	}()
	if err := l.open("http://127.0.0.1:8484/", `C:\data`); err != nil || r.fronted != 0 ||
		len(r.started) == 0 || r.started[0] != chrome || r.started[1] != "--app=http://127.0.0.1:8484/" || !slices.Contains(r.started, `--user-data-dir=C:\data\Chrome`) {
		t.Errorf("no window: %v, fronted %v, started %v", err, r.fronted, r.started)
	}
	select {
	case h := <-r.branded:
		if h != 7 {
			t.Errorf("branded %v, want the new window", h)
		}
	case <-time.After(2 * time.Second):
		t.Error("the new window was not branded")
	}
	r = run{branded: make(chan windows.HWND, 1)}
	if err := newLauncher("", others, &r).open("http://127.0.0.1:8484/", `C:\data`); !errors.Is(err, pcapp.ErrNoChrome) || r.started != nil {
		t.Errorf("no Chrome: %v, started %v", err, r.started)
	}
}

// The window list of this session can be read; the test's own console or desktop has windows.
func TestTopWindows(t *testing.T) {
	ws := topWindows()
	if len(ws) == 0 {
		t.Fatal("no top-level windows")
	}
	if len(topWindows()) == 0 {
		t.Error("second enumeration empty")
	}
}

// PortOwner names the program holding the port: here the test binary itself (C84).
func TestPortOwner(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	self, _ := os.Executable()
	if got := PortOwner(port); !strings.EqualFold(got, filepath.Base(self)) {
		t.Errorf("PortOwner(%d) = %q, want %q", port, got, filepath.Base(self))
	}
	ln.Close()
	if got := PortOwner(port); got != "" {
		t.Errorf("closed port: %q", got)
	}
}

// A window gets TidySafe's app ID, so the taskbar shows the app icon (C90).
func TestBrandWindow(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h := call(procCreateWindowExW, 0, uintptr(unsafe.Pointer(ptr("STATIC"))), uintptr(unsafe.Pointer(ptr("Brand test – TidySafe"))), 0, 0, 0, 100, 100, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal("CreateWindowExW failed")
	}
	defer call(procDestroyWindow, h)
	if id := windowAppID(windows.HWND(h)); id != "" {
		t.Fatalf("new window has app ID %q", id)
	}
	brandWindow(windows.HWND(h))
	if id := windowAppID(windows.HWND(h)); id != pcapp.AppID {
		t.Errorf("app ID %q, want %q", id, pcapp.AppID)
	}
}

// TestTrayIconComesBack: an icon update Windows refuses is not lost (C98). Here the icon is deleted
// behind the tray's back, so NIM_MODIFY fails; the tray reports it, adds the icon again with the
// current state, and reports the recovery.
func TestTrayIconComesBack(t *testing.T) {
	var mu sync.Mutex
	var results []error
	tr := &Tray{class: ClassName + "IconTest", tip: "TidySafe test",
		h: Handlers{IconResult: func(err error) { mu.Lock(); results = append(results, err); mu.Unlock() }}}
	done := make(chan struct{})
	err := tr.Run(func() {
		defer close(done)
		defer tr.Close()
		tr.remove() // Shell_NotifyIcon works from any thread: the icon is gone
		tr.SetIcon(pcapp.IconDaemonDown, "TidySafe test: daemon down")
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			n := len(results)
			mu.Unlock()
			if n >= 2 {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(results) != 2 || results[0] == nil || results[1] != nil {
		t.Fatalf("IconResult calls = %v, want [refused, recovered]", results)
	}
	if tr.failures != 0 {
		t.Errorf("failures = %d after the recovery, want 0", tr.failures)
	}
}

// TestLauncherWhileLoading: a window still loading its page is the TidySafe window, and clicks
// right after a start wait for the new window instead of opening another one (C99).
func TestLauncherWhileLoading(t *testing.T) {
	const chrome = `C:\Program Files\Google\Chrome\Application\chrome.exe`
	loading := appWindow{hwnd: 5, title: "127.0.0.1_/", exe: chrome, visible: true}
	if h, ok := pickWindow([]appWindow{{hwnd: 6, title: "127.0.0.1_/", exe: `C:\x\notepad.exe`, visible: true}, loading}); !ok || h != 5 {
		t.Errorf("loading window: %v %v, want 5", h, ok)
	}

	var mu sync.Mutex
	var shown []appWindow
	starts, fronted := 0, windows.HWND(0)
	clock := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	l := launcher{
		find:    func(string) string { return chrome },
		start:   func(string, []string) error { mu.Lock(); starts++; mu.Unlock(); return nil },
		windows: func() []appWindow { mu.Lock(); defer mu.Unlock(); return slices.Clone(shown) },
		front:   func(h windows.HWND) { mu.Lock(); fronted = h; mu.Unlock() },
		brand:   func(windows.HWND) {},
		wait:    50 * time.Millisecond, every: time.Millisecond,
		grace: 10 * time.Second, now: func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }, started: &startTime{},
	}
	if err := l.open("http://127.0.0.1:8484/", `C:\data`); err != nil || starts != 1 {
		t.Fatalf("first click: %v, starts %d", err, starts)
	}
	go func() { // the window appears while the second click waits
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		shown = []appWindow{loading}
		mu.Unlock()
	}()
	mu.Lock()
	clock = clock.Add(2 * time.Second)
	mu.Unlock()
	if err := l.open("http://127.0.0.1:8484/", `C:\data`); err != nil || starts != 1 || fronted != 5 {
		t.Errorf("second click 2 s later: %v, starts %d, fronted %v; want no new start, window 5 in front", err, starts, fronted)
	}
	mu.Lock()
	shown, clock = nil, clock.Add(20*time.Second) // the window was closed; much later
	mu.Unlock()
	if err := l.open("http://127.0.0.1:8484/", `C:\data`); err != nil || starts != 2 {
		t.Errorf("click after the grace period: %v, starts %d, want a new start", err, starts)
	}
}
