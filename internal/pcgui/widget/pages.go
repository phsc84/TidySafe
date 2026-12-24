//go:build windows

package widget

import (
	"fmt"
	"image"

	"github.com/phsc84/tidysafe/internal/pcgui/win32"

	"golang.org/x/sys/windows"
)

// Pictures are the page images of a document with how the user looks at them. They outlive the control,
// so a page of the window that is built anew shows them at once. Free gives them back.
type Pictures struct {
	pages []picture
	zoom  int32 // percent of the width
	x, y  int32 // how far it is moved, in thousandths of the drawn width
}

type picture struct {
	bmp    windows.Handle
	w, h   int32
	asked  bool
	failed bool
}

// NewPictures are n pages that are not loaded yet.
func NewPictures(n int) *Pictures { return &Pictures{pages: make([]picture, n), zoom: 100} }

// Set shows page i; nil says that it cannot be shown.
func (p *Pictures) Set(i int, img image.Image) {
	if i < 0 || i >= len(p.pages) || p.pages[i].bmp != 0 {
		return
	}
	pg := &p.pages[i]
	if img != nil {
		pg.bmp, pg.w, pg.h = win32.NewBitmap(img)
	}
	pg.failed = pg.bmp == 0
}

// Loaded returns how many pages are there.
func (p *Pictures) Loaded() int {
	n := 0
	for _, pg := range p.pages {
		if pg.bmp != 0 {
			n++
		}
	}
	return n
}

// Free releases the images.
func (p *Pictures) Free() {
	for i := range p.pages {
		if p.pages[i].bmp != 0 {
			win32.DeleteObject(p.pages[i].bmp)
		}
	}
	p.pages = nil
}

const (
	zoomMin, zoomMax = 50, 300
	pageGap          = 8 // DIPs
)

// PageView shows the pages below each other, fit to its width at 100 % (SPEC-gui §18.5).
type PageView struct {
	theme *Theme
	hwnd  win32.HWND
	pics  *Pictures
	// Need asks for page i when it comes into sight.
	Need    func(i int)
	drag    *win32.Point
	from    win32.Point // the offsets when the drag began
	focused bool
}

// NewPageView creates the control on parent.
func NewPageView(t *Theme, parent win32.HWND, id uintptr, pics *Pictures) (*PageView, error) {
	v := &PageView{theme: t, pics: pics}
	h, err := create(v, classPages, parent, win32.WS_TABSTOP, 0, id)
	if err != nil {
		return nil, err
	}
	v.hwnd = h
	win32.SetAccessibleName(h, v.name())
	return v, nil
}

// HWND returns its window.
func (v *PageView) HWND() win32.HWND { return v.hwnd }

func (v *PageView) name() string {
	return fmt.Sprintf("Page %d of %d", v.current()+1, len(v.pics.pages))
}

// Refresh draws it anew after Pictures.Set.
func (v *PageView) Refresh() { v.scrollTo(v.pics.x, v.pics.y) }

func (v *PageView) gap() int32 { return v.theme.Scale.Px(pageGap) }

// width of a page as drawn; every page has the same.
func (v *PageView) width() int32 {
	return max((win32.ClientRect(v.hwnd).Width()-2*v.gap())*v.pics.zoom/100, 20)
}

// rects are the pages in content coordinates, and the height of all.
func (v *PageView) rects() ([]win32.Rect, int32) {
	w, y := v.width(), v.gap()
	out := make([]win32.Rect, len(v.pics.pages))
	for i, p := range v.pics.pages {
		h := w * 141 / 100 // A4 until it is loaded
		if p.w > 0 {
			h = int32(int64(w) * int64(p.h) / int64(p.w))
		}
		out[i] = win32.Rect{Left: v.gap(), Top: y, Right: v.gap() + w, Bottom: y + h}
		y += h + v.gap()
	}
	return out, y
}

func (v *PageView) offset() (x, y int32) {
	w := int64(v.width())
	return int32(int64(v.pics.x) * w / 1000), int32(int64(v.pics.y) * w / 1000)
}

// scrollTo moves to offsets in thousandths of the width, within the pages, and asks for what is in sight.
func (v *PageView) scrollTo(x, y int32) {
	if len(v.pics.pages) == 0 {
		return
	}
	r := win32.ClientRect(v.hwnd)
	if r.Width() <= 2*v.gap() || r.Height() <= 0 {
		return
	}
	w := v.width()
	_, total := v.rects()
	per := func(px int32) int32 { return int32((int64(max(px, 0))*1000 + int64(w) - 1) / int64(w)) }
	v.pics.x = max(min(x, per(w+2*v.gap()-r.Width())), 0)
	v.pics.y = max(min(y, per(total-r.Height())), 0)
	_, oy := v.offset()
	win32.SetVScroll(v.hwnd, total, r.Height(), oy)
	win32.SetAccessibleName(v.hwnd, v.name())
	win32.Invalidate(v.hwnd)
	rects, _ := v.rects()
	for i, pr := range rects {
		if p := &v.pics.pages[i]; !p.asked && pr.Top-oy < r.Height()+r.Height()/2 && pr.Bottom-oy > 0 {
			p.asked = true
			if v.Need != nil {
				v.Need(i)
			}
		}
	}
}

// scrollBy moves by pixels.
func (v *PageView) scrollBy(dx, dy int32) {
	x, y := v.offset()
	v.scrollPx(x+dx, y+dy)
}

func (v *PageView) scrollPx(x, y int32) {
	w := int64(v.width())
	v.scrollTo(int32(int64(x)*1000/w), int32(int64(y)*1000/w))
}

// Zoom changes the size by steps of 25 %; 0 fits the pages to the width again. The middle stays.
func (v *PageView) Zoom(step int32) {
	z := int32(100)
	if step != 0 {
		z = max(min(v.pics.zoom+25*step, zoomMax), zoomMin)
	}
	if z == v.pics.zoom {
		return
	}
	r := win32.ClientRect(v.hwnd)
	x, y := v.offset()
	old := v.pics.zoom
	mx, my := int64(x+r.Width()/2), int64(y+r.Height()/2)
	v.pics.zoom = z
	v.scrollPx(int32(mx*int64(z)/int64(old))-r.Width()/2, int32(my*int64(z)/int64(old))-r.Height()/2)
}

// current is the page in the middle.
func (v *PageView) current() int {
	_, y := v.offset()
	mid := y + win32.ClientRect(v.hwnd).Height()/2
	rects, _ := v.rects()
	for i, r := range rects {
		if mid < r.Bottom+v.gap() {
			return i
		}
	}
	return max(len(rects)-1, 0)
}

func (v *PageView) paint(hdc uintptr, r win32.Rect) {
	pal, sc := v.theme.Palette, v.theme.Scale
	fill(hdc, r, pal.SurfaceAlt)
	ox, oy := v.offset()
	rects, _ := v.rects()
	for i, pr := range rects {
		to := win32.Rect{Left: pr.Left - ox, Top: pr.Top - oy, Right: pr.Right - ox, Bottom: pr.Bottom - oy}
		if free := r.Width() - to.Width(); free > 2*v.gap() { // smaller than the control: in the middle
			to.Left, to.Right = free/2, free/2+to.Width()
		}
		if to.Bottom <= 0 || to.Top >= r.Bottom {
			continue
		}
		p := v.pics.pages[i]
		if p.bmp == 0 {
			fill(hdc, to, pal.Surface)
			label := "Loading…"
			if p.failed {
				label = "This page cannot be shown"
			}
			text(hdc, v.theme, label, to, TextBody, pal.TextSecondary, win32.DT_CENTER|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_NOPREFIX)
			continue
		}
		// Only what is in sight is scaled: whole source pixels around it.
		seen := win32.Rect{Left: max(to.Left, 0), Top: max(to.Top, 0), Right: min(to.Right, r.Right), Bottom: min(to.Bottom, r.Bottom)}
		cut := func(at, start, size, src int32, up bool) int32 {
			n := int64(at-start) * int64(src)
			if up {
				n += int64(size) - 1
			}
			return int32(n / int64(size))
		}
		from := win32.Rect{Left: cut(seen.Left, to.Left, to.Width(), p.w, false), Top: cut(seen.Top, to.Top, to.Height(), p.h, false),
			Right: min(cut(seen.Right, to.Left, to.Width(), p.w, true), p.w), Bottom: min(cut(seen.Bottom, to.Top, to.Height(), p.h, true), p.h)}
		back := func(at, start, size, src int32) int32 { return start + int32(int64(at)*int64(size)/int64(src)) }
		win32.DrawBitmap(hdc, p.bmp, win32.Rect{Left: back(from.Left, to.Left, to.Width(), p.w), Top: back(from.Top, to.Top, to.Height(), p.h),
			Right: back(from.Right, to.Left, to.Width(), p.w), Bottom: back(from.Bottom, to.Top, to.Height(), p.h)}, from)
	}
	if n := len(rects); n > 1 {
		label := fmt.Sprintf("%d / %d", v.current()+1, n)
		w, h := v.theme.Fonts.Measure(label, TextCaption)
		pill := win32.Rect{Left: r.Right - w - sc.Px(22), Top: r.Bottom - h - sc.Px(14), Right: r.Right - sc.Px(8), Bottom: r.Bottom - sc.Px(8)}
		roundRect(hdc, pill, sc.Px(ControlRadius*2), pal.Surface, pal.Lines)
		text(hdc, v.theme, label, pill, TextCaption, pal.Text, win32.DT_CENTER|win32.DT_VCENTER|win32.DT_SINGLELINE|win32.DT_NOPREFIX)
	}
	if v.focused {
		width := max(sc.Px(2), 1)
		for _, e := range []win32.Rect{{Right: r.Right, Bottom: width}, {Top: r.Bottom - width, Right: r.Right, Bottom: r.Bottom},
			{Right: width, Bottom: r.Bottom}, {Left: r.Right - width, Right: r.Right, Bottom: r.Bottom}} {
			fill(hdc, e, pal.Text)
		}
	}
}

func (v *PageView) message(hwnd win32.HWND, msg uint32, wparam, lparam uintptr) (uintptr, bool) {
	line, page := v.theme.Scale.Px(wheelStep), win32.ClientRect(hwnd).Height()*9/10
	switch msg {
	case win32.WM_GETDLGCODE:
		return win32.DLGC_WANTARROWS, true
	case win32.WM_SIZE:
		if v.hwnd != 0 {
			v.Refresh()
		}
	case win32.WM_KEYDOWN:
		return 0, v.key(wparam, line, page)
	case win32.WM_MOUSEWHEEL:
		v.wheel(int32(int16(win32.HiWord(wparam))), line)
	case win32.WM_VSCROLL:
		v.scrollBar(hwnd, win32.LoWord(wparam), line, page)
	case win32.WM_LBUTTONDOWN:
		win32.SetFocus(hwnd)
		at := win32.PointParam(lparam)
		v.drag = &at
		v.from.X, v.from.Y = v.offset()
		win32.SetCapture(hwnd)
	case win32.WM_MOUSEMOVE:
		if v.drag != nil {
			at := win32.PointParam(lparam)
			v.scrollPx(v.from.X+v.drag.X-at.X, v.from.Y+v.drag.Y-at.Y)
		}
	case win32.WM_LBUTTONUP:
		v.drag = nil
		win32.ReleaseCapture()
	case win32.WM_CAPTURECHANGED:
		v.drag = nil
	case win32.WM_SETFOCUS, win32.WM_KILLFOCUS:
		v.focused = msg == win32.WM_SETFOCUS
		win32.Invalidate(hwnd)
	default:
		return 0, false
	}
	return 0, true
}

// key scrolls with the keyboard; false: the key has no meaning here.
func (v *PageView) key(key uintptr, line, page int32) bool {
	switch key {
	case win32.VK_UP:
		v.scrollBy(0, -line)
	case win32.VK_DOWN:
		v.scrollBy(0, line)
	case win32.VK_LEFT:
		v.scrollBy(-line, 0)
	case win32.VK_RIGHT:
		v.scrollBy(line, 0)
	case win32.VK_PRIOR:
		v.scrollBy(0, -page)
	case win32.VK_NEXT:
		v.scrollBy(0, page)
	case win32.VK_HOME:
		v.scrollTo(v.pics.x, 0)
	case win32.VK_END:
		v.scrollTo(v.pics.x, 1<<30)
	default:
		return false
	}
	return true
}

// wheel scrolls, or zooms with Ctrl.
func (v *PageView) wheel(notches, line int32) {
	switch {
	case !win32.KeyDown(win32.VK_CONTROL):
		v.scrollBy(0, -notches*line/win32.WHEEL_DELTA)
	case notches > 0:
		v.Zoom(1)
	default:
		v.Zoom(-1)
	}
}

func (v *PageView) scrollBar(hwnd win32.HWND, code uint16, line, page int32) {
	x, y := v.offset()
	switch code {
	case win32.SB_LINEUP:
		y -= line
	case win32.SB_LINEDOWN:
		y += line
	case win32.SB_PAGEUP:
		y -= page
	case win32.SB_PAGEDOWN:
		y += page
	case win32.SB_THUMBTRACK:
		y = win32.VScrollTrack(hwnd)
	}
	v.scrollPx(x, y)
}

// Retry forgets the pages that did not come.
func (p *Pictures) Retry() {
	for i := range p.pages {
		if p.pages[i].failed {
			p.pages[i].asked, p.pages[i].failed = false, false
		}
	}
}
