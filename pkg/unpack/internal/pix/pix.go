package pix

import (
	"cmp"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/pixpack"
)

// background is the sheet/sprite fill color mirroring Jimp's `color: 0xff00ffff`
// (RGBA bytes: R=0xFF G=0x00 B=0xFF A=0xFF — opaque magenta).
// TS Pix.ts:198-203 (sheet) and TS Pix.ts:260-264 (packPng single sprite).
var background = color.NRGBA{R: 0xFF, G: 0x00, B: 0xFF, A: 0xFF}

// Sprite holds the decoded fields of a single RS2 sprite.
// Mirrors the TS Pix constructor parameters (TS Pix.ts:20-31).
type Sprite struct {
	// Pixels holds palette indices in row-major order (cropRight × cropBottom).
	// TS Pix.ts:22 — `pixels: Uint8Array`
	Pixels []uint8
	// Palette holds RGB colors; index 0 is always transparent (value 0).
	// TS Pix.ts:23 — `palette: Int32Array`
	Palette []int32
	// Width / Height are the logical cell dimensions of the full spritesheet cell.
	// TS Pix.ts:24-25
	Width  int
	Height int
	// Crop fields describe the sub-region occupied by actual pixel data.
	// CropRight and CropBottom are the pixel-data width and height.
	// TS Pix.ts:26-29
	CropLeft   int
	CropTop    int
	CropRight  int
	CropBottom int
	// PixelOrder: 0 = row-major, 1 = column-major in the stored pixel stream.
	// TS Pix.ts:30
	PixelOrder int
}

// isPrime is O(sqrt(n)). TS Pix.ts:10-18.
func isPrime(n int) bool {
	if n <= 1 {
		return false
	}
	for i, s := 2, int(math.Sqrt(float64(n))); i <= s; i++ {
		if n%i == 0 {
			return false
		}
	}
	return true
}

// UnpackJag decodes sprite index from the named entry in jag.
// Returns (nil, nil) when there is no sprite at that index (mirrors TS null return).
// TS Pix.ts:72-139.
func UnpackJag(jag *jagfile.Jagfile, name string, index int) (sprite *Sprite, err error) {
	// TS reads past the end of dat/idx yield undefined (no throw) and a later
	// position guard returns null. Go's packet reader panics on overrun
	// instead — recover to the same no-sprite outcome. Real cache data is
	// stopped by the explicit TS guards below; this only fires for malformed
	// members (e.g. a jag's own index.dat being probed as a sprite).
	defer func() {
		if r := recover(); r != nil {
			sprite, err = nil, nil
		}
	}()
	return unpackJag(jag, name, index)
}

func unpackJag(jag *jagfile.Jagfile, name string, index int) (*Sprite, error) {
	// TS Pix.ts:73-78 — read dat + idx, return null if missing.
	dat, err := jag.Read(name + ".dat")
	if err != nil {
		return nil, nil //nolint:nilerr // mirror TS: missing file → null
	}
	idx, err := jag.Read("index.dat")
	if err != nil {
		return nil, nil //nolint:nilerr // mirror TS: missing file → null
	}

	// TS Pix.ts:80 — idx.pos = dat.g2()
	// dat.g2() reads a uint16 from dat telling us where in index.dat to start.
	datG2 := int(dat.G2())
	idx.Pos = datG2

	// TS Pix.ts:82-84 — if (idx.pos >= idx.length) return null
	if idx.Pos >= len(idx.Data) {
		return nil, nil
	}

	// TS Pix.ts:86-93 — read width, height, palette.
	width := int(idx.G2())
	height := int(idx.G2())

	paletteCount := int(idx.G1())
	palette := make([]int32, paletteCount)
	// palette[0] is always 0 (transparent key), indices 1..paletteCount-1 are read.
	for i := range paletteCount - 1 {
		palette[i+1] = int32(idx.G3())
	}

	// TS Pix.ts:95-97 — second bounds check after palette read.
	if idx.Pos >= len(idx.Data) {
		return nil, nil
	}

	// TS Pix.ts:99-103 — skip past earlier sprites to reach the requested index.
	// Each sprite entry in index.dat costs: 1+1+2+2+1 = 7 bytes (cropX,cropY,w,h,pixelOrder).
	// The pixel data size is idx.g2()*idx.g2() bytes in dat.
	for range index {
		idx.Pos += 2 // cropLeft, cropTop (1 byte each)
		w := int(idx.G2())
		h := int(idx.G2())
		dat.Pos += w * h
		idx.Pos++ // pixelOrder
	}

	// TS Pix.ts:105-107 — bounds check after skip loop.
	if idx.Pos >= len(idx.Data) || dat.Pos >= len(dat.Data) {
		return nil, nil
	}

	// TS Pix.ts:109-113 — read crop fields + pixelOrder for this sprite.
	cropLeft := int(idx.G1())
	cropTop := int(idx.G1())
	cropRight := int(idx.G2())
	cropBottom := int(idx.G2())
	pixelOrder := int(idx.G1())

	// TS Pix.ts:115-117 — strict post-read bounds check.
	if idx.Pos > len(idx.Data) {
		return nil, nil
	}

	// TS Pix.ts:119-124 — allocate and bounds-check pixel buffer.
	pixLen := cropRight * cropBottom
	pixels := make([]uint8, pixLen)

	if dat.Pos+pixLen > len(dat.Data) {
		return nil, nil
	}

	// TS Pix.ts:126-136 — decode pixel stream by pixelOrder.
	if pixelOrder == 0 {
		// Row-major: pixels stored left→right, top→bottom.
		for i := range pixLen {
			pixels[i] = dat.G1()
		}
	} else if pixelOrder == 1 {
		// Column-major: pixels stored top→bottom within each column.
		for x := range cropRight {
			for y := range cropBottom {
				pixels[y*cropRight+x] = dat.G1()
			}
		}
	}
	// TS Pix.ts:126-136: an unrecognised pixelOrder falls through BOTH branches —
	// pixels stay all-zero, dat.pos is NOT advanced, and a valid Pix is still
	// returned (the sprite loop continues). Mirror that exactly; do not error or
	// stop the loop here.

	// TS Pix.ts:138
	return &Sprite{
		Pixels:     pixels,
		Palette:    palette,
		Width:      width,
		Height:     height,
		CropLeft:   cropLeft,
		CropTop:    cropTop,
		CropRight:  cropRight,
		CropBottom: cropBottom,
		PixelOrder: pixelOrder,
	}, nil
}

// packPng converts a single Sprite into an NRGBA image.
// Background pixels (palette index 0) are left as opaque magenta (0xFF00FFFF).
// TS Pix.ts:259-308 (packPng method).
func (s *Sprite) packPng() *image.NRGBA {
	// TS Pix.ts:260-264 — create image filled with opaque magenta background.
	img := image.NewNRGBA(image.Rect(0, 0, s.Width, s.Height))
	// Fill with background color (magenta 0xFF00FFFF).
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = background.R
		img.Pix[i+1] = background.G
		img.Pix[i+2] = background.B
		img.Pix[i+3] = background.A
	}

	// setPx writes one opaque palette pixel, silently skipping out-of-bounds
	// coordinates: TS writes through Jimp's bitmap Buffer, and a JS Buffer
	// write past its length is a silent no-op — degenerate crop metadata
	// (CropLeft+CropRight > Width etc.) must not panic here.
	setPx := func(x, y int, rgb int32) {
		if x < 0 || y < 0 || x >= s.Width || y >= s.Height {
			return
		}
		off := img.PixOffset(x, y)
		img.Pix[off] = uint8((rgb >> 16) & 0xFF)
		img.Pix[off+1] = uint8((rgb >> 8) & 0xFF)
		img.Pix[off+2] = uint8(rgb & 0xFF)
		img.Pix[off+3] = 0xFF
	}

	// TS Pix.ts:267-285 (pixelOrder==0) / TS Pix.ts:286-304 (pixelOrder==1).
	if s.PixelOrder == 0 {
		pixLen := s.CropRight * s.CropBottom
		for i := range pixLen {
			paletteIdx := s.Pixels[i]
			if paletteIdx == 0 {
				continue // TS: index===0 → skip (leave magenta background)
			}
			setPx(s.CropLeft+(i%s.CropRight), s.CropTop+(i/s.CropRight), s.Palette[paletteIdx])
		}
	} else {
		for x := range s.CropRight {
			for y := range s.CropBottom {
				paletteIdx := s.Pixels[y*s.CropRight+x]
				if paletteIdx == 0 {
					continue // TS: index===0 → skip
				}
				setPx(s.CropLeft+x, s.CropTop+y, s.Palette[paletteIdx])
			}
		}
	}

	return img
}

// sheetDimensions computes (sheetWidth, sheetHeight, ok) using the same
// algorithm as TS Pix.ts:161-194 (unpackJagToPng, defaulted preferHorizontal=true).
// Returns ok=false when the product does not equal count (sheet mismatch).
func sheetDimensions(count int) (sheetWidth, sheetHeight int, ok bool) {
	if isPrime(count) {
		// TS Pix.ts:164-166
		sheetWidth = count
		sheetHeight = 1
	} else {
		// TS Pix.ts:167-169
		sheetWidth = int(math.Ceil(math.Sqrt(float64(count))))
		sheetHeight = int(math.Ceil(float64(count) / float64(sheetWidth)))
	}

	// TS Pix.ts:172-188 — prefer horizontal: increment width, decrement height.
	if sheetWidth*sheetHeight > count {
		widthTries := 0
		for sheetWidth*sheetHeight > count && widthTries < 10 {
			sheetWidth++
			sheetHeight--
			widthTries++
		}
	}

	// TS Pix.ts:191-194 — validate exact fit.
	if sheetWidth*sheetHeight != count {
		return 0, 0, false
	}
	return sheetWidth, sheetHeight, true
}

// buildSheet lays the sprites out in rows on an opaque magenta sheet.
// TS Pix.ts buildSheet (@fba2f4a3).
func buildSheet(all []*Sprite, columns, rows int) *image.NRGBA {
	cellWidth, cellHeight := all[0].Width, all[0].Height
	sheet := image.NewNRGBA(image.Rect(0, 0, columns*cellWidth, rows*cellHeight))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(background), image.Point{}, draw.Src)
	for i, s := range all {
		at := image.Pt(i%columns*cellWidth, i/columns*cellHeight)
		draw.Draw(sheet, image.Rectangle{Min: at, Max: at.Add(image.Pt(cellWidth, cellHeight))}, s.packPng(), image.Point{}, draw.Src)
	}
	return sheet
}

// layoutByPalette finds the rows and columns the sprites had when they were
// packed. A palette lists the colours in the order in which they are met going
// through the sheet row by row, so the right layout gives the palette of the
// archive back. The layouts nearest a square are tried first, or the one of
// the sheet this one continues ("staticons" for "staticons2").
//
// ok is false if no layout does. TS Pix.unpackJagToPng (@fba2f4a3).
func layoutByPalette(jag *jagfile.Jagfile, name string, all []*Sprite) (columns, rows int, ok bool) {
	count := len(all)
	var layouts []int
	for c := 2; c <= count; c++ {
		if count%c == 0 {
			layouts = append(layouts, c)
		}
	}
	// TS compares |a - count/a|, then the wider first.
	distance := func(c int) int { return max(c-count/c, count/c-c) }
	slices.SortStableFunc(layouts, func(a, b int) int {
		return cmp.Or(cmp.Compare(distance(a), distance(b)), cmp.Compare(b, a))
	})

	if sibling := strings.TrimRight(name, "0123456789"); sibling != name {
		if c, ok := sheetColumns(jag, sibling); ok {
			if i := slices.Index(layouts, c); i >= 0 {
				layouts = slices.Insert(slices.Delete(layouts, i, i+1), 0, c)
			}
		}
	}

	for _, c := range layouts {
		if slices.Equal(coloursOf(buildSheet(all, c, count/c), len(all[0].Palette)), all[0].Palette[min(1, len(all[0].Palette)):]) {
			return c, count / c, true
		}
	}
	return 0, 0, false
}

// sheetColumns is the number of sprites in a row of the sheet that is made of
// a member of jag.
func sheetColumns(jag *jagfile.Jagfile, name string) (int, bool) {
	all, err := unpackAll(jag, name)
	if err != nil || len(all) == 0 {
		return 0, false
	}
	if len(all) == 1 {
		return 1, true
	}
	if c, _, ok := layoutByPalette(jag, name, all); ok {
		return c, true
	}
	c, _, ok := sheetDimensions(len(all))
	return c, ok
}

// coloursOf lists the colours of a sheet but the background in the order they
// appear, no more than limit of them.
func coloursOf(sheet *image.NRGBA, limit int) []int32 {
	seen := []int32{}
	for pos := 0; pos < len(sheet.Pix) && len(seen) < limit; pos += 4 {
		rgb := int32(sheet.Pix[pos])<<16 | int32(sheet.Pix[pos+1])<<8 | int32(sheet.Pix[pos+2])
		if rgb != 0xff00ff && !slices.Contains(seen, rgb) {
			seen = append(seen, rgb)
		}
	}
	return seen
}

// unpackAll decodes the sprites of a member of jag, 1000 at most.
func unpackAll(jag *jagfile.Jagfile, name string) ([]*Sprite, error) {
	var all []*Sprite
	for i := range 1000 {
		s, err := UnpackJag(jag, name, i)
		if err != nil {
			return nil, fmt.Errorf("pix: UnpackJag index %d: %w", i, err)
		}
		if s == nil {
			break
		}
		all = append(all, s)
	}
	return all, nil
}

// UnpackFull decodes all sprites from jag[name] and writes them as
// <dir>/<outputName>.png — unless a file with the same pixels is already
// there — plus, for a sheet of several sprites, the one-line tiling sidecar
// <dir>/meta/<outputName>.opt. No-op when zero sprites found.
// TS Pix.ts:33-76 @1d25566c.
//
// outputName overrides the output file stem (PNG + .opt) while name still
// selects the jag entry.  When outputName is "", name is used for output too.
// This mirrors TS Pix.ts:49-51 — `if (typeof overrideName !== 'undefined') name = overrideName`.
//
// errorf is called when a spritesheet dimension mismatch is detected
// (TS Pix.ts:192 — printError("wrong spritesheet size! ...")).
// A nil errorf is treated as a no-op; the CLI passes its logger.
// Signature matches fmt.Printf to allow direct forwarding.
func UnpackFull(jag *jagfile.Jagfile, dir, name, outputName string, errorf func(format string, args ...any)) error {
	if errorf == nil {
		errorf = func(format string, args ...any) {}
	}
	// TS Pix.ts:49-51 — apply overrideName before writing.
	outName := outputName
	if outName == "" {
		outName = name
	}
	// TS Pix.ts:34-41 — collect all sprites up to 1000.
	all, err := unpackAll(jag, name)
	if err != nil {
		return err
	}

	// TS Pix.ts:44-46 — no sprites → return.
	if len(all) == 0 {
		return nil
	}

	// Build the PNG image. TS Pix.ts:48 calls unpackJagToPng which handles
	// both single and multi-sprite cases.
	//
	// TS Pix.ts:191-194: when sheetWidth*sheetHeight != count, unpackJagToPng
	// calls printError and returns null.  TS Pix.ts:52 then skips the PNG write
	// because `if (png)` is false, but the .opt write after it still runs.
	// We mirror that: on dimension failure we call Errorf (wired by the CLI),
	// set img=nil (skip PNG), and fall through to the .opt section.
	var img *image.NRGBA
	if len(all) == 1 {
		// TS Pix.ts:157-159 — single sprite: return all[0].packPng() directly.
		img = all[0].packPng()
	} else {
		// Multi-sprite sheet. TS Pix.ts:161-222.
		count := len(all)
		sheetWidth, sheetHeight, ok := layoutByPalette(jag, name, all)
		if !ok {
			sheetWidth, sheetHeight, ok = sheetDimensions(count)
		}
		if !ok {
			// TS Pix.ts:191-194 — dimension mismatch: log and return null (skip PNG).
			errorf("wrong spritesheet size! you may have to manually define its dimensions: %dx%d != %d", sheetWidth, sheetHeight, count)
			// img stays nil — PNG write is skipped below (TS Pix.ts:52 `if (png)`).
		} else {
			img = buildSheet(all, sheetWidth, sheetHeight)
		}
	}

	// TS Pix.ts:52-64 @1d25566c — write the PNG only when unpackJagToPng
	// returned non-null (on dimension failure img is nil), and only when
	// there is no file yet or the one on disk decodes to different pixels:
	//
	//	if (fs.existsSync(file)) {
	//	    const existing = await Jimp.read(fs.readFileSync(file));
	//	    write = existing.bitmap.width !== png.bitmap.width || existing.bitmap.height !== png.bitmap.height
	//	        || Buffer.compare(Buffer.from(existing.bitmap.data), Buffer.from(png.bitmap.data)) !== 0;
	//	}
	//
	// So unpacking over a tree that already holds the same image leaves its
	// file — bytes and mtime — alone. (Before 8139461a every run rewrote it.)
	if img != nil {
		// PORTING-EXCEPTION (rev244-b7-png-bytes, Jimp-vs-image/png encoder — parity is decoded-pixel-level). See docs/PORTING.md.
		if err := updatePNG(filepath.Join(dir, outName+".png"), img); err != nil {
			return err
		}
	}

	// TS Pix.ts:66-68 @1d25566c — ensure meta/ directory exists.
	metaDir := filepath.Join(dir, "meta")
	if err := os.MkdirAll(metaDir, 0755); err != nil {
		return fmt.Errorf("pix: mkdir meta: %w", err)
	}

	// TS Pix.ts:70-75 @1d25566c — the sidecar is the sheet's tiling and
	// nothing else:
	//
	//	const metadataPath = `${path}/meta/${name}.opt`;
	//	if (all.length > 1) {
	//	    fs.writeFileSync(metadataPath, `${all[0].width}x${all[0].height}\n`);
	//	} else if (fs.existsSync(metadataPath)) {
	//	    fs.unlinkSync(metadataPath);
	//	}
	//
	// It is exactly what the packer reads back (PixPack.ts:107-110: the first
	// line, split on "x"); crop bounds and pixel order are re-derived from the
	// image when it is packed. A single sprite has no sidecar at all, and one
	// left behind by an earlier run is removed: the packer would take it for a
	// tiling, and sprites/media.ts:25-37 orders the archive by which sprites
	// have one.
	//
	// Until 8139461a the sidecar also carried one "left,top,width,height" crop
	// line per sprite, and a cropped single sprite got a crop-only sidecar.
	optPath := filepath.Join(metaDir, outName+".opt")
	if len(all) > 1 {
		opt := fmt.Sprintf("%dx%d\n", all[0].Width, all[0].Height)
		if err := os.WriteFile(optPath, []byte(opt), 0644); err != nil {
			return fmt.Errorf("pix: write .opt: %w", err)
		}
	} else if err := os.Remove(optPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("pix: remove .opt: %w", err)
	}

	return nil
}

// UnpackRegions puts the sprites of an image that was cut up by
// pixpack.ConvertRegions back into it and writes <dir>/<name>.png. What no
// region covers is magenta.
func UnpackRegions(jag *jagfile.Jagfile, dir, name string, regions []pixpack.Region) error {
	var size image.Point
	for _, r := range regions {
		size.X, size.Y = max(size.X, r.X+r.W), max(size.Y, r.Y+r.H)
	}
	img := image.NewNRGBA(image.Rectangle{Max: size})
	draw.Draw(img, img.Bounds(), image.NewUniform(background), image.Point{}, draw.Src)
	for _, r := range regions {
		s, err := UnpackJag(jag, r.Name, 0)
		if err != nil {
			return err
		}
		if s == nil {
			return fmt.Errorf("pix: %s has no sprite %s", name, r.Name)
		}
		draw.Draw(img, image.Rect(r.X, r.Y, r.X+r.W, r.Y+r.H), s.packPng(), image.Point{}, draw.Src)
	}
	return updatePNG(filepath.Join(dir, name+".png"), img)
}

// updatePNG writes img to path unless the image there is the same.
func updatePNG(path string, img *image.NRGBA) error {
	write, err := pngDiffers(path, img)
	if err != nil {
		return fmt.Errorf("pix: read existing PNG: %w", err)
	}
	if !write {
		return nil
	}
	if err := writePNG(path, img); err != nil {
		return fmt.Errorf("pix: write PNG: %w", err)
	}
	return nil
}

// pngDiffers reports whether img must be written to path: true when there is
// no file there, or when the file's size or decoded pixels differ from img.
// A file that exists but cannot be decoded is an error, as Jimp.read's throw
// is in TS.
//
// Pixels are compared as 8-bit non-premultiplied RGBA, the form Jimp's bitmap
// holds them in.
func pngDiffers(path string, img *image.NRGBA) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	existing, err := png.Decode(f)
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	eb, ib := existing.Bounds(), img.Bounds()
	if eb.Dx() != ib.Dx() || eb.Dy() != ib.Dy() {
		return true, nil
	}
	for y := range ib.Dy() {
		for x := range ib.Dx() {
			got := color.NRGBAModel.Convert(existing.At(eb.Min.X+x, eb.Min.Y+y)).(color.NRGBA)
			if got != img.NRGBAAt(ib.Min.X+x, ib.Min.Y+y) {
				return true, nil
			}
		}
	}
	return false, nil
}

// writePNG encodes img as a PNG file at path, creating parent dirs as needed.
func writePNG(path string, img image.Image) (retErr error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && retErr == nil {
			retErr = cerr
		}
	}()
	return png.Encode(f, img)
}
