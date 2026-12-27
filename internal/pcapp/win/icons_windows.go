//go:build windows

package win

import "unsafe"

// RefreshIcons tells Windows that files have changed and that the icons it keeps are out of date, so
// that Explorer reads them again after an update (C198). Windows reports no result.
func RefreshIcons(files ...string) {
	const (
		shcneUpdateItem   = 0x00002000
		shcneAssocChanged = 0x08000000
		shcnfIDList       = 0x0000
		shcnfPathW        = 0x0005
		shcnfFlushNoWait  = 0x3000 // deliver now, but do not wait for the other programs
	)
	for _, f := range files {
		call(procSHChangeNotify, shcneUpdateItem, shcnfPathW|shcnfFlushNoWait, uintptr(unsafe.Pointer(ptr(f))), 0)
	}
	call(procSHChangeNotify, shcneAssocChanged, shcnfIDList|shcnfFlushNoWait, 0, 0)
}
