package docgen

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
)

// Format is an image file format of §9.2.
type Format string

const (
	PNG  Format = "png"
	JPEG Format = "jpeg"
	TIFF Format = "tiff"
	HEIC Format = "heic" // needs sips (Tools.Image), macOS only
)

// Ext returns the usual file extension, with the dot.
func (f Format) Ext() string {
	switch f {
	case JPEG:
		return ".jpg"
	case TIFF:
		return ".tif"
	}
	return "." + string(f)
}

// ErrNeedsTools says that the format cannot be written in pure Go; use Tools.Image.
var ErrNeedsTools = errors.New("docgen: format needs the macOS tools")

// Encode writes img in format f with dpi as its resolution where the format records one.
func Encode(f Format, img *image.Gray, dpi int) ([]byte, error) {
	var b bytes.Buffer
	switch f {
	case PNG:
		if err := png.Encode(&b, img); err != nil {
			return nil, err
		}
	case JPEG:
		if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
			return nil, err
		}
	case TIFF:
		return encodeTIFF(img, dpi), nil
	case HEIC:
		return nil, fmt.Errorf("%w: %s", ErrNeedsTools, f)
	default:
		return nil, fmt.Errorf("docgen: unknown format %q", f)
	}
	return b.Bytes(), nil
}

// encodeTIFF writes a baseline TIFF (little endian, 8-bit gray, uncompressed, one strip); the
// standard library has no TIFF encoder and §4.5 allows no x/image.
func encodeTIFF(img *image.Gray, dpi int) []byte {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	const (
		short    = 3
		long     = 4
		rational = 5
		nTags    = 12
	)
	data := 8                     // pixels right after the header
	ifd := data + w*h + (w*h)%2   // word-aligned
	res := ifd + 2 + nTags*12 + 4 // two RATIONALs after the IFD
	le := binary.LittleEndian
	out := make([]byte, 0, res+16)
	out = append(out, 'I', 'I', 42, 0)
	out = le.AppendUint32(out, uint32(ifd))
	for y := 0; y < h; y++ {
		out = append(out, img.Pix[y*img.Stride:y*img.Stride+w]...)
	}
	if (w*h)%2 == 1 {
		out = append(out, 0)
	}
	out = le.AppendUint16(out, nTags)
	tag := func(id, typ uint16, value uint32) {
		out = le.AppendUint16(out, id)
		out = le.AppendUint16(out, typ)
		out = le.AppendUint32(out, 1)
		if typ == short {
			out = le.AppendUint16(out, uint16(value))
			out = le.AppendUint16(out, 0)
		} else {
			out = le.AppendUint32(out, value)
		}
	}
	tag(256, long, uint32(w))       // ImageWidth
	tag(257, long, uint32(h))       // ImageLength
	tag(258, short, 8)              // BitsPerSample
	tag(259, short, 1)              // Compression: none
	tag(262, short, 1)              // PhotometricInterpretation: BlackIsZero
	tag(273, long, uint32(data))    // StripOffsets
	tag(277, short, 1)              // SamplesPerPixel
	tag(278, long, uint32(h))       // RowsPerStrip
	tag(279, long, uint32(w*h))     // StripByteCounts
	tag(282, rational, uint32(res)) // XResolution
	tag(283, rational, uint32(res)) // YResolution (same value)
	tag(296, short, 2)              // ResolutionUnit: inch
	out = le.AppendUint32(out, 0)   // no next IFD
	out = le.AppendUint32(out, uint32(dpi))
	out = le.AppendUint32(out, 1)
	return out
}
