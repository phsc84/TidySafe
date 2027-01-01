//go:build windows

package win

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/phsc84/tidysafe/deploy/pc/icons"
	"github.com/phsc84/tidysafe/internal/pcapp"
)

// ClassName is the class of the hidden message window; other instances find it with FindWindowW
// to post open and quit (§20.4.1).
const ClassName = "TidySafePC"

// Commands posted to a running instance with the registered message.
const (
	CmdOpen = 1
	CmdQuit = 2
	// CmdOpenNote is *Open* after a click on a notification (§20.4.6).
	CmdOpenNote = 3
)

const commandMessageName = "TidySafePC.Command"

const (
	callbackMsg = wmApp + 1 // tray icon events
	updateMsg   = wmApp + 2 // apply a queued icon, tooltip or balloon on the window's thread
	iconID      = 1
)

// Menu command ids (§20.7.2).
const (
	menuOpen = iota + 1
	menuStatus
	menuReconnect
	menuOpenAtLogon
	menuShowNotifications
	menuEditRules
	menuEditSettings
	menuEditPCSettings
	menuUpdateMac
	menuOpenLog
	menuAbout
	menuQuit
)

// Handlers are what the tray's clicks and the window's messages do. Each runs on its own
// goroutine, never on the window's thread.
type Handlers struct {
	Open func()
	// OpenNote is a click on a notification.
	OpenNote             func()
	Quit                 func()
	Reconnect            func()
	Resume               func()
	SetShowNotifications func(bool)
	SetOpenAtLogon       func(bool)
	Settings             func() (showNotifications, openAtLogon bool)
	Status               func() string
	OpenLog              func()
	// EditRules starts the maintenance run Edit rules… in the maintenance window (§20.3.1, C132).
	EditRules func()
	// EditSettings starts the maintenance run Edit Mac settings… in the maintenance window (§20.3.1, C113).
	EditSettings func()
	// EditPCSettings shows the settings of this PC in the window (C241).
	EditPCSettings func()
	// UpdateMac starts the maintenance run Update the Mac… in the maintenance window (§20.3.1).
	UpdateMac func()
	About     func()
	// BalloonResult gets Windows' answer to each balloon (nil: accepted), on the tray's thread.
	BalloonResult func(title string, err error)
	// IconResult reports a failed icon update (err) and the first success after one (nil), on the
	// tray's thread (C98).
	IconResult func(err error)
}

// Tray is the notification-area icon with its menu and balloons (§20.7.2). It implements the
// icon and balloon part of pcapp.Shell; all Win32 calls run on the thread of Run.
type Tray struct {
	h       Handlers
	class   string
	hwnd    windows.HWND
	icons   []windows.Handle
	balloon windows.Handle // the balloon icon at the large-icon size (NIIF_LARGE_ICON)
	taskbar uint32         // "TaskbarCreated": Explorer restarted, add the icon again
	command uint32

	mu       sync.Mutex
	icon     pcapp.Icon
	tip      string
	balloons [][2]string
	added    bool
	failures int // icon updates refused by Windows in a row; retried by a timer (C98)
}

var (
	trayMu  sync.Mutex
	theTray *Tray // the window procedure has no context argument
)

// NewTray prepares the tray; Run creates the window and the icon.
func NewTray(h Handlers) *Tray { return &Tray{h: h, class: ClassName, tip: "TidySafe"} }

// NewTestTray is a tray for one test balloon (setup, test-notify). Its window class differs, so
// it is never taken for a running instance.
func NewTestTray() *Tray { return &Tray{class: ClassName + "Test", tip: "TidySafe"} }

// SetIcon changes the icon and the tooltip (pcapp.Shell).
func (t *Tray) SetIcon(icon pcapp.Icon, tooltip string) {
	t.mu.Lock()
	t.icon, t.tip = icon, tooltip
	t.mu.Unlock()
	t.post(updateMsg)
}

// Balloon queues a notification (pcapp.Shell).
func (t *Tray) Balloon(title, text string) {
	t.mu.Lock()
	t.balloons = append(t.balloons, [2]string{title, text})
	t.mu.Unlock()
	t.post(updateMsg)
}

func (t *Tray) post(m uint32) {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		call(procPostMessageW, uintptr(hwnd), uintptr(m), 0, 0)
	}
}

// Close removes the icon and ends Run.
func (t *Tray) Close() { t.post(wmClose) }

// Run creates the hidden window and the icon, calls ready, and runs the message loop until Close.
// An error before the icon exists is returned (the caller shows it in a message box, §20.4.1).
func (t *Tray) Run(ready func()) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	trayMu.Lock()
	if theTray != nil {
		trayMu.Unlock()
		return errors.New("tray already running")
	}
	theTray = t
	trayMu.Unlock()

	var inst windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &inst); err != nil {
		return fmt.Errorf("module handle: %w", err)
	}
	t.taskbar = uint32(call(procRegisterWindowMessageW, uintptr(unsafe.Pointer(ptr("TaskbarCreated")))))
	t.command = uint32(call(procRegisterWindowMessageW, uintptr(unsafe.Pointer(ptr(commandMessageName)))))
	icons, err := loadIcons(systemSize(smCXSmIcon, 16))
	if err != nil {
		return err
	}
	t.icons = icons
	// NIIF_LARGE_ICON needs an icon of at least SM_CXICON; with the small one Windows drops the
	// balloon. Windows draws it larger than SM_CXICON, so the 128 px image is used (C77).
	balloon, err := iconFromICOFile("program", max(balloonSize, systemSize(smCXIcon, 32)))
	if err != nil {
		return err
	}
	t.balloon = balloon
	wc := wndClassEx{Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: windows.NewCallback(wndProc),
		Instance: inst, ClassName: ptr(t.class)}
	if call(procRegisterClassExW, uintptr(unsafe.Pointer(&wc))) == 0 {
		return errors.New("the window class could not be registered")
	}
	// A hidden top-level window, not a message-only one: only top-level windows receive
	// WM_POWERBROADCAST and the TaskbarCreated broadcast.
	hwnd := windows.HWND(call(procCreateWindowExW, 0, uintptr(unsafe.Pointer(ptr(t.class))),
		uintptr(unsafe.Pointer(ptr("TidySafe"))), 0, 0, 0, 0, 0, 0, 0, uintptr(inst), 0))
	if hwnd == 0 {
		return errors.New("the message window could not be created")
	}
	t.mu.Lock()
	t.hwnd = hwnd
	t.mu.Unlock()
	if !t.addIcon() {
		call(procDestroyWindow, uintptr(hwnd))
		return errors.New("the tray icon could not be created")
	}
	if ready != nil {
		go ready()
	}
	var m msg
	for {
		r := int32(call(procGetMessageW, uintptr(unsafe.Pointer(&m)), 0, 0, 0))
		if r <= 0 {
			break
		}
		call(procTranslateMessage, uintptr(unsafe.Pointer(&m)))
		call(procDispatchMessageW, uintptr(unsafe.Pointer(&m)))
	}
	for _, h := range append(t.icons, t.balloon) {
		call(procDestroyIcon, uintptr(h))
	}
	trayMu.Lock()
	theTray = nil
	trayMu.Unlock()
	return nil
}

func (t *Tray) data() notifyIconData {
	d := notifyIconData{Wnd: t.hwnd, ID: iconID}
	d.Size = uint32(unsafe.Sizeof(d))
	return d
}

func (t *Tray) addIcon() bool {
	t.mu.Lock()
	icon, tip := t.icon, t.tip
	t.mu.Unlock()
	d := t.data()
	d.Flags = nifMessage | nifIcon | nifTip | nifShowTip
	d.CallbackMessage = callbackMsg
	d.Icon = t.icons[icon]
	copyUTF16(d.Tip[:], tip)
	if call(procShellNotifyIconW, nimAdd, uintptr(unsafe.Pointer(&d))) == 0 {
		return false
	}
	d.Version = notifyIconVersion4
	call(procShellNotifyIconW, nimSetVersion, uintptr(unsafe.Pointer(&d)))
	t.mu.Lock()
	t.added = true
	t.mu.Unlock()
	return true
}

// apply shows the queued state and balloons (window thread).
func (t *Tray) apply() {
	t.mu.Lock()
	icon, tip, balloons := t.icon, t.tip, t.balloons
	t.balloons = nil
	t.mu.Unlock()
	d := t.data()
	d.Flags = nifIcon | nifTip | nifShowTip
	d.Icon = t.icons[icon]
	copyUTF16(d.Tip[:], tip)
	r, _, e := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&d)))
	t.iconUpdated(r != 0, e)
	for _, b := range balloons {
		d := t.data()
		d.Flags = nifInfo
		copyUTF16(d.InfoTitle[:], b[0])
		copyUTF16(d.Info[:], b[1])
		d.InfoFlags = niifUser | niifLargeIcon // not NIIF_RESPECT_QUIET_TIME: with NIIF_USER, Windows drops the balloon (C76)
		d.BalloonIcon = t.balloon
		// Windows may also drop an accepted balloon without telling; the result is logged either way.
		r, _, e := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&d)))
		if t.h.BalloonResult != nil {
			var err error
			if r == 0 {
				err = fmt.Errorf("Shell_NotifyIconW refused it: %w", e)
			}
			t.h.BalloonResult(b[0], err)
		}
	}
}

// Icon updates refused by Windows are retried every second, for up to 30 s (C98).
const (
	retryTimerID   = 1
	retryInterval  = 1000 // ms
	maxIconRetries = 30
)

// iconUpdated handles Windows' answer to an icon update (window thread). Shell_NotifyIcon may refuse
// one while Explorer is busy, e.g. showing a toast; the app pushes a state only when it changes, so
// a refused update would leave the old icon until the next change (C98). If the icon itself is
// gone, adding it again brings it back with the current state.
func (t *Tray) iconUpdated(ok bool, err error) {
	t.mu.Lock()
	failures := t.failures
	if ok {
		t.failures = 0
	} else {
		t.failures++
	}
	t.mu.Unlock()
	switch {
	case ok && failures > 0:
		call(procKillTimer, uintptr(t.hwnd), retryTimerID)
		if t.h.IconResult != nil {
			t.h.IconResult(nil)
		}
	case !ok && failures == 0:
		if t.h.IconResult != nil {
			t.h.IconResult(fmt.Errorf("Shell_NotifyIconW refused the icon update: %w", err))
		}
		fallthrough
	case !ok && failures < maxIconRetries:
		if t.addIcon() { // the icon was gone: it is back, with the current state
			t.iconUpdated(true, nil)
			return
		}
		call(procSetTimer, uintptr(t.hwnd), retryTimerID, retryInterval, 0)
	case !ok:
		call(procKillTimer, uintptr(t.hwnd), retryTimerID)
		t.mu.Lock()
		t.failures = 0 // the next change of state tries again
		t.mu.Unlock()
	}
}

func (t *Tray) remove() {
	d := t.data()
	call(procShellNotifyIconW, nimDelete, uintptr(unsafe.Pointer(&d)))
}

func (t *Tray) menu() {
	show, logon := true, true
	if t.h.Settings != nil {
		show, logon = t.h.Settings()
	}
	status := "TidySafe"
	if t.h.Status != nil {
		status = t.h.Status()
	}
	m := call(procCreatePopupMenu)
	if m == 0 {
		return
	}
	defer call(procDestroyMenu, m)
	add := func(flags uint32, id int, text string) {
		var p *uint16 // not a number before the call: a number keeps nothing alive
		if text != "" {
			p = ptr(text)
		}
		call(procAppendMenuW, m, uintptr(flags), uintptr(id), uintptr(unsafe.Pointer(p)))
	}
	checked := func(on bool) uint32 {
		if on {
			return mfChecked
		}
		return 0
	}
	add(mfString, menuOpen, "Open TidySafe")
	add(mfString|mfGrayed, menuStatus, status)
	add(mfSeparator, 0, "")
	add(mfString, menuReconnect, "Reconnect now")
	add(mfString|checked(logon), menuOpenAtLogon, "Open window at logon")
	add(mfString|checked(show), menuShowNotifications, "Show notifications")
	add(mfSeparator, 0, "")
	add(mfString, menuEditRules, "Edit rules…")
	add(mfString, menuEditSettings, "Edit Mac settings…")
	add(mfString, menuEditPCSettings, "Edit PC settings…")
	add(mfString, menuUpdateMac, "Update the Mac…")
	add(mfString, menuOpenLog, "Open log")
	add(mfString, menuAbout, "About")
	add(mfSeparator, 0, "")
	add(mfString, menuQuit, "Quit")
	call(procSetMenuDefaultItem, m, menuOpen, 0)
	var pt point
	call(procGetCursorPos, uintptr(unsafe.Pointer(&pt)))
	call(procSetForegroundWindow, uintptr(t.hwnd)) // so the menu closes when the user clicks elsewhere
	cmd := int(call(procTrackPopupMenu, m, tpmRightButton|tpmReturnCmd|tpmNoNotify, uintptr(pt.X), uintptr(pt.Y), 0, uintptr(t.hwnd), 0))
	call(procPostMessageW, uintptr(t.hwnd), wmNull, 0, 0)
	t.chosen(cmd, show, logon)
}

// chosen does what an entry of the menu says; show and logon are the switches as the menu showed them.
func (t *Tray) chosen(cmd int, show, logon bool) {
	run := func(f func()) {
		if f != nil {
			go f()
		}
	}
	switch cmd {
	case menuOpen:
		run(t.h.Open)
	case menuReconnect:
		run(t.h.Reconnect)
	case menuOpenAtLogon:
		if t.h.SetOpenAtLogon != nil {
			go t.h.SetOpenAtLogon(!logon)
		}
	case menuShowNotifications:
		if t.h.SetShowNotifications != nil {
			go t.h.SetShowNotifications(!show)
		}
	case menuEditRules:
		run(t.h.EditRules)
	case menuEditSettings:
		run(t.h.EditSettings)
	case menuEditPCSettings:
		run(t.h.EditPCSettings)
	case menuUpdateMac:
		run(t.h.UpdateMac)
	case menuOpenLog:
		run(t.h.OpenLog)
	case menuAbout:
		run(t.h.About)
	case menuQuit:
		run(t.h.Quit)
	}
}

func wndProc(hwnd windows.HWND, m uint32, wparam, lparam uintptr) uintptr {
	trayMu.Lock()
	t := theTray
	trayMu.Unlock()
	if t == nil {
		return call(procDefWindowProcW, uintptr(hwnd), uintptr(m), wparam, lparam)
	}
	run := func(f func()) {
		if f != nil {
			go f()
		}
	}
	switch {
	case m == callbackMsg:
		switch lparam & 0xFFFF {
		case ninSelect, ninKeySelect:
			run(t.h.Open)
		case ninBalloonUserClick:
			run(t.h.OpenNote)
		case wmContextMenu:
			t.menu()
		}
		return 0
	case m == updateMsg:
		t.apply()
		return 0
	case m == wmTimer && wparam == retryTimerID:
		t.apply() // a refused icon update, tried again (C98)
		return 0
	case m == t.taskbar && t.taskbar != 0:
		t.addIcon()
		t.apply()
		return 0
	case m == t.command && t.command != 0:
		switch wparam {
		case CmdOpen:
			run(t.h.Open)
		case CmdOpenNote:
			run(t.h.OpenNote)
		case CmdQuit:
			run(t.h.Quit)
		}
		return 0
	case m == wmPowerBroadcast:
		if wparam == pbtAPMResumeAutomatic {
			run(t.h.Resume)
		}
		return 1
	case m == wmDestroy:
		t.remove()
		call(procPostQuitMessage, 0)
		return 0
	}
	return call(procDefWindowProcW, uintptr(hwnd), uintptr(m), wparam, lparam)
}

// balloonSize is the size of the balloon icon: sharp on high-resolution screens (C77).
const balloonSize = 128

// systemSize returns a system metric (an icon size), or def if Windows reports none.
func systemSize(metric, def int) int {
	if size := int(call(procGetSystemMetrics, uintptr(metric))); size > 0 {
		return size
	}
	return def
}

// loadIcons loads the state icons in pcapp.Icon order at the given size.
func loadIcons(size int) ([]windows.Handle, error) {
	var out []windows.Handle
	for _, name := range pcapp.IconNames {
		h, err := iconFromICOFile(name, size)
		if err != nil {
			for _, o := range out {
				call(procDestroyIcon, uintptr(o))
			}
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

// iconFromICOFile loads the embedded icon name at the given size.
func iconFromICOFile(name string, size int) (windows.Handle, error) {
	b, err := icons.FS.ReadFile(name + ".ico")
	if err != nil {
		return 0, err
	}
	h, err := iconFromICO(b, size)
	if err != nil {
		return 0, fmt.Errorf("icon %s: %w", name, err)
	}
	return h, nil
}

// pickICO returns the image of an .ico file that fits size best: the smallest one at least as
// large, else the largest.
func pickICO(b []byte, size int) ([]byte, error) {
	if len(b) < 6 || binary.LittleEndian.Uint16(b[2:]) != 1 {
		return nil, errors.New("not an .ico file")
	}
	n := int(binary.LittleEndian.Uint16(b[4:]))
	best, bestW := -1, 0
	for i := range n {
		e := 6 + 16*i
		if e+16 > len(b) {
			return nil, errors.New("truncated .ico")
		}
		w := int(b[e])
		if w == 0 {
			w = 256
		}
		better := best < 0 || (w >= size && (bestW < size || w < bestW)) || (w < size && bestW < size && w > bestW)
		if better {
			best, bestW = i, w
		}
	}
	if best < 0 {
		return nil, errors.New("empty .ico")
	}
	e := 6 + 16*best
	sz := binary.LittleEndian.Uint32(b[e+8:])
	off := binary.LittleEndian.Uint32(b[e+12:])
	if uint64(off)+uint64(sz) > uint64(len(b)) {
		return nil, errors.New("truncated .ico image")
	}
	return b[off : off+sz], nil
}

func iconFromICO(b []byte, size int) (windows.Handle, error) {
	img, err := pickICO(b, size)
	if err != nil {
		return 0, err
	}
	img = bytes.Clone(img)
	h := call(procCreateIconFromResourceEx, uintptr(unsafe.Pointer(&img[0])), uintptr(len(img)), 1, 0x00030000, uintptr(size), uintptr(size), 0)
	if h == 0 {
		return 0, errors.New("CreateIconFromResourceEx failed")
	}
	return windows.Handle(h), nil
}

// PostCommand posts open or quit to a running instance; false if none runs (§20.4.1).
func PostCommand(cmd int) bool {
	hwnd := FindInstance()
	if hwnd == 0 {
		return false
	}
	m := call(procRegisterWindowMessageW, uintptr(unsafe.Pointer(ptr(commandMessageName))))
	// This process was started by the user (tray, shortcut, notification): it may hand the
	// foreground on, so that the running app can bring the TidySafe window to the front (C89).
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err == nil && pid != 0 {
		call(procAllowSetForegroundWindow, uintptr(pid))
	}
	return m != 0 && call(procPostMessageW, uintptr(hwnd), m, uintptr(cmd), 0) != 0
}

// FindInstance returns the message window of a running instance in this session, or 0.
func FindInstance() windows.HWND {
	return windows.HWND(call(procFindWindowW, uintptr(unsafe.Pointer(ptr(ClassName))), 0))
}
