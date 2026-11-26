package sprites

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/pack"
)

// writePNG creates a w*h PNG full of color c at path.
func writePNG(t *testing.T, path string, w, h int, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

func TestPackTitle_AllArtifactsPresent(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	for _, p := range []string{"title", "fonts", "binary"} {
		if err := os.MkdirAll(filepath.Join(src, p), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
	}
	for _, name := range []string{"logo", "runes", "titlebox", "titlebutton"} {
		writePNG(t, filepath.Join(src, "title", name+".png"), 2, 2, color.RGBA{1, 2, 3, 255})
	}
	for _, name := range []string{"b12_full", "p11_full", "p12_full", "q8_full"} {
		writePNG(t, filepath.Join(src, "fonts", name+".png"), 2, 2, color.RGBA{4, 5, 6, 255})
	}
	if err := os.WriteFile(filepath.Join(src, "binary", "title.jpg"), []byte("jpg-bytes"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	out := filepath.Join(tmp, "out")
	if err := PackTitle(src, out, nil, pack.NoVerify()); err != nil {
		t.Fatalf("PackTitle: %v", err)
	}
	jag, err := jagfile.LoadJagfile(filepath.Join(out, "client", "title"))
	if err != nil {
		t.Fatalf("LoadJagfile: %v", err)
	}
	for _, name := range []string{
		"title.dat", "index.dat",
		"logo.dat", "runes.dat", "titlebox.dat", "titlebutton.dat",
		"b12_full.dat", "p11_full.dat", "p12_full.dat", "q8_full.dat",
	} {
		if _, err := jag.Read(name); err != nil {
			t.Errorf("Read %q: %v", name, err)
		}
	}
}

func TestPackTitle_WritesToCache(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	for _, p := range []string{"title", "fonts", "binary"} {
		_ = os.MkdirAll(filepath.Join(src, p), 0o755)
	}
	for _, name := range []string{"logo", "runes", "titlebox", "titlebutton"} {
		writePNG(t, filepath.Join(src, "title", name+".png"), 2, 2, color.RGBA{1, 2, 3, 255})
	}
	for _, name := range []string{"b12_full", "p11_full", "p12_full", "q8_full"} {
		writePNG(t, filepath.Join(src, "fonts", name+".png"), 2, 2, color.RGBA{4, 5, 6, 255})
	}
	_ = os.WriteFile(filepath.Join(src, "binary", "title.jpg"), []byte("jpg-bytes"), 0o644)

	out := filepath.Join(tmp, "out")
	cacheDir := t.TempDir()
	fs, err := filestream.New(cacheDir, true, false)
	if err != nil {
		t.Fatalf("filestream.New: %v", err)
	}
	defer fs.Close()

	if err := PackTitle(src, out, fs, pack.NoVerify()); err != nil {
		t.Fatalf("PackTitle: %v", err)
	}
	if !fs.Has(0, 1) {
		t.Fatal("cache(0,1) has no entry after PackTitle")
	}
}

func TestPackMedia_SortsSpritesheetsLast(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	spritesDir := filepath.Join(src, "sprites")
	metaDir := filepath.Join(spritesDir, "meta")
	_ = os.MkdirAll(metaDir, 0o755)

	writePNG(t, filepath.Join(spritesDir, "plain.png"), 2, 2, color.RGBA{1, 2, 3, 255})
	writePNG(t, filepath.Join(spritesDir, "sheet.png"), 2, 2, color.RGBA{4, 5, 6, 255})
	// Tiling .opt — since Engine-TS 8139461a the sidecar holds only a
	// "<tileX>x<tileY>" line. 1x1 tiles over a 2x2 image make "sheet" a real
	// spritesheet for the sort-last comparator.
	_ = os.WriteFile(filepath.Join(metaDir, "sheet.opt"), []byte("1x1\n"), 0o644)

	out := filepath.Join(tmp, "out")
	if err := PackMedia(src, out, nil); err != nil {
		t.Fatalf("PackMedia: %v", err)
	}
	jag, err := jagfile.LoadJagfile(filepath.Join(out, "client", "media"))
	if err != nil {
		t.Fatalf("LoadJagfile: %v", err)
	}
	if _, err := jag.Read("plain.dat"); err != nil {
		t.Errorf("Read plain.dat: %v", err)
	}
	if _, err := jag.Read("sheet.dat"); err != nil {
		t.Errorf("Read sheet.dat: %v", err)
	}
}

func TestPackMedia_WritesToCache(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	spritesDir := filepath.Join(src, "sprites")
	_ = os.MkdirAll(spritesDir, 0o755)
	writePNG(t, filepath.Join(spritesDir, "icon.png"), 2, 2, color.RGBA{1, 2, 3, 255})

	out := filepath.Join(tmp, "out")
	cacheDir := t.TempDir()
	fs, err := filestream.New(cacheDir, true, false)
	if err != nil {
		t.Fatalf("filestream.New: %v", err)
	}
	defer fs.Close()

	if err := PackMedia(src, out, fs); err != nil {
		t.Fatalf("PackMedia: %v", err)
	}
	if !fs.Has(0, 4) {
		t.Fatal("cache(0,4) has no entry after PackMedia")
	}
}

func TestPackTexture_FixedLoop(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	texDir := filepath.Join(src, "textures")
	packDir := filepath.Join(src, "pack")
	_ = os.MkdirAll(texDir, 0o755)
	_ = os.MkdirAll(packDir, 0o755)
	_ = os.WriteFile(filepath.Join(packDir, "texture.pack"), []byte("0=t0\n"), 0o644)
	writePNG(t, filepath.Join(texDir, "t0.png"), 2, 2, color.RGBA{1, 2, 3, 255})

	reg := &pack.Registry{SrcDir: src, Verify: pack.NoVerify()}
	if _, err := reg.EnsureTexture(); err != nil {
		t.Fatalf("EnsureTexture: %v", err)
	}

	out := filepath.Join(tmp, "out")
	if err := PackTexture(reg, src, out, nil); err != nil {
		t.Fatalf("PackTexture: %v", err)
	}
	jag, err := jagfile.LoadJagfile(filepath.Join(out, "client", "textures"))
	if err != nil {
		t.Fatalf("LoadJagfile: %v", err)
	}
	if _, err := jag.Read("0.dat"); err != nil {
		t.Errorf("Read 0.dat: %v", err)
	}
	if _, err := jag.Read("index.dat"); err != nil {
		t.Errorf("Read index.dat: %v", err)
	}
}

func TestPackTexture_WritesToCache(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	texDir := filepath.Join(src, "textures")
	packDir := filepath.Join(src, "pack")
	_ = os.MkdirAll(texDir, 0o755)
	_ = os.MkdirAll(packDir, 0o755)
	_ = os.WriteFile(filepath.Join(packDir, "texture.pack"), []byte("0=t0\n"), 0o644)
	writePNG(t, filepath.Join(texDir, "t0.png"), 2, 2, color.RGBA{1, 2, 3, 255})

	reg := &pack.Registry{SrcDir: src, Verify: pack.NoVerify()}
	if _, err := reg.EnsureTexture(); err != nil {
		t.Fatalf("EnsureTexture: %v", err)
	}

	out := filepath.Join(tmp, "out")
	cacheDir := t.TempDir()
	fs, err := filestream.New(cacheDir, true, false)
	if err != nil {
		t.Fatalf("filestream.New: %v", err)
	}
	defer fs.Close()

	if err := PackTexture(reg, src, out, fs); err != nil {
		t.Fatalf("PackTexture: %v", err)
	}
	if !fs.Has(0, 6) {
		t.Fatal("cache(0,6) has no entry after PackTexture")
	}
}

// TestPackTitle_VerifyRejectsForeignArchive pins TS sprite/title.ts:47-52
// @1d25566c:
//
//	const packed = fs.readFileSync('data/pack/client/title');
//	if (Environment.build.verify && !Packet.checkcrc(packed, 0, packed.length, 410306098)) {
//	    throw new Error('title checksum mismatch!...');
//	}
//	cache.write(0, 1, packed);
//
// goscape used to log the mismatch and write the archive anyway.
func TestPackTitle_VerifyRejectsForeignArchive(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	for _, p := range []string{"title", "fonts", "binary"} {
		_ = os.MkdirAll(filepath.Join(src, p), 0o755)
	}
	for _, name := range []string{"logo", "runes", "titlebox", "titlebutton"} {
		writePNG(t, filepath.Join(src, "title", name+".png"), 2, 2, color.RGBA{1, 2, 3, 255})
	}
	for _, name := range []string{"b12_full", "p11_full", "p12_full", "q8_full"} {
		writePNG(t, filepath.Join(src, "fonts", name+".png"), 2, 2, color.RGBA{4, 5, 6, 255})
	}
	_ = os.WriteFile(filepath.Join(src, "binary", "title.jpg"), []byte("jpg-bytes"), 0o644)

	out := filepath.Join(tmp, "out")
	fs, err := filestream.New(t.TempDir(), true, false)
	if err != nil {
		t.Fatalf("filestream.New: %v", err)
	}
	defer fs.Close()

	for _, cache := range []*filestream.FileStream{fs, nil} {
		err = PackTitle(src, out, cache, pack.DefaultVerify())
		if !errors.Is(err, pack.ErrVerify) || !strings.Contains(err.Error(), "title checksum mismatch!") {
			t.Fatalf("PackTitle(build.verify on) = %v, want the TS checksum error as a pack.ErrVerify", err)
		}
	}
	if fs.Has(0, 1) {
		t.Error("cache(0,1) was written although verification failed")
	}
	if err := PackTitle(src, out, fs, pack.Verify{SkipBuild: true}); err != nil {
		t.Fatalf("PackTitle(build.verify off) = %v, want nil", err)
	}
	if !fs.Has(0, 1) {
		t.Error("cache(0,1) missing after an unverified pack")
	}
}

// TestPackTexture_VerifyRejectsForeignArchive pins TS sprite/textures.ts:38-43
// @1d25566c, the same gate over client/textures (magic 915347346) ahead of
// cache.write(0, 6, packed). The Registry's Verify decides; its zero value is
// the TS default.
func TestPackTexture_VerifyRejectsForeignArchive(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	_ = os.MkdirAll(filepath.Join(src, "textures"), 0o755)
	_ = os.MkdirAll(filepath.Join(src, "pack"), 0o755)
	_ = os.WriteFile(filepath.Join(src, "pack", "texture.pack"), []byte("0=t0\n"), 0o644)
	writePNG(t, filepath.Join(src, "textures", "t0.png"), 2, 2, color.RGBA{1, 2, 3, 255})

	out := filepath.Join(tmp, "out")
	fs, err := filestream.New(t.TempDir(), true, false)
	if err != nil {
		t.Fatalf("filestream.New: %v", err)
	}
	defer fs.Close()

	for _, cache := range []*filestream.FileStream{fs, nil} {
		err = PackTexture(&pack.Registry{SrcDir: src}, src, out, cache)
		if !errors.Is(err, pack.ErrVerify) || !strings.Contains(err.Error(), "textures checksum mismatch!") {
			t.Fatalf("PackTexture(build.verify on) = %v, want the TS checksum error as a pack.ErrVerify", err)
		}
	}
	if fs.Has(0, 6) {
		t.Error("cache(0,6) was written although verification failed")
	}
	reg := &pack.Registry{SrcDir: src, Verify: pack.Verify{SkipBuild: true}}
	if err := PackTexture(reg, src, out, fs); err != nil {
		t.Fatalf("PackTexture(build.verify off) = %v, want nil", err)
	}
	if !fs.Has(0, 6) {
		t.Error("cache(0,6) missing after an unverified pack")
	}
}
