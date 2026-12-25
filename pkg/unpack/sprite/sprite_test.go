package sprite

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/pack/sprites"
)

// ---- fixture helpers --------------------------------------------------------

// buildSingleSprite builds a jagfile containing one 2×2 sprite at key <name>.
func buildSingleSprite(t *testing.T, name string) *jagfile.Jagfile {
	t.Helper()
	palette := []int32{0, 0xFF0000}
	pixels := []uint8{1, 1, 1, 1}
	return buildJagWithSprite(t, name, 2, 2, pixels, palette)
}

// buildJagWithSprite builds a jag with one sprite under name.
func buildJagWithSprite(t *testing.T, name string, w, h int, pixels []uint8, palette []int32) *jagfile.Jagfile {
	t.Helper()

	idxBuf := packet.Alloc(256)
	idxBuf.P2(uint16(w))
	idxBuf.P2(uint16(h))
	idxBuf.P1(uint8(len(palette)))
	for i := 1; i < len(palette); i++ {
		idxBuf.P3(uint32(palette[i]))
	}
	idxBuf.P1(0)         // cropLeft
	idxBuf.P1(0)         // cropTop
	idxBuf.P2(uint16(w)) // cropRight
	idxBuf.P2(uint16(h)) // cropBottom
	idxBuf.P1(0)         // pixelOrder = row-major

	datBuf := packet.Alloc(256)
	datBuf.P2(0) // pointer into index.dat = 0
	datBuf.PData(pixels)

	jag := jagfile.NewEmptyJagfile(true)
	jag.Write("index.dat", idxBuf)
	jag.Write(name+".dat", datBuf)

	jagPath := filepath.Join(t.TempDir(), "test.jag")
	require.NoError(t, jag.Save(jagPath))
	loaded, err := jagfile.LoadJagfile(jagPath)
	require.NoError(t, err)
	return loaded
}

// buildMedia is a media archive: a sprite and the parts of the frame around the
// game, which every media archive has, each of its own size and colour.
func buildMedia(t *testing.T, name string) *jagfile.Jagfile {
	t.Helper()
	jag := jagfile.NewEmptyJagfile(true)
	index := packet.Alloc(4096)
	write := func(name string, w, h int, rgb uint32) {
		dat := packet.Alloc(2 + w*h)
		dat.P2(uint16(index.Length()))
		dat.PData(bytes.Repeat([]byte{1}, w*h))
		index.P2(uint16(w))
		index.P2(uint16(h))
		index.P1(2) // the background and one colour
		index.P3(rgb)
		index.P2(0) // crop left, top
		index.P2(uint16(w))
		index.P2(uint16(h))
		index.P1(0) // row by row
		jag.Write(name+".dat", dat)
	}
	for i, r := range sprites.BackPieces {
		write(r.Name, r.W, r.H, uint32(i+1))
	}
	write(name, 2, 2, 0xff0000)
	jag.Write("index.dat", index)

	path := filepath.Join(t.TempDir(), "media.jag")
	require.NoError(t, jag.Save(path))
	loaded, err := jagfile.LoadJagfile(path)
	require.NoError(t, err)
	return loaded
}

// writeCacheJag serialises jag to a filestream cache at (archive, file).
func writeCacheJag(t *testing.T, jag *jagfile.Jagfile, archive, file int) string {
	t.Helper()
	jagPath := filepath.Join(t.TempDir(), "entry.jag")
	require.NoError(t, jag.Save(jagPath))
	data, err := os.ReadFile(jagPath)
	require.NoError(t, err)
	return writeCacheRaw(t, data, archive, file)
}

// writeCacheRaw writes rawData to a new filestream cache at (archive, file).
func writeCacheRaw(t *testing.T, rawData []byte, archive, file int) string {
	t.Helper()
	cacheDir := t.TempDir()
	fs, err := filestream.New(cacheDir, true, false)
	require.NoError(t, err)
	defer fs.Close()
	ok := fs.Write(archive, file, rawData, 0)
	require.True(t, ok, "filestream.Write must succeed")
	return cacheDir
}

// ---- stripExt ---------------------------------------------------------------

func TestStripExt(t *testing.T) {
	assert.Equal(t, "chatback", stripExt("chatback.dat"))
	assert.Equal(t, "index", stripExt("index.dat"))
	assert.Equal(t, "foo", stripExt("foo"))
	assert.Equal(t, "b12", stripExt("b12.dat"))
}

// ---- Media ------------------------------------------------------------------

// TestMedia_MkdirSprites verifies that Media creates the sprites/ directory.
func TestMedia_MkdirSprites(t *testing.T) {
	jag := buildMedia(t, "chatback")
	cacheDir := writeCacheJag(t, jag, 0, 4)
	srcDir := t.TempDir()

	require.NoError(t, Media(Options{CacheDir: cacheDir, SrcDir: srcDir}))

	info, err := os.Stat(filepath.Join(srcDir, "sprites"))
	require.NoError(t, err, "sprites/ must exist")
	assert.True(t, info.IsDir())
}

// TestMedia_WritesPNG verifies that Media writes a PNG for a named sprite.
func TestMedia_WritesPNG(t *testing.T) {
	jag := buildMedia(t, "chatback")
	cacheDir := writeCacheJag(t, jag, 0, 4)
	srcDir := t.TempDir()

	require.NoError(t, Media(Options{CacheDir: cacheDir, SrcDir: srcDir}))
	require.FileExists(t, filepath.Join(srcDir, "sprites", "chatback.png"))
}

// TestMedia_IndexDatDoesNotError verifies that the "index" entry in FileName
// (coming from the jag's index.dat) does not cause an error. UnpackFull
// silently returns 0 sprites for it.
func TestMedia_IndexDatDoesNotError(t *testing.T) {
	jag := buildMedia(t, "test_sprite")
	cacheDir := writeCacheJag(t, jag, 0, 4)
	srcDir := t.TempDir()

	// No error even though FileName slice includes "index.dat" → "index".
	require.NoError(t, Media(Options{CacheDir: cacheDir, SrcDir: srcDir}))
}

// TestMedia_Frame: the parts of the frame around the game are put together to one
// image, and the images of the parts an older content tree has go.
//
// TS source: media.ts:18-47 @d27dc320.
func TestMedia_Frame(t *testing.T) {
	cacheDir := writeCacheJag(t, buildMedia(t, "chatback"), 0, 4)
	srcDir := t.TempDir()
	dir := filepath.Join(srcDir, "sprites")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "backtop1.png"), []byte("old"), 0o644))

	require.NoError(t, Media(Options{CacheDir: cacheDir, SrcDir: srcDir}))

	f, err := os.Open(filepath.Join(dir, "back.png"))
	require.NoError(t, err)
	defer f.Close()
	img, err := png.Decode(f)
	require.NoError(t, err)
	assert.Equal(t, image.Rect(0, 0, 765, 503), img.Bounds())
	for i, r := range sprites.BackPieces {
		assert.Equal(t, color.NRGBA{B: uint8(i + 1), A: 0xff}, color.NRGBAModel.Convert(img.At(r.X+r.W-1, r.Y+r.H-1)), r.Name)
		assert.NoFileExists(t, filepath.Join(dir, r.Name+".png"))
	}
	assert.Equal(t, color.NRGBA{R: 0xff, B: 0xff, A: 0xff}, color.NRGBAModel.Convert(img.At(10, 10)), "what no part covers")
}

// TestMedia_FrameIncomplete: a cache without a part of the frame is refused.
func TestMedia_FrameIncomplete(t *testing.T) {
	cacheDir := writeCacheJag(t, buildSingleSprite(t, "chatback"), 0, 4)
	err := Media(Options{CacheDir: cacheDir, SrcDir: t.TempDir()})
	assert.ErrorContains(t, err, "backbase1")
}

// ---- Textures ---------------------------------------------------------------

// TestTextures_MkdirTextures verifies that Textures creates the textures/ dir.
func TestTextures_MkdirTextures(t *testing.T) {
	jag := buildSingleSprite(t, "0")
	cacheDir := writeCacheJag(t, jag, 0, 6)
	srcDir := t.TempDir()

	require.NoError(t, Textures(Options{CacheDir: cacheDir, SrcDir: srcDir}))

	info, err := os.Stat(filepath.Join(srcDir, "textures"))
	require.NoError(t, err, "textures/ must exist")
	assert.True(t, info.IsDir())
}

// TestTextures_UsesTexturePackName: a texture goes by its name in texture.pack,
// and one without a name there gets its id for one, in the file too.
//
// TS source: textures.ts:19-27 @d27dc320.
func TestTextures_UsesTexturePackName(t *testing.T) {
	jag := buildSingleSprite(t, "0")
	cacheDir := writeCacheJag(t, jag, 0, 6)

	srcDir := t.TempDir()
	names := filepath.Join(srcDir, "pack", "texture.pack")
	require.NoError(t, os.MkdirAll(filepath.Dir(names), 0o755))
	require.NoError(t, os.WriteFile(names, []byte("0=door\n"), 0o644))

	require.NoError(t, Textures(Options{CacheDir: cacheDir, SrcDir: srcDir}))
	require.FileExists(t, filepath.Join(srcDir, "textures", "door.png"))
	require.NoFileExists(t, filepath.Join(srcDir, "textures", "0.png"))

	got, err := os.ReadFile(names)
	require.NoError(t, err)
	lines := strings.Split(string(got), "\n")
	require.Len(t, lines, 51) // 50 textures and the end of the file
	assert.Equal(t, "0=door", lines[0])
	assert.Equal(t, "49=49", lines[49])
}

// TestTextures_FallbackToNumericID verifies that when texture.pack has no entry
// for an id, the numeric string is used as output stem.
func TestTextures_FallbackToNumericID(t *testing.T) {
	jag := buildSingleSprite(t, "5")
	cacheDir := writeCacheJag(t, jag, 0, 6)
	srcDir := t.TempDir()

	require.NoError(t, Textures(Options{CacheDir: cacheDir, SrcDir: srcDir}))
	require.FileExists(t, filepath.Join(srcDir, "textures", "5.png"),
		"output stem must fall back to numeric id when no pack entry")
}

// TestTextures_LoopsExactly50 verifies that Textures iterates ids 0..49 and
// does not panic on an empty jag (0 sprites for each id is valid).
func TestTextures_LoopsExactly50(t *testing.T) {
	jag := jagfile.NewEmptyJagfile(true)
	cacheDir := writeCacheJag(t, jag, 0, 6)
	srcDir := t.TempDir()

	require.NoError(t, Textures(Options{CacheDir: cacheDir, SrcDir: srcDir}))
	require.DirExists(t, filepath.Join(srcDir, "textures"))
}

// ---- Title ------------------------------------------------------------------

// TestTitle_MkdirSets verifies that Title creates binary/, fonts/, and title/.
func TestTitle_MkdirSets(t *testing.T) {
	cacheDir := buildTitleCache(t, []byte{0xFF, 0xD8}, "", "")
	srcDir := t.TempDir()

	require.NoError(t, Title(Options{CacheDir: cacheDir, SrcDir: srcDir}))

	require.DirExists(t, filepath.Join(srcDir, "binary"))
	require.DirExists(t, filepath.Join(srcDir, "fonts"))
	require.DirExists(t, filepath.Join(srcDir, "title"))
}

// TestTitle_WritesTitleJpg verifies title.dat bytes are written to binary/title.jpg.
func TestTitle_WritesTitleJpg(t *testing.T) {
	bgBytes := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}
	cacheDir := buildTitleCache(t, bgBytes, "", "")
	srcDir := t.TempDir()

	require.NoError(t, Title(Options{CacheDir: cacheDir, SrcDir: srcDir}))

	got, err := os.ReadFile(filepath.Join(srcDir, "binary", "title.jpg"))
	require.NoError(t, err)
	assert.Equal(t, bgBytes, got, "binary/title.jpg must contain exact title.dat bytes")
}

// TestTitle_WritesFont verifies that a font sprite is written into fonts/ under
// the rev-274 "_full" name.  TS tools/unpack/sprite/title.ts @dee467c8 reads the
// fonts from members ['b12_full', 'p11_full', 'p12_full', 'q8_full'] and writes
// fonts/<name>.png — i.e. the member lookup key IS the _full name.
func TestTitle_WritesFont(t *testing.T) {
	cacheDir := buildTitleCache(t, []byte{0xAB}, "b12_full", "")
	srcDir := t.TempDir()

	require.NoError(t, Title(Options{CacheDir: cacheDir, SrcDir: srcDir}))
	require.FileExists(t, filepath.Join(srcDir, "fonts", "b12_full.png"))
}

// TestTitle_AllFontsFull verifies that all four rev-274 fonts are read from the
// "_full" members and written to fonts/<name>.png.
func TestTitle_AllFontsFull(t *testing.T) {
	for _, name := range []string{"b12_full", "p11_full", "p12_full", "q8_full"} {
		cacheDir := buildTitleCache(t, []byte{0xAB}, name, "")
		srcDir := t.TempDir()

		require.NoError(t, Title(Options{CacheDir: cacheDir, SrcDir: srcDir}))
		require.FileExists(t, filepath.Join(srcDir, "fonts", name+".png"),
			"font %q must be unpacked to fonts/%s.png", name, name)
	}
}

// TestTitle_WritesTitleImage verifies that a title image is written into title/.
func TestTitle_WritesTitleImage(t *testing.T) {
	cacheDir := buildTitleCache(t, []byte{0xAB}, "", "logo")
	srcDir := t.TempDir()

	require.NoError(t, Title(Options{CacheDir: cacheDir, SrcDir: srcDir}))
	require.FileExists(t, filepath.Join(srcDir, "title", "logo.png"))
}

// ---- Title cache builder ----------------------------------------------------

// buildTitleCache creates a filestream cache holding a title jag at archive=0,
// file=1.  bgBytes is written as title.dat raw bytes.  If fontName or
// titleImageName is non-empty, a corresponding sprite is added to the jag.
func buildTitleCache(t *testing.T, bgBytes []byte, fontName, titleImageName string) string {
	t.Helper()

	palette := []int32{0, 0xFF0000}
	pixels := []uint8{1, 1, 1, 1}
	w, h := 2, 2

	// Build index.dat with one sprite group per sprite entry, placed consecutively.
	idxBuf := packet.Alloc(512)

	type spriteEntry struct {
		name   string
		idxPos int
	}
	var entries []spriteEntry

	addSprite := func(name string) {
		pos := len(idxBuf.Data)
		idxBuf.P2(uint16(w))
		idxBuf.P2(uint16(h))
		idxBuf.P1(uint8(len(palette)))
		for i := 1; i < len(palette); i++ {
			idxBuf.P3(uint32(palette[i]))
		}
		idxBuf.P1(0)
		idxBuf.P1(0)
		idxBuf.P2(uint16(w))
		idxBuf.P2(uint16(h))
		idxBuf.P1(0)
		entries = append(entries, spriteEntry{name: name, idxPos: pos})
	}

	if fontName != "" {
		addSprite(fontName)
	}
	if titleImageName != "" {
		addSprite(titleImageName)
	}

	jag := jagfile.NewEmptyJagfile(true)
	jag.Write("index.dat", idxBuf)

	bgBuf := packet.Alloc(len(bgBytes))
	bgBuf.PData(bgBytes)
	jag.Write("title.dat", bgBuf)

	for _, e := range entries {
		datBuf := packet.Alloc(256)
		datBuf.P2(uint16(e.idxPos))
		datBuf.PData(pixels)
		jag.Write(e.name+".dat", datBuf)
	}

	return writeCacheJag(t, jag, 0, 1)
}
