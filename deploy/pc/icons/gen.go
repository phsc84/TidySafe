//go:build ignore

// Generates the tray icons of the PC app (SPEC App. I.4) as .ico files with PNG images: the program
// icon (assets/icon) with a state mark, and without one for the balloon. Run from the repository root
// when the design changes:
//
//	go run deploy/pc/icons/gen.go
//
// Images are drawn with 16×16 supersampling.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
)

type shape func(x, y float64) bool // coordinates in the 64×64 design space

func circle(cx, cy, r float64) shape {
	return func(x, y float64) bool { return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r }
}

// segment is a thick line with round caps.
func segment(ax, ay, bx, by, w float64) shape {
	return func(x, y float64) bool {
		dx, dy := bx-ax, by-ay
		t := math.Max(0, math.Min(1, ((x-ax)*dx+(y-ay)*dy)/(dx*dx+dy*dy)))
		px, py := ax+t*dx-x, ay+t*dy-y
		return px*px+py*py <= w*w/4
	}
}

func union(s ...shape) shape {
	return func(x, y float64) bool {
		for _, f := range s {
			if f(x, y) {
				return true
			}
		}
		return false
	}
}

type layer struct {
	s shape
	c color.NRGBA
}

var (
	green = color.NRGBA{0x10, 0x89, 0x3E, 0xFF}
	amber = color.NRGBA{0xF7, 0xA4, 0x00, 0xFF}
	red   = color.NRGBA{0xC5, 0x0F, 0x1F, 0xFF}
	white = color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
)

// badge is a state mark at the lower right with a white ring.
func badge(c color.NRGBA, mark shape) []layer {
	l := []layer{{circle(48, 48, 16), white}, {circle(48, 48, 13), c}}
	if mark != nil {
		l = append(l, layer{mark, white})
	}
	return l
}

var cross = union(segment(42.5, 42.5, 53.5, 53.5, 4), segment(53.5, 42.5, 42.5, 53.5, 4))

var icons = map[string][]layer{
	"program":   nil,
	"connected": badge(green, nil),
	"attention": badge(amber, nil),
	"error":     badge(red, cross),
}

// programIcon is the largest picture of the program icon.
func programIcon() (*image.NRGBA, error) {
	b, err := os.ReadFile(filepath.Join("assets", "icon", "TidySafe_light_1536px.png"))
	if err != nil {
		return nil, err
	}
	p, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	img := image.NewNRGBA(image.Rect(0, 0, p.Bounds().Dx(), p.Bounds().Dy()))
	draw.Draw(img, img.Rect, p, p.Bounds().Min, draw.Src)
	return img, nil
}

func render(base *image.NRGBA, ls []layer, size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const ss = 16
	scale := 64 / float64(size)
	perUnit := float64(base.Rect.Dx()) / 64
	for py := range size {
		for px := range size {
			var r, g, b, a float64
			for sy := range ss {
				for sx := range ss {
					x := (float64(px) + (float64(sx)+0.5)/ss) * scale
					y := (float64(py) + (float64(sy)+0.5)/ss) * scale
					c := base.NRGBAAt(int(x*perUnit), int(y*perUnit))
					for _, l := range ls {
						if l.s(x, y) {
							c = l.c
						}
					}
					fa := float64(c.A) / 255
					r += float64(c.R) * fa
					g += float64(c.G) * fa
					b += float64(c.B) * fa
					a += fa
				}
			}
			if a == 0 {
				continue
			}
			img.SetNRGBA(px, py, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(a / (ss * ss) * 255)})
		}
	}
	return img
}

// writeICO writes an .ico with one PNG image per size (Windows Vista and later read PNG entries).
func writeICO(path string, base *image.NRGBA, ls []layer, sizes []int) error {
	var imgs [][]byte
	for _, s := range sizes {
		var buf bytes.Buffer
		if err := png.Encode(&buf, render(base, ls, s)); err != nil {
			return err
		}
		imgs = append(imgs, buf.Bytes())
	}
	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for i, s := range sizes {
		dim := uint8(s)
		if s >= 256 {
			dim = 0
		}
		binary.Write(&out, binary.LittleEndian, struct {
			W, H, Colors, Reserved uint8
			Planes, Bits           uint16
			Size, Offset           uint32
		}{dim, dim, 0, 0, 1, 32, uint32(len(imgs[i])), uint32(offset)})
		offset += len(imgs[i])
	}
	for _, b := range imgs {
		out.Write(b)
	}
	return os.WriteFile(path, out.Bytes(), 0o644)
}

func main() {
	dir := filepath.Join("deploy", "pc", "icons")
	base, err := programIcon()
	if err != nil {
		log.Fatal(err)
	}
	for name, ls := range icons {
		// 96 and 128 for the balloon icon (C77), which Windows draws larger than SM_CXICON.
		sizes := []int{16, 20, 24, 32, 40, 48, 64, 96, 128}
		if err := writeICO(filepath.Join(dir, name+".ico"), base, ls, sizes); err != nil {
			log.Fatal(err)
		}
	}
}
