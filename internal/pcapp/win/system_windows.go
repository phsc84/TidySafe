//go:build windows

package win

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// --- Single instance (§20.4.1) ---

// MutexName is the per-session single-instance mutex.
const MutexName = `Local\TidySafePC`

// AcquireInstance takes the mutex; running is true when another instance holds it. The handle
// stays open for the life of the process.
func AcquireInstance() (running bool, err error) {
	_, err = windows.CreateMutex(nil, false, ptr(MutexName))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return true, nil
	}
	return false, err
}

// WaitGone waits until no instance window exists; false after the timeout.
func WaitGone(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for FindInstance() != 0 {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
	return true
}

// --- DPAPI (§20.6) ---

// dpapiEntropy is the app-specific entropy of every blob. It must never change, or existing
// key.dpapi and token.dpapi files become unreadable (§20.6).
var dpapiEntropy = []byte("TidySafe PC app / DPAPI entropy / v1")

const cryptProtectUIForbidden = 0x1

// DPAPI protects data for the current Windows user (user scope, no UI, fixed entropy).
type DPAPI struct{}

func (DPAPI) Protect(plain []byte) ([]byte, error) { return dpapi(true, plain, dpapiEntropy) }

func (DPAPI) Unprotect(blob []byte) ([]byte, error) { return dpapi(false, blob, dpapiEntropy) }

func dpapi(protect bool, data, entropy []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("DPAPI: no data")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var ent *windows.DataBlob
	if len(entropy) > 0 {
		ent = &windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, ptr("TidySafe"), ent, 0, nil, cryptProtectUIForbidden, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, ent, 0, nil, cryptProtectUIForbidden, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	res := make([]byte, out.Size)
	copy(res, unsafe.Slice(out.Data, out.Size))
	clear(unsafe.Slice(out.Data, out.Size))
	return res, nil
}

// --- Process and shell ---

// Elevated reports whether the process runs with an elevated token; setup refuses then (§20.3).
func Elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// MessageBox shows a native message box titled "TidySafe" (start errors, §20.4.1; alerts).
func MessageBox(text string, isError bool) {
	flags := uint32(windows.MB_OK | windows.MB_ICONWARNING | windows.MB_SETFOREGROUND)
	if isError {
		flags = windows.MB_OK | windows.MB_ICONERROR | windows.MB_SETFOREGROUND
	}
	windows.MessageBox(0, ptr(text), ptr("TidySafe"), flags)
}

// ShellOpen opens a file or URL with its default program (Open log; the default browser).
func ShellOpen(target string) error {
	return windows.ShellExecute(0, ptr("open"), ptr(target), nil, nil, windows.SW_SHOWNORMAL)
}

// StartProgram starts exe with args without waiting (setup's last step starts the installed
// app, §20.3 step 10). The arguments are fixed words, never user input.
func StartProgram(exe string, args ...string) error {
	return windows.ShellExecute(0, ptr("open"), ptr(exe), ptr(strings.Join(args, " ")), ptr(filepath.Dir(exe)), windows.SW_SHOWNORMAL)
}

// WatchAddressChanges calls fn after every change of the PC's network addresses
// (NotifyAddrChange, §20.4.3). It runs until the process ends.
func WatchAddressChanges(fn func()) {
	go func() {
		for {
			if r := call(procNotifyAddrChange, 0, 0); r != 0 {
				return // NO_ERROR is 0; anything else: give up quietly
			}
			time.Sleep(2 * time.Second) // let the burst of changes settle
			fn()
		}
	}()
}

// --- Registry (HKCU only, §20.3 step 9) ---

const (
	runKey     = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue   = "TidySafe"
	classesKey = `Software\Classes\`
)

// SetRunEntry writes the Run entry that starts the app at logon.
func SetRunEntry(command string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(runValue, command)
}

// RunEntry returns the Run entry ("" if none).
func RunEntry() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(runValue)
	return v
}

// DeleteRunEntry removes the Run entry.
func DeleteRunEntry() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	if err := k.DeleteValue(runValue); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// SetProtocol registers name: with the command (no %1: the URL is ignored, §20.3).
func SetProtocol(name, command, icon string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, classesKey+name, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue("", "URL:TidySafe"); err != nil {
		return err
	}
	if err := k.SetStringValue("URL Protocol", ""); err != nil {
		return err
	}
	ik, _, err := registry.CreateKey(registry.CURRENT_USER, classesKey+name+`\DefaultIcon`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	ik.SetStringValue("", icon)
	ik.Close()
	ck, _, err := registry.CreateKey(registry.CURRENT_USER, classesKey+name+`\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer ck.Close()
	return ck.SetStringValue("", command)
}

// ProtocolCommand returns the registered command of name: ("" if none).
func ProtocolCommand(name string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, classesKey+name+`\shell\open\command`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue("")
	return v
}

// DeleteProtocol removes name: and its subkeys.
func DeleteProtocol(name string) error {
	for _, sub := range []string{`\shell\open\command`, `\shell\open`, `\shell`, `\DefaultIcon`, ""} {
		err := registry.DeleteKey(registry.CURRENT_USER, classesKey+name+sub)
		if err != nil && !errors.Is(err, registry.ErrNotExist) && !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return err
		}
	}
	return nil
}

// Tests put keys of their own here.
var (
	appEntryKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\TidySafe`
	toastKey    = `Software\Microsoft\Windows\CurrentVersion\Notifications\Settings\` + pcapp.AppID
	trayKey     = `Control Panel\NotifyIconSettings`
)

// SetAppEntry writes TidySafe's entry in Settings, Apps, Installed apps (§20.3, C146).
func SetAppEntry(version, icon, folder, uninstall string, sizeKB uint32) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, appEntryKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	for _, v := range [][2]string{{"DisplayName", "TidySafe"}, {"DisplayVersion", version}, {"Publisher", "TidySafe"}, {"DisplayIcon", icon},
		{"InstallLocation", folder}, {"UninstallString", uninstall}} {
		if err := k.SetStringValue(v[0], v[1]); err != nil {
			return err
		}
	}
	for name, v := range map[string]uint32{"NoModify": 1, "NoRepair": 1, "EstimatedSize": sizeKB} {
		if err := k.SetDWordValue(name, v); err != nil {
			return err
		}
	}
	return nil
}

// DeleteAppEntry removes it.
func DeleteAppEntry() error { return deleteKey(appEntryKey) }

func deleteKey(path string) error {
	err := registry.DeleteKey(registry.CURRENT_USER, path)
	if errors.Is(err, registry.ErrNotExist) || errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	return err
}

// DeleteTraces deletes what Windows keeps for the app: the settings of its notifications, and those of its
// tray icon, one key for each path the program was started from.
func DeleteTraces() error {
	errs := []error{deleteKey(toastKey)}
	k, err := registry.OpenKey(registry.CURRENT_USER, trayKey, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return errors.Join(errs...) // an older Windows has no such key
	}
	names, _ := k.ReadSubKeyNames(-1)
	k.Close()
	for _, n := range names {
		s, err := registry.OpenKey(registry.CURRENT_USER, trayKey+`\`+n, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		path, _, _ := s.GetStringValue("ExecutablePath")
		s.Close()
		if ownIcon(path) {
			errs = append(errs, deleteKey(trayKey+`\`+n))
		}
	}
	return errors.Join(errs...)
}

// ownIcon: the path of a tray icon is this app's.
func ownIcon(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), `\`+pcapp.ExeName)
}

// --- Folders and shortcuts ---

// Folders are the shell folders setup writes to (§20.3).
type Folders struct{ Desktop, Programs string }

// KnownFolders returns the user's Desktop and Start menu Programs folders.
func KnownFolders() (Folders, error) {
	d, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil {
		return Folders{}, err
	}
	p, err := windows.KnownFolderPath(windows.FOLDERID_Programs, 0)
	if err != nil {
		return Folders{}, err
	}
	return Folders{Desktop: d, Programs: p}, nil
}

var (
	clsidShellLink     = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIShellLinkW     = windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPersistFile    = windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPropertyStore  = windows.GUID{Data1: 0x886D8EEB, Data2: 0x8CF2, Data3: 0x4446, Data4: [8]byte{0x8D, 0x02, 0xCD, 0xBA, 0x1D, 0xBD, 0xCF, 0x99}}
	fmtidAppUserModel  = windows.GUID{Data1: 0x9F4C2855, Data2: 0x9F79, Data3: 0x4B39, Data4: [8]byte{0xA8, 0xD0, 0xE1, 0xD4, 0x2D, 0xE1, 0xD5, 0xF3}}
	pkeyAppUserModelID = propertyKey{fmtidAppUserModel, 5}  // PKEY_AppUserModel_ID
	pkeyToastActivator = propertyKey{fmtidAppUserModel, 26} // PKEY_AppUserModel_ToastActivatorCLSID
)

// propertyKey is PROPERTYKEY.
type propertyKey struct {
	FmtID windows.GUID
	PID   uint32
}

// propVariant is PROPVARIANT (24 bytes on amd64) for VT_LPWSTR and VT_CLSID, whose value is a pointer.
type propVariant struct {
	VT  uint16
	_   [3]uint16
	Val unsafe.Pointer
	_   uintptr
}

const (
	vtEmpty  = 0
	vtLPWSTR = 31
	vtCLSID  = 72
)

// withCOM runs fn on a locked thread with COM initialized in the given apartment.
func withCOM(coinit uint32, fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const sFalse, rpcEChangedMode = windows.Errno(1), windows.Errno(0x80010106)
	switch err := windows.CoInitializeEx(0, coinit); err {
	case nil, sFalse:
		defer windows.CoUninitialize()
	case rpcEChangedMode: // COM is already up on this thread in another mode; usable as it is
	default:
		return fmt.Errorf("COM: %w", err)
	}
	return fn()
}

// newShellLink creates a ShellLink object and its IPersistFile; release both with comCall(x, 2).
func newShellLink() (link, pf unsafe.Pointer, err error) {
	const clsctxInprocServer = 1
	if hr := call(procCoCreateInstance, uintptr(unsafe.Pointer(&clsidShellLink)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIShellLinkW)), uintptr(unsafe.Pointer(&link))); hr != 0 || link == nil {
		return nil, nil, fmt.Errorf("ShellLink: HRESULT %#x", hr)
	}
	if hr := comCall(link, 0, uintptr(unsafe.Pointer(&iidIPersistFile)), uintptr(unsafe.Pointer(&pf))); hr != 0 || pf == nil {
		comCall(link, 2)
		return nil, nil, fmt.Errorf("IPersistFile: HRESULT %#x", hr)
	}
	return link, pf, nil
}

// CreateShortcut writes a .lnk to target with arguments, through IShellLinkW and IPersistFile.
// With toast, it also carries the app ID and the toast activator ID that toasts need (§20.3
// step 9, §20.7.4, C79), through the link's IPropertyStore.
func CreateShortcut(lnk, target, args, description string, toast bool) error {
	return withCOM(windows.COINIT_APARTMENTTHREADED, func() error {
		link, pf, err := newShellLink()
		if err != nil {
			return err
		}
		defer comCall(link, 2) // Release
		defer comCall(pf, 2)
		// IShellLinkW: 7 SetDescription, 9 SetWorkingDirectory, 11 SetArguments, 17 SetIconLocation, 20 SetPath
		for _, c := range []struct {
			i int
			s string
		}{{20, target}, {11, args}, {7, description}, {9, filepath.Dir(target)}} {
			if hr := comCall(link, c.i, uintptr(unsafe.Pointer(ptr(c.s)))); hr != 0 {
				return fmt.Errorf("IShellLinkW method %d: HRESULT %#x", c.i, hr)
			}
		}
		if hr := comCall(link, 17, uintptr(unsafe.Pointer(ptr(target))), 0); hr != 0 {
			return fmt.Errorf("SetIconLocation: HRESULT %#x", hr)
		}
		if toast {
			if err := setToastProperties(link); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(filepath.Dir(lnk), 0o755); err != nil {
			return err
		}
		if hr := comCall(pf, 6, uintptr(unsafe.Pointer(ptr(lnk))), 1); hr != 0 { // Save(path, TRUE)
			return fmt.Errorf("saving %s: HRESULT %#x", lnk, hr)
		}
		return nil
	})
}

// setToastProperties sets PKEY_AppUserModel_ID and PKEY_AppUserModel_ToastActivatorCLSID.
func setToastProperties(link unsafe.Pointer) error {
	clsid, err := windows.GUIDFromString(pcapp.ToastActivatorCLSID)
	if err != nil {
		return err
	}
	var ps unsafe.Pointer
	if hr := comCall(link, 0, uintptr(unsafe.Pointer(&iidIPropertyStore)), uintptr(unsafe.Pointer(&ps))); hr != 0 || ps == nil {
		return fmt.Errorf("IPropertyStore: HRESULT %#x", hr)
	}
	defer comCall(ps, 2)
	id := ptr(pcapp.AppID)
	// IPropertyStore: 5 GetValue, 6 SetValue, 7 Commit
	for _, p := range []struct {
		key *propertyKey
		pv  propVariant
	}{
		{&pkeyAppUserModelID, propVariant{VT: vtLPWSTR, Val: unsafe.Pointer(id)}},
		{&pkeyToastActivator, propVariant{VT: vtCLSID, Val: unsafe.Pointer(&clsid)}},
	} {
		if hr := comCall(ps, 6, uintptr(unsafe.Pointer(p.key)), uintptr(unsafe.Pointer(&p.pv))); hr != 0 {
			return fmt.Errorf("IPropertyStore.SetValue %d: HRESULT %#x", p.key.PID, hr)
		}
	}
	runtime.KeepAlive(id)
	runtime.KeepAlive(&clsid)
	if hr := comCall(ps, 7); hr != 0 {
		return fmt.Errorf("IPropertyStore.Commit: HRESULT %#x", hr)
	}
	return nil
}

// ErrShortcutNotForToasts says that the Start menu shortcut is missing or does not carry TidySafe's app
// ID and toast activator ID, so Windows would accept a toast without showing it (§20.7.4).
var ErrShortcutNotForToasts = errors.New("the Start menu shortcut is missing or has no TidySafe app ID (run setup)")

// ShortcutToastIDs reads the app ID and the toast activator ID of a .lnk ("" and a zero GUID
// when not set). The caller has COM initialized on a locked thread.
func ShortcutToastIDs(lnk string) (appID string, clsid windows.GUID, err error) {
	link, pf, err := newShellLink()
	if err != nil {
		return "", clsid, err
	}
	defer comCall(link, 2)
	defer comCall(pf, 2)
	const stgmRead = 0
	if hr := comCall(pf, 5, uintptr(unsafe.Pointer(ptr(lnk))), stgmRead); hr != 0 { // Load
		return "", clsid, fmt.Errorf("%w: %s: HRESULT %#x", ErrShortcutNotForToasts, lnk, hr)
	}
	var ps unsafe.Pointer
	if hr := comCall(link, 0, uintptr(unsafe.Pointer(&iidIPropertyStore)), uintptr(unsafe.Pointer(&ps))); hr != 0 || ps == nil {
		return "", clsid, fmt.Errorf("IPropertyStore: HRESULT %#x", hr)
	}
	defer comCall(ps, 2)
	for _, key := range []*propertyKey{&pkeyAppUserModelID, &pkeyToastActivator} {
		var pv propVariant
		if hr := comCall(ps, 5, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&pv))); hr != 0 {
			return "", clsid, fmt.Errorf("IPropertyStore.GetValue %d: HRESULT %#x", key.PID, hr)
		}
		switch {
		case pv.VT == vtLPWSTR && key == &pkeyAppUserModelID && pv.Val != nil:
			appID = windows.UTF16PtrToString((*uint16)(pv.Val))
		case pv.VT == vtCLSID && key == &pkeyToastActivator && pv.Val != nil:
			clsid = *(*windows.GUID)(pv.Val)
		}
		call(procPropVariantClear, uintptr(unsafe.Pointer(&pv)))
	}
	return appID, clsid, nil
}

// --- Consoles (§20.4.1) ---

// Console is where status, diag, version and setup --plan write to.
type Console struct {
	out      *os.File
	redirect bool // stdout is a file or a pipe
}

// AttachConsole uses the caller's console, or allocates one if there is none (status, diag).
func AttachConsole() (*Console, error) {
	if h, err := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE); err == nil && h != 0 && h != windows.InvalidHandle {
		if t, _ := windows.GetFileType(h); t == windows.FILE_TYPE_DISK || t == windows.FILE_TYPE_PIPE {
			return &Console{out: os.NewFile(uintptr(h), "stdout"), redirect: true}, nil
		}
	}
	const attachParentProcess = ^uintptr(0)
	if call(procAttachConsole, attachParentProcess) == 0 {
		if r, _, err := procAllocConsole.Call(); r == 0 {
			return nil, fmt.Errorf("AllocConsole: %w", err)
		}
	}
	return openConsole()
}

func openConsole() (*Console, error) {
	out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return &Console{out: out}, nil
}

// Write writes UTF-8 text to the console.
func (c *Console) Write(p []byte) (int, error) {
	if c.redirect {
		return c.out.Write(p)
	}
	u := utf16.Encode([]rune(strings.ReplaceAll(string(p), "\n", "\r\n")))
	var done uint32
	for len(u) > 0 {
		if err := windows.WriteConsole(windows.Handle(c.out.Fd()), &u[0], uint32(len(u)), &done, nil); err != nil {
			return 0, err
		}
		u = u[done:]
	}
	return len(p), nil
}

// Close releases the console.
func (c *Console) Close() {
	if c.redirect {
		return
	}
	c.out.Close()
	call(procFreeConsole)
}
