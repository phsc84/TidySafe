//go:build windows

package win

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/phsc84/tidysafe/deploy/pc/icons"
	"github.com/phsc84/tidysafe/internal/pcapp"
)

// The entry in the installed apps and the traces, below a key of the test (§20.3.3).
func TestAppEntryAndTraces(t *testing.T) {
	base := `Software\TidySafeTest-` + fmt.Sprint(os.Getpid())
	saved := [3]string{appEntryKey, toastKey, trayKey}
	appEntryKey, toastKey, trayKey = base+`\app`, base+`\toast`, base+`\tray`
	t.Cleanup(func() {
		for _, k := range []string{`\tray\1`, `\tray\2`, `\tray`, `\toast`, `\app`, ""} {
			registry.DeleteKey(registry.CURRENT_USER, base+k)
		}
		appEntryKey, toastKey, trayKey = saved[0], saved[1], saved[2]
	})
	there := func(path string) bool {
		k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
		if err == nil {
			k.Close()
		}
		return err == nil
	}
	if err := errors.Join(DeleteAppEntry(), DeleteTraces()); err != nil {
		t.Errorf("nothing there: %v", err)
	}
	if err := SetAppEntry("1.0", "a.exe", `C:\x`, `"a.exe" uninstall`, 5); err != nil {
		t.Fatal(err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, appEntryKey, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	name, _, _ := k.GetStringValue("DisplayName")
	cmd, _, _ := k.GetStringValue("UninstallString")
	size, _, _ := k.GetIntegerValue("EstimatedSize")
	k.Close()
	if name != "TidySafe" || cmd != `"a.exe" uninstall` || size != 5 {
		t.Errorf("%q %q %d", name, cmd, size)
	}
	for sub, path := range map[string]string{toastKey: "", trayKey + `\1`: `C:\x\tidysafe-pc.exe`, trayKey + `\2`: `C:\x\other.exe`} {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, sub, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		k.SetStringValue("ExecutablePath", path)
		k.Close()
	}
	if err := errors.Join(DeleteAppEntry(), DeleteTraces()); err != nil || there(appEntryKey) || there(toastKey) || there(trayKey+`\1`) || !there(trayKey+`\2`) {
		t.Errorf("%v: app %v, toast %v, own icon %v, other icon %v", err, there(appEntryKey), there(toastKey), there(trayKey+`\1`), there(trayKey+`\2`))
	}
}

// The icon of a tray belongs to the app whatever folder it ran from; no other program's does.
func TestOwnIcon(t *testing.T) {
	for path, want := range map[string]bool{`{6D809377-6AF0-444B-8957-A3773F02200E}\TidySafe\tidysafe-pc.exe`: true, `C:\dev\dist\TidySafe-PC.exe`: true,
		`C:\x\not-tidysafe-pc.exe`: false, `C:\x\desksafe.exe`: false, "": false} {
		if ownIcon(path) != want {
			t.Errorf("%q: %v", path, !want)
		}
	}
}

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
	files := map[string][]byte{}
	for _, name := range pcapp.IconNames {
		b, err := icons.FS.ReadFile(name + ".ico")
		if err != nil {
			t.Fatalf("%s.ico missing: %v", name, err)
		}
		files[name] = b
	}
	// The application icon goes into the resource file (App. I.4), not into icons.FS.
	app, err := os.ReadFile(filepath.Join("..", "..", "..", "assets", "icon", "TidySafe_light.ico"))
	if err != nil {
		t.Fatal(err)
	}
	files["application icon"] = app
	for name, b := range files {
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
	if h, err := iconFromICOFile("program", balloonSize); err != nil {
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

// Windows reports no result, so this only shows that the calls are accepted.
func TestRefreshIcons(t *testing.T) {
	RefreshIcons(filepath.Join(t.TempDir(), "TidySafe.lnk"))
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

// Each entry of the tray menu does what it says.
func TestTrayMenuCommands(t *testing.T) {
	did := make(chan string, 1)
	do := func(name string) func() { return func() { did <- name } }
	tr := &Tray{h: Handlers{Open: do("open"), Reconnect: do("reconnect"), EditRules: do("rules"), EditSettings: do("mac"), EditPCSettings: do("pc"),
		UpdateMac: do("update"), OpenLog: do("log"), About: do("about"), Quit: do("quit"),
		SetShowNotifications: func(on bool) { did <- fmt.Sprint("show ", on) }, SetOpenAtLogon: func(on bool) { did <- fmt.Sprint("logon ", on) }}}
	for cmd, want := range map[int]string{menuOpen: "open", menuReconnect: "reconnect", menuEditRules: "rules", menuEditSettings: "mac", menuEditPCSettings: "pc",
		menuUpdateMac: "update", menuOpenLog: "log", menuAbout: "about", menuQuit: "quit", menuShowNotifications: "show false", menuOpenAtLogon: "logon true"} {
		tr.chosen(cmd, true, false)
		select {
		case got := <-did:
			if got != want {
				t.Errorf("entry %d: %s, want %s", cmd, got, want)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("entry %d does nothing, want %s", cmd, want)
		}
	}
}
