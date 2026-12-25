package sprites

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"slices"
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

// TestPackMedia_Members: the archive has the twelve pieces of the frame, the
// sprites in the order of the original, the ones it does not know after them,
// and the index last. TS packMedia (Images.ts @fba2f4a3).
func TestPackMedia_Members(t *testing.T) {
	src := t.TempDir()
	spritesDir := filepath.Join(src, "sprites")
	if err := os.MkdirAll(filepath.Join(spritesDir, "meta"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"aaa_new", "backtop1", "compass", "mapback", "mapedge", "zzz_new"} {
		writePNG(t, filepath.Join(spritesDir, name+".png"), 2, 2, color.RGBA{uint8(i), 2, 3, 255})
	}
	writeFrame(t, filepath.Join(spritesDir, "back.png"))
	// 1x1 tiles over a 2x2 image: four sprites. It does not move the sheet.
	if err := os.WriteFile(filepath.Join(spritesDir, "meta", "compass.opt"), []byte("1x1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := t.TempDir()
	if err := PackMedia(src, out, nil, pack.NoVerify()); err != nil {
		t.Fatalf("PackMedia: %v", err)
	}
	jag, err := jagfile.LoadJagfile(filepath.Join(out, "client", "media"))
	if err != nil {
		t.Fatalf("LoadJagfile: %v", err)
	}
	want := strings.Fields(`
		backbase1.dat backbase2.dat backhmid1.dat backhmid2.dat backleft1.dat backleft2.dat
		backright1.dat backright2.dat backtop1.dat backvmid1.dat backvmid2.dat backvmid3.dat
		mapback.dat compass.dat mapedge.dat`)
	want = append(want, "", "", "index.dat") // the client knows no name for the new ones
	if !slices.Equal(jag.FileName, want) {
		t.Errorf("members %q, want %q", jag.FileName, want)
	}
	for _, name := range []string{"aaa_new.dat", "zzz_new.dat"} {
		if _, err := jag.Read(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	// The pieces share the palette of the whole frame, so each has the colour
	// that only the corner of another one has.
	index, err := jag.Read("index.dat")
	if err != nil {
		t.Fatal(err)
	}
	for _, piece := range BackPieces {
		dat, err := jag.Read(piece.Name + ".dat")
		if err != nil {
			t.Fatal(err)
		}
		index.Pos = int(dat.G2())
		if w, h := int(index.G2()), int(index.G2()); w != piece.W || h != piece.H {
			t.Errorf("%s is %dx%d, want %dx%d", piece.Name, w, h, piece.W, piece.H)
		}
		if n := index.G1(); n != 3 {
			t.Errorf("%s has %d colours, want 3", piece.Name, n)
		}
	}
}

// TestPackMedia_Verify: under build.verify the archive has to be the original.
func TestPackMedia_Verify(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "sprites"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFrame(t, filepath.Join(src, "sprites", "back.png"))
	err := PackMedia(src, out, nil, pack.DefaultVerify())
	if !errors.Is(err, pack.ErrVerify) || !strings.Contains(err.Error(), "media checksum mismatch!") {
		t.Errorf("PackMedia = %v, want a checksum mismatch", err)
	}
}

// writeFrame writes a frame of one colour with a pixel of another in a corner.
func writeFrame(t *testing.T, path string) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 765, 503))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.NRGBA{1, 2, 3, 255}), image.Point{}, draw.Src)
	img.SetNRGBA(764, 502, color.NRGBA{9, 9, 9, 255})
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestPackMedia_WritesToCache(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	spritesDir := filepath.Join(src, "sprites")
	_ = os.MkdirAll(spritesDir, 0o755)
	writePNG(t, filepath.Join(spritesDir, "icon.png"), 2, 2, color.RGBA{1, 2, 3, 255})
	writeFrame(t, filepath.Join(spritesDir, "back.png"))

	out := filepath.Join(tmp, "out")
	cacheDir := t.TempDir()
	fs, err := filestream.New(cacheDir, true, false)
	if err != nil {
		t.Fatalf("filestream.New: %v", err)
	}
	defer fs.Close()

	if err := PackMedia(src, out, fs, pack.NoVerify()); err != nil {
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
//	if (Environment.build.verify && !Packet.checkcrc(packed, 0, packed.length, -564448443)) {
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
