//go:build windows

package win32

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32                = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
)

const (
	coinitApartmentThreaded = 0x2
	coinitDisableOLE1DDE    = 0x4
	clsctxInprocServer      = 0x1
	sFalse                  = 1

	vtRelease = 2 // IUnknown
)

// InitCOM initializes COM for the calling (UI) thread.
func InitCOM() error {
	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded|coinitDisableOLE1DDE)
	if hr != 0 && hr != sFalse {
		return fmt.Errorf("CoInitializeEx failed: 0x%08X", uint32(hr))
	}
	return nil
}

// comObject is a COM interface pointer.
type comObject uintptr

// call calls vtable method index with the object as first argument. args
// may be pointers converted at the call site, which the directive keeps
// alive and in place until the call returns.
//
//go:uintptrescapes
func (o comObject) call(index int, args ...uintptr) uintptr {
	// The object's first word points to its vtable.
	obj := *(*unsafe.Pointer)(unsafe.Pointer(&o))
	vtbl := *(**[32]uintptr)(obj)
	r, _, _ := syscall.SyscallN(vtbl[index], append([]uintptr{uintptr(o)}, args...)...)
	return r
}

func (o comObject) release() {
	if o != 0 {
		o.call(vtRelease)
	}
}
