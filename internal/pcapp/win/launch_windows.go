//go:build windows

// Copied from DeskSafe's internal/launch (launch_windows.go), SPEC §20.8: a change to one copy is
// made to the other. Differences: no saved window place (the window is always 1000 × 720, §18.7),
// and the arguments are built by appArgs so they can be tested.

package win

import (
	"fmt"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// browsers in the order of D24 (DeskSafe AR-2), with the name of each one's profile folder.
var browsers = []struct{ exe, profile string }{
	{"chrome.exe", "Chrome"},
	{"msedge.exe", "Edge"},
}

// Default window size of the app window in DIPs.
const width, height = 1000, 720

// appArgs are the arguments of the app window (§20.7.1).
func appArgs(url, dataDir, profile string) []string {
	return []string{"--app=" + url, fmt.Sprintf("--window-size=%d,%d", width, height), "--user-data-dir=" + filepath.Join(dataDir, profile),
		"--no-first-run", "--no-default-browser-check"}
}

// OpenWindow shows url in an app window of Chrome, else Edge, else the default browser (§20.7.1).
//
// The window gets its own browser profile in dataDir\Chrome or dataDir\Edge. Without one, a
// running browser takes the window over and ignores the size argument; it also keeps the user's
// extensions out of the page. The browser is started and reaped, never waited for.
func OpenWindow(url, dataDir string) error {
	for _, b := range browsers {
		p := appPath(b.exe)
		if p == "" {
			continue
		}
		cmd := exec.Command(p, appArgs(url, dataDir, b.profile)...)
		if err := cmd.Start(); err == nil {
			go cmd.Wait() //nolint:errcheck // reap; the browser may hand off to a running instance and exit
			return nil
		}
	}
	return windows.ShellExecute(0, windows.StringToUTF16Ptr("open"), windows.StringToUTF16Ptr(url), nil, nil, windows.SW_SHOWNORMAL)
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
