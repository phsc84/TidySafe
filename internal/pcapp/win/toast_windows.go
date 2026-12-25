//go:build windows

package win

import (
	"fmt"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Toasts through WinRT (§20.7.4, C79, App. I.5): combase.dll activates the runtime classes, and
// their interfaces are called through their vtables like the COM interfaces. Every interface
// is an IInspectable: 0 QueryInterface, 1 AddRef, 2 Release, 3–5 IInspectable, own methods from 6.

var (
	combase                       = windows.NewLazySystemDLL("combase.dll")
	procRoGetActivationFactory    = combase.NewProc("RoGetActivationFactory")
	procRoActivateInstance        = combase.NewProc("RoActivateInstance")
	procWindowsCreateString       = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString       = combase.NewProc("WindowsDeleteString")
	procWindowsGetStringRawBuffer = combase.NewProc("WindowsGetStringRawBuffer")

	iidToastManagerStatics  = windows.GUID{Data1: 0x50AC103F, Data2: 0xD235, Data3: 0x4598, Data4: [8]byte{0xBB, 0xEF, 0x98, 0xFE, 0x4D, 0x1A, 0x3A, 0xD4}}
	iidToastManagerStatics2 = windows.GUID{Data1: 0x7AB93C52, Data2: 0x0E48, Data3: 0x4750, Data4: [8]byte{0xBA, 0x9D, 0x1A, 0x41, 0x13, 0x98, 0x18, 0x47}}
	iidToastFactory         = windows.GUID{Data1: 0x04124B20, Data2: 0x82C6, Data3: 0x4229, Data4: [8]byte{0xB1, 0x09, 0xFD, 0x9E, 0xD4, 0x66, 0x2B, 0x53}}
	iidToastNotification2   = windows.GUID{Data1: 0x9DFB9FD1, Data2: 0x143A, Data3: 0x490E, Data4: [8]byte{0x90, 0xBF, 0xB9, 0xFB, 0xA7, 0x13, 0x2D, 0xE7}}
	iidXMLDocument          = windows.GUID{Data1: 0xF7F3A506, Data2: 0x1E87, Data3: 0x42D6, Data4: [8]byte{0xBC, 0xFB, 0xB8, 0xC8, 0x09, 0xFA, 0x54, 0x94}}
	iidXMLDocumentIO        = windows.GUID{Data1: 0x6CD0E74E, Data2: 0xEE65, Data3: 0x4489, Data4: [8]byte{0x9E, 0xBF, 0xCA, 0x43, 0xE8, 0x7B, 0xA6, 0x37}}
)

const (
	classToastManager = "Windows.UI.Notifications.ToastNotificationManager"
	classToast        = "Windows.UI.Notifications.ToastNotification"
	classXMLDocument  = "Windows.Data.Xml.Dom.XmlDocument"
)

// hstring is a WinRT HSTRING; free it with free.
type hstring uintptr

func newHString(s string) (hstring, error) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var h hstring
	if hr := call(procWindowsCreateString, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h))); hr != 0 {
		return 0, fmt.Errorf("WindowsCreateString: HRESULT %#x", hr)
	}
	return h, nil
}

func (h hstring) free() { call(procWindowsDeleteString, uintptr(h)) }

// winrt collects the objects and strings of one call; release frees them in reverse order.
type winrt struct {
	objs []unsafe.Pointer
	strs []hstring
}

func (w *winrt) release() {
	for i := len(w.objs) - 1; i >= 0; i-- {
		comCall(w.objs[i], 2)
	}
	for _, h := range w.strs {
		h.free()
	}
}

func (w *winrt) str(s string) (uintptr, error) {
	h, err := newHString(s)
	if err != nil {
		return 0, err
	}
	w.strs = append(w.strs, h)
	return uintptr(h), nil
}

func (w *winrt) keep(o unsafe.Pointer) unsafe.Pointer { w.objs = append(w.objs, o); return o }

func (w *winrt) factory(class string, iid *windows.GUID) (unsafe.Pointer, error) {
	c, err := w.str(class)
	if err != nil {
		return nil, err
	}
	var f unsafe.Pointer
	if hr := call(procRoGetActivationFactory, c, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&f))); hr != 0 || f == nil {
		return nil, fmt.Errorf("RoGetActivationFactory %s: HRESULT %#x", class, hr)
	}
	return w.keep(f), nil
}

func (w *winrt) query(o unsafe.Pointer, iid *windows.GUID, what string) (unsafe.Pointer, error) {
	var q unsafe.Pointer
	if hr := comCall(o, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&q))); hr != 0 || q == nil {
		return nil, fmt.Errorf("%s: HRESULT %#x", what, hr)
	}
	return w.keep(q), nil
}

// get calls a method whose only argument receives an interface pointer.
func (w *winrt) get(o unsafe.Pointer, i int, what string) (unsafe.Pointer, error) {
	var out unsafe.Pointer
	return w.result(what, comCall(o, i, uintptr(unsafe.Pointer(&out))), &out)
}

// create calls a method with one argument and one that receives an interface pointer.
func (w *winrt) create(o unsafe.Pointer, i int, what string, arg uintptr) (unsafe.Pointer, error) {
	var out unsafe.Pointer
	return w.result(what, comCall(o, i, arg, uintptr(unsafe.Pointer(&out))), &out)
}

func (w *winrt) result(what string, hr uintptr, out *unsafe.Pointer) (unsafe.Pointer, error) {
	if hr != 0 || *out == nil {
		return nil, fmt.Errorf("%s: HRESULT %#x", what, hr)
	}
	return w.keep(*out), nil
}

// buildToast makes a ToastNotification from the fixed template, with tag and group (§20.7.4).
func (w *winrt) buildToast(kind pcapp.Kind, title, text string) (unsafe.Pointer, error) {
	cls, err := w.str(classXMLDocument)
	if err != nil {
		return nil, err
	}
	var insp unsafe.Pointer
	if hr := call(procRoActivateInstance, cls, uintptr(unsafe.Pointer(&insp))); hr != 0 || insp == nil {
		return nil, fmt.Errorf("RoActivateInstance %s: HRESULT %#x", classXMLDocument, hr)
	}
	w.keep(insp)
	io, err := w.query(insp, &iidXMLDocumentIO, "IXmlDocumentIO")
	if err != nil {
		return nil, err
	}
	x, err := w.str(pcapp.ToastXML(title, text))
	if err != nil {
		return nil, err
	}
	if hr := comCall(io, 6, x); hr != 0 { // LoadXml
		return nil, fmt.Errorf("IXmlDocumentIO.LoadXml: HRESULT %#x", hr)
	}
	doc, err := w.query(insp, &iidXMLDocument, "IXmlDocument")
	if err != nil {
		return nil, err
	}
	tf, err := w.factory(classToast, &iidToastFactory)
	if err != nil {
		return nil, err
	}
	toast, err := w.create(tf, 6, "CreateToastNotification", uintptr(doc))
	if err != nil {
		return nil, err
	}
	t2, err := w.query(toast, &iidToastNotification2, "IToastNotification2")
	if err != nil {
		return nil, err
	}
	tag, err := w.str(string(kind))
	if err != nil {
		return nil, err
	}
	group, err := w.str(pcapp.ToastGroup)
	if err != nil {
		return nil, err
	}
	if hr := comCall(t2, 6, tag); hr != 0 { // put_Tag
		return nil, fmt.Errorf("put_Tag: HRESULT %#x", hr)
	}
	if hr := comCall(t2, 8, group); hr != 0 { // put_Group
		return nil, fmt.Errorf("put_Group: HRESULT %#x", hr)
	}
	return toast, nil
}

// startMenuShortcut is the Start menu shortcut that carries the app ID (§20.3 step 9).
func startMenuShortcut() (string, error) {
	p, err := windows.KnownFolderPath(windows.FOLDERID_Programs, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(p, pcapp.ShortcutName), nil
}

// checkShortcut: Windows accepts a toast without an error also when it will not show it, so the
// Start menu shortcut is checked before each one (§20.7.4).
func checkShortcut() error {
	lnk, err := startMenuShortcut()
	if err != nil {
		return err
	}
	want, err := windows.GUIDFromString(pcapp.ToastActivatorCLSID)
	if err != nil {
		return err
	}
	id, clsid, err := ShortcutToastIDs(lnk)
	if err != nil {
		return err
	}
	if id != pcapp.AppID || clsid != want {
		return fmt.Errorf("%w: %s has app ID %q", ErrShortcutNotForToasts, lnk, id)
	}
	return nil
}

// ShowToast shows a notification as a toast (pcapp.Shell's Toast, §20.7.4). It returns
// pcapp.ErrNotificationsOff if the user or a policy turned TidySafe's notifications off, and
// another error if the toast cannot be shown (the caller falls back to a balloon).
func ShowToast(kind pcapp.Kind, title, text string) error {
	return withCOM(windows.COINIT_MULTITHREADED, func() error {
		if err := checkShortcut(); err != nil {
			return err
		}
		var w winrt
		defer w.release()
		mgr, err := w.factory(classToastManager, &iidToastManagerStatics)
		if err != nil {
			return err
		}
		id, err := w.str(pcapp.AppID)
		if err != nil {
			return err
		}
		notifier, err := w.create(mgr, 7, "CreateToastNotifierWithId", id)
		if err != nil {
			return err
		}
		// NotificationSetting: 0 Enabled, else turned off by the user, a policy or the manifest.
		// Until the app ID's first toast Windows has no settings entry for it and get_Setting
		// fails (0x80070490, element not found; measured on Windows 11), so only a value other
		// than Enabled stops the toast; a failure here is no reason for the balloon.
		var setting int32
		if hr := comCall(notifier, 8, uintptr(unsafe.Pointer(&setting))); hr == 0 && setting != 0 {
			return fmt.Errorf("%w (setting %d)", pcapp.ErrNotificationsOff, setting)
		}
		toast, err := w.buildToast(kind, title, text)
		if err != nil {
			return err
		}
		if hr := comCall(notifier, 6, uintptr(toast)); hr != 0 { // Show
			return fmt.Errorf("IToastNotifier.Show: HRESULT %#x", hr)
		}
		return nil
	})
}

// ClearToasts removes TidySafe's notifications from the notification center (uninstall, §20.3).
func ClearToasts() error {
	return withCOM(windows.COINIT_MULTITHREADED, func() error {
		var w winrt
		defer w.release()
		mgr, err := w.factory(classToastManager, &iidToastManagerStatics2)
		if err != nil {
			return err
		}
		hist, err := w.get(mgr, 6, "get_History")
		if err != nil {
			return err
		}
		id, err := w.str(pcapp.AppID)
		if err != nil {
			return err
		}
		if hr := comCall(hist, 12, id); hr != 0 { // ClearWithId
			return fmt.Errorf("IToastNotificationHistory.ClearWithId: HRESULT %#x", hr)
		}
		return nil
	})
}
