// Package pixpack ports tools/pack/PixPack.ts from the TS Engine to
// Go, using stdlib image/png. It provides the sprite-codec primitives
// (palette generation, pixel-order scoring, frame writing, and the
// top-level ConvertImage entry point) used by later pack stages.
package pixpack

import (
	"fmt"
	"image"
	"image/color"
	_ "image/png" // register PNG decoder
	"os"
)

// Bitmap is the RGBA buffer shim mirroring Jimp's bitmap.data layout
// for byte-faithful palette/RLE logic ports from TS PixPack.
//
// Layout: len(Data) == Width*Height*4; byte order per pixel is R, G,
// B, A; pixels are row-major (pixel (x,y) starts at byte
// (x + y*Width) * 4).
//
// NAI-213-D-PIXPACK-RGBA-LAYOUT: custom RGBA buffer instead of
// third-party Jimp dep. Permanent.
type Bitmap struct {
	Width, Height int
	Data          []uint8
}

// decodePNG reads <path>, decodes it as PNG, and returns a Bitmap
// with the pixels laid out as R, G, B, A row-major.
//
// The channels are straight (non-premultiplied) alpha, as in Jimp's
// bitmap.data, which PixPack.ts reads the colour of every pixel from
// without looking at alpha. Go's color.Color.RGBA() is alpha-premultiplied,
// so going through it darkened every translucent pixel (R,G,B scaled by
// A/255) and turned fully transparent pixels black — different palette
// entries than TS for any sprite with alpha below 255.
func decodePNG(path string) (*Bitmap, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("decodePNG: open %q: %w", path, err)
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decodePNG: decode %q: %w", path, err)
	}

	bounds := img.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()
	data := make([]uint8, w*h*4)

	// 8-bit RGBA PNGs decode to *image.NRGBA, whose Pix already is the
	// file's straight RGBA — including the colour of alpha-0 pixels, which
	// no colour-model conversion preserves.
	if nrgba, ok := img.(*image.NRGBA); ok {
		for y := range h {
			off := nrgba.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			copy(data[y*w*4:], nrgba.Pix[off:off+w*4])
		}
		return &Bitmap{Width: w, Height: h, Data: data}, nil
	}

	for y := range h {
		for x := range w {
			c := color.NRGBAModel.Convert(img.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.NRGBA)
			pos := (x + y*w) * 4
			data[pos+0] = c.R
			data[pos+1] = c.G
			data[pos+2] = c.B
			data[pos+3] = c.A
		}
	}
	return &Bitmap{Width: w, Height: h, Data: data}, nil
}
