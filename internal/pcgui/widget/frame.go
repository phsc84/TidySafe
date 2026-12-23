//go:build windows

package widget

import "github.com/phsc84/tidysafe/internal/pcgui/win32"

// setFrameColor is replaced in tests.
var setFrameColor = win32.SetFrameColor

// ApplyFrame gives the title bar of the top-level window hwnd the color of
// the sidebar; in high contrast, Windows colors it. The
// border keeps the color set in Windows.
func ApplyFrame(hwnd win32.HWND, p Palette, highContrast bool) {
	caption, text := uint32(p.SurfaceAlt), uint32(p.Text)
	if highContrast {
		caption, text = win32.DWMWA_COLOR_DEFAULT, win32.DWMWA_COLOR_DEFAULT
	}
	setFrameColor(hwnd, win32.DWMWA_CAPTION_COLOR, caption)
	setFrameColor(hwnd, win32.DWMWA_TEXT_COLOR, text)
}
