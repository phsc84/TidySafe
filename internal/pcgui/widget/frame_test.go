//go:build windows

package widget

import (
	"maps"
	"testing"

	"github.com/phsc84/tidysafe/internal/pcgui/win32"
)

// the origin, TB-2: the palette's colors in light, those of
// Windows in high contrast, and no other attribute (TB-4).
func TestApplyFrame(t *testing.T) {
	defer func() { setFrameColor = win32.SetFrameColor }()
	for _, tc := range []struct {
		highContrast bool
		want         map[uint32]uint32
	}{
		{false, map[uint32]uint32{win32.DWMWA_CAPTION_COLOR: uint32(RGB(0xF0, 0xF2, 0xF5)), win32.DWMWA_TEXT_COLOR: uint32(Light.Text)}},
		{true, map[uint32]uint32{win32.DWMWA_CAPTION_COLOR: win32.DWMWA_COLOR_DEFAULT, win32.DWMWA_TEXT_COLOR: win32.DWMWA_COLOR_DEFAULT}},
	} {
		got := map[uint32]uint32{}
		setFrameColor = func(hwnd win32.HWND, attribute, color uint32) {
			if hwnd != 7 {
				t.Fatalf("window %d", hwnd)
			}
			got[attribute] = color
		}
		ApplyFrame(7, Light, tc.highContrast)
		if !maps.Equal(got, tc.want) {
			t.Errorf("high contrast %v: %x, want %x", tc.highContrast, got, tc.want)
		}
	}
}
