package pcgui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/phsc84/safekit/guitest"
	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
)

// pixelsOf counts the pixels of a color in a picture of the window.
func pixelsOf(t *testing.T, n *native, c widget.Color) int {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GUITEST_SHOTS", dir)
	guitest.Shot(t, n.w.hwnd, "marks")
	f, err := os.Open(filepath.Join(dir, "marks.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	k := 0
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			if r, g, b, _ := img.At(x, y).RGBA(); widget.RGB(byte(r>>8), byte(g>>8), byte(b>>8)) == c {
				k++
			}
		}
	}
	return k
}

// Frames and signs are on the screen in the same color, and go with the value the user changes (C245). Nothing on the
// page moves for it.
func TestWindowMarks(t *testing.T) {
	n, m, _ := newTestNative(t)
	resize(t, n.w, n.w.theme.Scale, windowW, windowH)
	m.set(func() { m.answer["/v1/waiting/rv-000001"] = "waiting" })
	n.s.goTo(waitingAt("rv-000001"))
	n.shown(t)
	n.until(t, "the images", func() bool { return n.pics.Loaded() > 0 })
	date := n.w.theme.Palette.Mark2
	if k := pixelsOf(t, n, date); k != 0 {
		t.Fatalf("%d pixels before the places are known", k)
	}
	places := func() (out []win32.Rect) {
		for _, h := range n.bodyB.focus {
			out = append(out, win32.WindowRect(h))
		}
		return out
	}
	before, field := len(places()), win32.WindowRect(n.bodyB.focus["date"])
	pages := win32.WindowRect(n.bodyB.pages.HWND())
	m.set(func() { m.answer["/v1/waiting/rv-000001/places"] = "places" })
	n.s.reload()
	n.until(t, "the places", func() bool { return n.s.page.(*waitingPage).st.Places != nil })
	n.renderNow()
	if len(places()) != before || win32.WindowRect(n.bodyB.focus["date"]) != field || win32.WindowRect(n.bodyB.pages.HWND()) != pages {
		t.Error("the page moved when the places came")
	}
	both := pixelsOf(t, n, date)
	if account := win32.Text(n.bodyB.focus["account"]); account != "Privat, LI78 •••• 3456" {
		t.Errorf("account %q", account)
	}
	n.s.input("date", "2026-11-04", false)
	n.renderNow()
	if k := pixelsOf(t, n, date); both < 300 || k != 0 {
		t.Errorf("%d pixels of the date, %d after it was changed", both, k)
	}
	n.s.input("date", "2026-11-03", false)
	n.renderNow()
	if k := pixelsOf(t, n, date); k != both {
		t.Errorf("%d pixels with the old date again, %d before", k, both)
	}
}
