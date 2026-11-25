package pixpack

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"slices"
)

func TestDecodePNG_2x2(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "test.png")
	writeTestPNG(t, path, 2, 2, []color.RGBA{
		{255, 0, 0, 255}, {0, 255, 0, 255},
		{0, 0, 255, 255}, {255, 255, 0, 255},
	})

	bm, err := decodePNG(path)
	if err != nil {
		t.Fatalf("decodePNG: %v", err)
	}
	if bm.Width != 2 || bm.Height != 2 {
		t.Errorf("Width=%d Height=%d, want 2,2", bm.Width, bm.Height)
	}
	if bm.Data[0] != 255 || bm.Data[1] != 0 || bm.Data[2] != 0 {
		t.Errorf("(0,0) RGB = %d,%d,%d, want 255,0,0", bm.Data[0], bm.Data[1], bm.Data[2])
	}
	pos11 := (1 + 1*2) * 4
	if bm.Data[pos11+0] != 255 || bm.Data[pos11+1] != 255 || bm.Data[pos11+2] != 0 {
		t.Errorf("(1,1) RGB = %d,%d,%d, want 255,255,0",
			bm.Data[pos11+0], bm.Data[pos11+1], bm.Data[pos11+2])
	}
}

// writeTestPNG writes an RGBA PNG to path with the given pixels (row-major).
func writeTestPNG(t *testing.T, path string, w, h int, pixels []color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, p := range pixels {
		x := i % w
		y := i / w
		img.Set(x, y, p)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

// TestDecodePNG_StraightAlpha pins that the Bitmap holds the PNG's
// straight (non-premultiplied) RGBA, as Jimp's bitmap.data does: PixPack.ts
// builds the palette from R, G, B alone, whatever the alpha. The decoder
// used to go through color.Color.RGBA(), which premultiplies: (200,100,50)
// at alpha 128 became (100,50,25), and an alpha-0 pixel became black.
func TestDecodePNG_StraightAlpha(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	src.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
	src.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 0, B: 255, A: 0})
	src.SetNRGBA(2, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	path := filepath.Join(t.TempDir(), "alpha.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, src); err != nil {
		t.Fatal(err)
	}
	f.Close()

	bm, err := decodePNG(path)
	if err != nil {
		t.Fatalf("decodePNG: %v", err)
	}
	want := []uint8{200, 100, 50, 128, 255, 0, 255, 0, 10, 20, 30, 255}
	if !bytes.Equal(bm.Data, want) {
		t.Fatalf("Data = %v, want %v", bm.Data, want)
	}
	// The translucent pixel keeps its file colour in the palette and the
	// alpha-0 magenta pixel is the transparent colour, as in TS.
	if got, wantPal := generatePalette(bm), []int32{0xff00ff, 0xc86432, 0x0a141e}; !slices.Equal(got, wantPal) {
		t.Fatalf("palette = %x, want %x", got, wantPal)
	}
}

// TestDecodePNG_PalettedWithTransparency covers the non-NRGBA decode path:
// a paletted PNG with a tRNS chunk keeps the palette entry's colour for a
// translucent index.
func TestDecodePNG_PalettedWithTransparency(t *testing.T) {
	src := image.NewPaletted(image.Rect(0, 0, 2, 1), color.Palette{
		color.NRGBA{R: 200, G: 100, B: 50, A: 128},
		color.NRGBA{R: 10, G: 20, B: 30, A: 255},
	})
	src.SetColorIndex(0, 0, 0)
	src.SetColorIndex(1, 0, 1)
	path := filepath.Join(t.TempDir(), "pal.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, src); err != nil {
		t.Fatal(err)
	}
	f.Close()

	bm, err := decodePNG(path)
	if err != nil {
		t.Fatalf("decodePNG: %v", err)
	}
	want := []uint8{200, 100, 50, 128, 10, 20, 30, 255}
	if !bytes.Equal(bm.Data, want) {
		t.Fatalf("Data = %v, want %v", bm.Data, want)
	}
}
