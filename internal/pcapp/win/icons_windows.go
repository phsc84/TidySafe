//go:build windows

package win

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/phsc84/tidysafe/deploy/pc/icons"
	"github.com/phsc84/tidysafe/internal/pcapp"
)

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
