package sprite

import (
	"bytes"
	"image"
	_ "image/png"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/unpack/unpacktest"
)

// TestSpriteParity compares the pictures the three sprite families unpack
// with the ones upstream's own tools wrote (unpack-ref/, captured at Engine-TS
// 2e3bcf43; upstream has deleted those tools since). It needs
// GOSCAPE_REF254_UNPACK_DIR, the engine directory of the checkout with the
// capture.
//
// Every picture has to be the same. Two things are written the way the packer
// and the content tree have them since 6a3536c5 and 8753909ab, which the tools
// are older than:
//
//   - a meta/<name>.opt holds the one line "<w>x<h>" and belongs to a sheet
//     only; the tools added a line for each sprite's crop, and wrote one for a
//     single cropped sprite;
//   - the frame around the game is one image, sprites/back.png; the tools
//     wrote its pieces, which are still written beside it.
//
// What a sidecar has to say is checked against the content tree itself by
// TestSpriteUnpackRoundTrip_Ref254.
func TestSpriteParity(t *testing.T) {
	for _, tc := range []struct {
		family string
		unpack func(Options) error
		dirs   []string
	}{
		{"sprite-media", Media, []string{"sprites"}},
		{"sprite-textures", Textures, []string{"textures"}},
		{"sprite-title", Title, []string{"fonts", "title", "binary"}},
	} {
		t.Run(tc.family, func(t *testing.T) {
			post := filepath.Join(unpacktest.RefDir(t), "unpack-ref", tc.family+".post")
			scratch := unpacktest.Scratch(t, unpacktest.ContentDir(t))
			if err := tc.unpack(Options{CacheDir: unpacktest.CacheDir(t), SrcDir: scratch}); err != nil {
				t.Fatal(err)
			}
			for _, dir := range tc.dirs {
				compareTree(t, filepath.Join(post, dir), filepath.Join(scratch, dir))
			}
		})
	}
}

// sheetLine is the first line of a sheet's sidecar, as opposed to the crop of
// a single sprite.
var sheetLine = regexp.MustCompile(`^\d+x\d+\n`)

func compareTree(t *testing.T, want, got string) {
	t.Helper()
	names := map[string]bool{}
	for _, root := range []string{want, got} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				rel, _ := filepath.Rel(root, path)
				names[rel] = true
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(names) == 0 {
		t.Fatalf("%s is empty", want)
	}

	for name := range names {
		wantFile, gotFile := filepath.Join(want, name), filepath.Join(got, name)
		wantData, wantErr := os.ReadFile(wantFile)
		gotData, gotErr := os.ReadFile(gotFile)
		switch {
		case name == "back.png":
			if gotErr != nil {
				t.Errorf("%s: %v", name, gotErr)
			}
		case strings.HasSuffix(name, ".opt") && wantErr == nil:
			if line := sheetLine.Find(wantData); line == nil {
				if gotErr == nil {
					t.Errorf("%s: written for a single sprite: %q", name, gotData)
				}
			} else if !bytes.Equal(line, gotData) {
				t.Errorf("%s: %q, want %q", name, gotData, line)
			}
		case wantErr != nil || gotErr != nil:
			t.Errorf("%s: upstream's: %v, ours: %v", name, wantErr, gotErr)
		case bytes.Equal(wantData, gotData):
		case !strings.HasSuffix(name, ".png"):
			t.Errorf("%s: bytes differ", name)
		default:
			comparePixels(t, name, decode(t, wantData), decode(t, gotData))
		}
	}
}

func decode(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func comparePixels(t *testing.T, name string, want, got image.Image) {
	t.Helper()
	if want.Bounds() != got.Bounds() {
		t.Errorf("%s: %v, want %v", name, got.Bounds(), want.Bounds())
		return
	}
	for y := want.Bounds().Min.Y; y < want.Bounds().Max.Y; y++ {
		for x := want.Bounds().Min.X; x < want.Bounds().Max.X; x++ {
			wr, wg, wb, wa := want.At(x, y).RGBA()
			gr, gg, gb, ga := got.At(x, y).RGBA()
			if wr != gr || wg != gg || wb != gb || wa != ga {
				t.Errorf("%s: pixel %d,%d differs", name, x, y)
				return
			}
		}
	}
}
