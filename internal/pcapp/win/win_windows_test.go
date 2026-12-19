//go:build windows

package win

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
	got := appArgs("http://127.0.0.1:8484/since", `C:\Users\me\AppData\Local\TidySafe`, "Chrome")
	want := []string{"--app=http://127.0.0.1:8484/since", "--window-size=1000,720", `--user-data-dir=C:\Users\me\AppData\Local\TidySafe\Chrome`,
		"--no-first-run", "--no-default-browser-check"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestCreateShortcut(t *testing.T) {
	lnk := filepath.Join(t.TempDir(), "TidySafe.lnk")
	target := filepath.Join(os.Getenv("WINDIR"), "System32", "notepad.exe")
	if err := CreateShortcut(lnk, target, "open", "TidySafe test"); err != nil {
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
