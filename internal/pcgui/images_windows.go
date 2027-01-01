package pcgui

import (
	"image"
	"reflect"
	"strings"

	"github.com/phsc84/tidysafe/internal/pcgui/view"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
)

// images shows the pages of a document. How far they are scrolled belongs to the window.
func (b *builder) images(st *stack, gap int32, v view.Images) {
	n := b.n
	if key := strings.Join(v.Paths, " "); n.pics == nil || n.picsKey != key {
		n.freePics()
		n.pics, n.picsKey = widget.NewPictures(len(v.Paths)), key
	}
	pics := n.pics
	frames := n.framesOf(v)
	for i, f := range frames {
		pics.SetMarks(i, f)
	}
	p, err := widget.NewPageView(n.w.theme, st.panel.HWND(), uintptr(b.id(nil)), pics)
	if err != nil {
		b.updates = append(b.updates, func(view.Block) {})
		return
	}
	b.updates = append(b.updates, func(bl view.Block) {
		now := n.framesOf(bl.(view.Images))
		if reflect.DeepEqual(now, frames) {
			return
		}
		frames = now
		for i, f := range frames {
			pics.SetMarks(i, f)
		}
		p.Refresh()
	})
	st.panel.Adopt(p.HWND())
	b.pages = p
	b.named(v.ID, p.HWND())
	p.Need = func(i int) {
		n.s.picture(v.Paths[i], func(img image.Image) {
			pics.Set(i, img)
			if n.bodyB != nil && n.bodyB.pages != nil && n.pics == pics {
				n.bodyB.pages.Refresh()
			}
		})
	}
	st.add(gap, 0, cell{hwnd: p.HWND(), fill: true, size: func(int32) int32 { return b.pagesH }})
}

// framesOf are the frames of each page.
func (n *native) framesOf(v view.Images) [][]widget.Mark {
	out := make([][]widget.Mark, len(v.Paths))
	for _, f := range v.Frames {
		if f.Page >= 1 && f.Page <= len(out) {
			out[f.Page-1] = append(out[f.Page-1], widget.Mark{Left: int32(f.Left), Top: int32(f.Top), Right: int32(f.Right), Bottom: int32(f.Bottom),
				Color: markColor(n.w.theme.Palette, f.Mark)})
		}
	}
	return out
}

func markColor(p widget.Palette, m view.Mark) widget.Color {
	switch m {
	case view.MarkAccount:
		return p.Mark1
	case view.MarkDate:
		return p.Mark2
	}
	return p.Mark3
}

// glyphMark is a filled square.
var glyphMark = widget.Glyph{Code: 0xE73B, Fallback: "■"}

// sign is the cell with the sign of a mark, and how to show or hide it. It keeps its room, so nothing moves.
func (b *builder) sign(st *stack, m view.Mark, framed bool) (cell, func(framed bool)) {
	c, i := st.icon(glyphMark, markColor(b.n.w.theme.Palette, m), "Framed on the page image")
	if i == nil {
		return c, func(bool) {}
	}
	show := func(framed bool) { win32.SetVisible(c.hwnd, framed) }
	show(framed)
	return c, show
}

const legendName = 64

// legend explains the marks below the page images.
func (b *builder) legend(st *stack, gap int32, v view.Legend) {
	pal := b.n.w.theme.Palette
	var sets []func(view.LegendRow)
	for i, r := range v.Rows {
		if i > 0 {
			gap = 0
		}
		sign, show := b.sign(st, r.Mark, r.Framed)
		text := st.text(r.Text, widget.TextBody, pal.Text)
		st.add(gap, lineHeight, sign, cell{hwnd: st.panel.Paragraph(r.Name, widget.TextBody, pal.TextSecondary), dip: legendName, style: widget.TextBody, wrap: true}, text)
		sets = append(sets, func(r view.LegendRow) {
			show(r.Framed)
			setText(text.hwnd, r.Text)
		})
	}
	b.updates = append(b.updates, func(bl view.Block) {
		for i, r := range bl.(view.Legend).Rows {
			sets[i](r)
		}
	})
}
