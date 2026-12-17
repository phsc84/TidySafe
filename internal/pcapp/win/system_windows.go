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

// UnprotectLegacy decrypts a blob without entropy, as PowerShell's ConvertFrom-SecureString wrote
// the C59 token.xml (§20.3 step 7).
func UnprotectLegacy(blob []byte) ([]byte, error) { return dpapi(false, blob, nil) }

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
// app, §20.3 step 11). The arguments are fixed words, never user input.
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
	runKey      = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue    = "TidySafe"
	protocolKey = `Software\Classes\tidysafe`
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

// SetProtocol registers tidysafe: with the command (no %1: the URL is ignored, §20.3).
func SetProtocol(command, icon string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, protocolKey, registry.SET_VALUE)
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
	ik, _, err := registry.CreateKey(registry.CURRENT_USER, protocolKey+`\DefaultIcon`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	ik.SetStringValue("", icon)
	ik.Close()
	ck, _, err := registry.CreateKey(registry.CURRENT_USER, protocolKey+`\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer ck.Close()
	return ck.SetStringValue("", command)
}

// ProtocolCommand returns the registered command of tidysafe: ("" if none).
func ProtocolCommand() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, protocolKey+`\shell\open\command`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue("")
	return v
}

// DeleteProtocol removes tidysafe: and its subkeys.
func DeleteProtocol() error {
	for _, sub := range []string{`\shell\open\command`, `\shell\open`, `\shell`, `\DefaultIcon`, ""} {
		err := registry.DeleteKey(registry.CURRENT_USER, protocolKey+sub)
		if err != nil && !errors.Is(err, registry.ErrNotExist) && !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return err
		}
	}
	return nil
}

// --- Folders and shortcuts ---

// Folders are the shell folders setup writes to (§20.3).
type Folders struct{ Desktop, Programs, Startup string }

// KnownFolders returns the user's Desktop, Start menu Programs and Startup folders.
func KnownFolders() (Folders, error) {
	d, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil {
		return Folders{}, err
	}
	p, err := windows.KnownFolderPath(windows.FOLDERID_Programs, 0)
	if err != nil {
		return Folders{}, err
	}
	s, err := windows.KnownFolderPath(windows.FOLDERID_Startup, 0)
	if err != nil {
		return Folders{}, err
	}
	return Folders{Desktop: d, Programs: p, Startup: s}, nil
}

var (
	clsidShellLink  = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIShellLinkW  = windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPersistFile = windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// CreateShortcut writes a .lnk to target with arguments, through IShellLinkW and IPersistFile.
func CreateShortcut(lnk, target, args, description string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const sFalse, rpcEChangedMode = windows.Errno(1), windows.Errno(0x80010106)
	switch err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err {
	case nil, sFalse:
		defer windows.CoUninitialize()
	case rpcEChangedMode: // COM is already up on this thread in another mode; usable as it is
	default:
		return fmt.Errorf("COM: %w", err)
	}
	const clsctxInprocServer = 1
	var link unsafe.Pointer
	if hr := call(procCoCreateInstance, uintptr(unsafe.Pointer(&clsidShellLink)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIShellLinkW)), uintptr(unsafe.Pointer(&link))); hr != 0 || link == nil {
		return fmt.Errorf("ShellLink: HRESULT %#x", hr)
	}
	defer comCall(link, 2) // Release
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
	var pf unsafe.Pointer
	if hr := comCall(link, 0, uintptr(unsafe.Pointer(&iidIPersistFile)), uintptr(unsafe.Pointer(&pf))); hr != 0 || pf == nil {
		return fmt.Errorf("IPersistFile: HRESULT %#x", hr)
	}
	defer comCall(pf, 2)
	if err := os.MkdirAll(filepath.Dir(lnk), 0o755); err != nil {
		return err
	}
	if hr := comCall(pf, 6, uintptr(unsafe.Pointer(ptr(lnk))), 1); hr != 0 { // Save(path, TRUE)
		return fmt.Errorf("saving %s: HRESULT %#x", lnk, hr)
	}
	return nil
}

// --- Consoles (§20.4.1) ---

// Console is the console of setup, uninstall, status and diag.
type Console struct {
	in, out  windows.Handle
	inFile   *os.File
	outFile  *os.File
	redirect *os.File // stdout redirected to a file or pipe (status, diag, version)
}

// NewConsole allocates a console of its own, as setup and uninstall need (§20.4.1).
func NewConsole(title string) (*Console, error) {
	call(procFreeConsole)
	if r, _, err := procAllocConsole.Call(); r == 0 {
		return nil, fmt.Errorf("AllocConsole: %w", err)
	}
	call(procSetConsoleTitleW, uintptr(unsafe.Pointer(ptr(title))))
	return openConsole()
}

// AttachConsole uses the caller's console, or allocates one if there is none (status, diag).
func AttachConsole() (*Console, error) {
	if h, err := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE); err == nil && h != 0 && h != windows.InvalidHandle {
		if t, _ := windows.GetFileType(h); t == windows.FILE_TYPE_DISK || t == windows.FILE_TYPE_PIPE {
			return &Console{redirect: os.NewFile(uintptr(h), "stdout")}, nil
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
	in, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		in.Close()
		return nil, err
	}
	return &Console{in: windows.Handle(in.Fd()), out: windows.Handle(out.Fd()), inFile: in, outFile: out}, nil
}

// Files are the console's handles for a child process: ssh.exe -t reads the sudo password
// from them (§20.4.1).
func (c *Console) Files() (in, out *os.File) { return c.inFile, c.outFile }

// Write writes UTF-8 text to the console.
func (c *Console) Write(p []byte) (int, error) {
	if c.redirect != nil {
		return c.redirect.Write(p)
	}
	u := utf16.Encode([]rune(strings.ReplaceAll(string(p), "\n", "\r\n")))
	var done uint32
	for len(u) > 0 {
		if err := windows.WriteConsole(c.out, &u[0], uint32(len(u)), &done, nil); err != nil {
			return 0, err
		}
		u = u[done:]
	}
	return len(p), nil
}

// ReadLine reads one line (without the line end).
func (c *Console) ReadLine() (string, error) {
	if c.redirect != nil {
		return "", errors.New("no console input")
	}
	var line []uint16
	buf := make([]uint16, 1)
	for {
		var n uint32
		if err := windows.ReadConsole(c.in, &buf[0], 1, &n, nil); err != nil {
			return "", err
		}
		if n == 0 {
			return "", errors.New("console closed")
		}
		if buf[0] == '\n' {
			break
		}
		if buf[0] != '\r' {
			line = append(line, buf[0])
		}
	}
	return string(utf16.Decode(line)), nil
}

// ReadPassword reads a line without echo.
func (c *Console) ReadPassword() (string, error) {
	if c.redirect != nil {
		return "", errors.New("no console input")
	}
	var mode uint32
	if err := windows.GetConsoleMode(c.in, &mode); err != nil {
		return "", err
	}
	windows.SetConsoleMode(c.in, mode&^windows.ENABLE_ECHO_INPUT)
	defer windows.SetConsoleMode(c.in, mode)
	s, err := c.ReadLine()
	c.Write([]byte("\n"))
	return s, err
}

// Close releases the console.
func (c *Console) Close() {
	if c.redirect != nil {
		return
	}
	c.inFile.Close()
	c.outFile.Close()
	call(procFreeConsole)
}
