//go:build ignore

// Generates the tray icons of the PC app and its application icon (SPEC App. I.4) as .ico files
// with PNG images, drawn from the same shapes as internal/ui/static/icon.svg (blue square, white
// folder, check mark), plus a state mark. Run from the repository root when the design changes:
//
//	go run deploy/pc/icons/gen.go
//
// then regenerate the resource file (App. I.4). Images are drawn with 4×4 supersampling.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
)

type shape func(x, y float64) bool // coordinates in the 64×64 design space

func roundRect(x0, y0, x1, y1, r float64) shape {
	return func(x, y float64) bool {
		if x < x0 || x > x1 || y < y0 || y > y1 {
			return false
		}
		cx, cy := math.Max(x0+r, math.Min(x, x1-r)), math.Max(y0+r, math.Min(y, y1-r))
		return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r
	}
}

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

// folder is the folder of icon.svg: body from (12,20) to (52,48) with a tab at the top left.
var folder = union(roundRect(12, 21, 52, 48, 4), roundRect(12, 16, 30, 26, 4))

var check = union(segment(23, 35, 29.5, 41.5, 5), segment(29.5, 41.5, 42, 29, 5))

type layer struct {
	s shape
	c color.NRGBA
}

var (
	blue   = color.NRGBA{0x0F, 0x6C, 0xBD, 0xFF}
	grey   = color.NRGBA{0x70, 0x70, 0x70, 0xFF}
	white  = color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
	amber  = color.NRGBA{0xF7, 0xA4, 0x00, 0xFF}
	red    = color.NRGBA{0xC5, 0x0F, 0x1F, 0xFF}
	ring   = color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
	clearC = color.NRGBA{}
)

func base(bg color.NRGBA) []layer {
	return []layer{{roundRect(0, 0, 64, 64, 12), bg}, {folder, white}, {check, bg}}
}

// badge is a state mark at the lower right with a white ring.
func badge(c color.NRGBA, mark shape) []layer {
	l := []layer{{circle(48, 48, 16), ring}, {circle(48, 48, 13), c}}
	if mark != nil {
		l = append(l, layer{mark, white})
	}
	return l
}

var cross = union(segment(42.5, 42.5, 53.5, 53.5, 4), segment(53.5, 42.5, 42.5, 53.5, 4))
var bang = union(segment(48, 40, 48, 50, 4.5), circle(48, 55.5, 2.4))

func icons() map[string][]layer {
	cat := func(a ...[]layer) []layer {
		var out []layer
		for _, x := range a {
			out = append(out, x...)
		}
		return out
	}
	return map[string][]layer{
		"app":        base(blue),
		"connected":  base(blue),
		"attention":  cat(base(blue), badge(amber, nil)),
		"critical":   cat(base(blue), badge(red, nil)),
		"connecting": base(grey),
		"offline":    cat(base(grey), badge(grey, cross)),
		"daemondown": cat(base(blue), badge(red, cross)),
		"error":      cat(base(blue), badge(red, bang)),
	}
}

func render(ls []layer, size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const ss = 4
	scale := 64 / float64(size)
	for py := range size {
		for px := range size {
			var r, g, b, a float64
			for sy := range ss {
				for sx := range ss {
					x := (float64(px) + (float64(sx)+0.5)/ss) * scale
					y := (float64(py) + (float64(sy)+0.5)/ss) * scale
					c := clearC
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
			n := float64(ss * ss)
			if a == 0 {
				continue
			}
			img.SetNRGBA(px, py, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(a / n * 255)})
		}
	}
	return img
}

// writeICO writes an .ico with one PNG image per size (Windows Vista and later read PNG entries).
func writeICO(path string, ls []layer, sizes []int) error {
	var imgs [][]byte
	for _, s := range sizes {
		var buf bytes.Buffer
		if err := png.Encode(&buf, render(ls, s)); err != nil {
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
	for name, ls := range icons() {
		// 96 and 128 for the balloon icon (C77), which Windows draws larger than SM_CXICON.
		sizes := []int{16, 20, 24, 32, 40, 48, 64, 96, 128}
		if name == "app" {
			sizes = []int{16, 24, 32, 48, 64, 128, 256}
		}
		if err := writeICO(filepath.Join(dir, name+".ico"), ls, sizes); err != nil {
			log.Fatal(err)
		}
	}
}
