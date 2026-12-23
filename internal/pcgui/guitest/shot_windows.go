package guitest

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                = windows.NewLazySystemDLL("user32.dll")
	gdi32                 = windows.NewLazySystemDLL("gdi32.dll")
	procGetWindowRect     = user32.NewProc("GetWindowRect")
	procPrintWindow       = user32.NewProc("PrintWindow")
	procGetDC             = user32.NewProc("GetDC")
	procReleaseDC         = user32.NewProc("ReleaseDC")
	procGetNextDlgTabItem = user32.NewProc("GetNextDlgTabItem")
	procCreateDC          = gdi32.NewProc("CreateCompatibleDC")
	procCreateBitmap      = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject      = gdi32.NewProc("SelectObject")
	procDeleteObject      = gdi32.NewProc("DeleteObject")
	procDeleteDC          = gdi32.NewProc("DeleteDC")
	procGetDIBits         = gdi32.NewProc("GetDIBits")
)

// Shot writes a picture of the window to the folder TIDYSAFE_SHOTS, for a look at the pages by a
// person. Without the variable it does nothing.
func Shot(t testing.TB, hwnd windows.HWND, name string) {
	t.Helper()
	dir := os.Getenv("TIDYSAFE_SHOTS")
	if dir == "" {
		return
	}
	var r struct{ l, t, r, b int32 }
	procGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&r)))
	w, h := int(r.r-r.l), int(r.b-r.t)
	screen, _, _ := procGetDC.Call(0)
	mem, _, _ := procCreateDC.Call(screen)
	bmp, _, _ := procCreateBitmap.Call(screen, uintptr(w), uintptr(h))
	old, _, _ := procSelectObject.Call(mem, bmp)
	const renderFull = 2
	procPrintWindow.Call(uintptr(hwnd), mem, renderFull)
	procSelectObject.Call(mem, old)
	// BITMAPINFOHEADER, 32 bits, top down.
	info := [11]uint32{40, uint32(w), uint32(-h), 1 | 32<<16}
	px := make([]byte, w*h*4)
	procGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&px[0])), uintptr(unsafe.Pointer(&info[0])), 0)
	procDeleteObject.Call(bmp)
	procDeleteDC.Call(mem)
	procReleaseDC.Call(0, screen)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		img.SetRGBA(i%w, i/w, color.RGBA{px[i*4+2], px[i*4+1], px[i*4], 255})
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// TabStops returns the controls Tab reaches in the window, in their order.
func TabStops(top windows.HWND) []windows.HWND {
	var out []windows.HWND
	seen := map[uintptr]bool{}
	h, _, _ := procGetNextDlgTabItem.Call(uintptr(top), 0, 0)
	for h != 0 && !seen[h] {
		seen[h] = true
		out = append(out, windows.HWND(h))
		h, _, _ = procGetNextDlgTabItem.Call(uintptr(top), h, 0)
	}
	return out
}
