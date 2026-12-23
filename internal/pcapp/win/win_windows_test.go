//go:build windows

package win

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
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
