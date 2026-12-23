//go:build windows

package win32

//lint:file-ignore ST1003 names follow the Windows SDK headers, so they match the Win32 documentation

import (
	"image"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procCreateDIBSection  = gdi32.NewProc("CreateDIBSection")
	procStretchBlt        = gdi32.NewProc("StretchBlt")
	procSetStretchBltMode = gdi32.NewProc("SetStretchBltMode")
	procSetBrushOrgEx     = gdi32.NewProc("SetBrushOrgEx")
)

// Messages of controls that scroll and are dragged, and of list boxes.
const (
	WM_CAPTURECHANGED = 0x0215

	LBS_NOTIFY           = 0x0001
	LBS_NOINTEGRALHEIGHT = 0x0100
	LB_ADDSTRING         = 0x0180
	LB_RESETCONTENT      = 0x0184
	LB_SETCURSEL         = 0x0186
	LB_GETCURSEL         = 0x0188
	LB_GETTEXT           = 0x0189
	LB_GETTEXTLEN        = 0x018A
	LB_GETCOUNT          = 0x018B
	LB_SETITEMHEIGHT     = 0x01A0
	LB_ITEMFROMPOINT     = 0x01A9
)

// bitmapInfoHeader is BITMAPINFOHEADER.
type bitmapInfoHeader struct {
	Size          uint32
	Width, Height int32
	Planes, Bits  uint16
	Compression   uint32
	SizeImage     uint32
	XPels, YPels  int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// NewBitmap makes a bitmap of img. DeleteObject frees it.
func NewBitmap(img image.Image) (windows.Handle, int32, int32) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	bi := bitmapInfoHeader{Width: int32(w), Height: -int32(h), Planes: 1, Bits: 32}
	bi.Size = uint32(unsafe.Sizeof(bi))
	var bits unsafe.Pointer
	r, _, _ := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if r == 0 || bits == nil {
		return 0, 0, 0
	}
	out := unsafe.Slice((*byte)(bits), w*h*4)
	i := 0
	switch m := img.(type) {
	case *image.RGBA:
		for y := range h {
			for p := m.Pix[y*m.Stride:][:w*4]; len(p) > 0; p = p[4:] {
				out[i], out[i+1], out[i+2] = p[2], p[1], p[0]
				i += 4
			}
		}
	case *image.NRGBA: // on white
		for y := range h {
			for p := m.Pix[y*m.Stride:][:w*4]; len(p) > 0; p = p[4:] {
				a := uint32(p[3])
				mix := func(c byte) byte { return byte((uint32(c)*a + 255*(255-a)) / 255) }
				out[i], out[i+1], out[i+2] = mix(p[2]), mix(p[1]), mix(p[0])
				i += 4
			}
		}
	case *image.Gray:
		for y := range h {
			for _, c := range m.Pix[y*m.Stride:][:w] {
				out[i], out[i+1], out[i+2] = c, c, c
				i += 4
			}
		}
	default:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				r, g, bl, a := img.At(x, y).RGBA()
				white := 0xFFFF - a
				out[i], out[i+1], out[i+2] = byte((bl+white)>>8), byte((g+white)>>8), byte((r+white)>>8)
				i += 4
			}
		}
	}
	return windows.Handle(r), int32(w), int32(h)
}

// DrawBitmap draws the part from of bmp into to, scaled.
func DrawBitmap(hdc uintptr, bmp windows.Handle, to, from Rect) {
	if to.Width() <= 0 || to.Height() <= 0 || from.Width() <= 0 || from.Height() <= 0 {
		return
	}
	mem := CreateCompatibleDC(hdc)
	defer DeleteDC(mem)
	old := SelectObject(mem, bmp)
	defer SelectObject(mem, old)
	const halftone = 4
	procSetStretchBltMode.Call(hdc, halftone)
	procSetBrushOrgEx.Call(hdc, 0, 0, 0)
	procStretchBlt.Call(hdc, uintptr(to.Left), uintptr(to.Top), uintptr(to.Width()), uintptr(to.Height()),
		mem, uintptr(from.Left), uintptr(from.Top), uintptr(from.Width()), uintptr(from.Height()), SRCCOPY)
}

// ListBoxText returns entry i of a list box, "" for none.
func ListBoxText(h HWND, i int) string {
	n := int32(SendMessage(h, LB_GETTEXTLEN, uintptr(i), 0))
	if i < 0 || n < 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	SendMessage(h, LB_GETTEXT, uintptr(i), uintptr(unsafe.Pointer(&buf[0])))
	return windows.UTF16ToString(buf)
}

// ListBoxSet replaces the entries of a list box.
func ListBoxSet(h HWND, entries []string) {
	SendMessage(h, WM_SETREDRAW, 0, 0)
	SendMessage(h, LB_RESETCONTENT, 0, 0)
	for _, e := range entries {
		SendMessage(h, LB_ADDSTRING, 0, uintptr(unsafe.Pointer(UTF16(e))))
	}
	SendMessage(h, WM_SETREDRAW, 1, 0)
	Invalidate(h)
}
