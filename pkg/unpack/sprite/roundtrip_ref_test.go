package sprite

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/pack"
	packsprites "github.com/zsrv/goscape/pkg/pack/sprites"
	"github.com/zsrv/goscape/pkg/unpack/unpacktest"
)

// TestSpriteUnpackRoundTrip_Ref245 is the gate behind the one-line .opt
// sidecar (TS Pix.ts:70-75 @1d25566c) that needs no TS unpack run, which
// upstream can no longer provide: tools/unpack/sprite was deleted at 8139461a.
// It unpacks the title, media and textures archives of the pinned reference
// cache into an EMPTY tree and checks the two things that make the output
// correct:
//
//  1. Sidecars. The .opt files written are exactly the ones the pinned
//     Content tree ships under fonts/, sprites/, title/ and textures/ — the
//     same set of names, each with the same first line, the only one the packer
//     reads (the fonts' still have a line for each glyph after it).
//  2. Round trip. Packing the unpacked tree with the pack pipeline
//     (PixPack's reader of those sidecars) reproduces the three archives byte
//     for byte, and under build.verify, which has a checksum for each.
//
// Requires GOSCAPE_REF245_DIR (the engine directory of a Server245.2-ref
// checkout); nothing is written there.
func TestSpriteUnpackRoundTrip_Ref245(t *testing.T) {
	engineDir := unpacktest.EngineDir(t)
	contentDir := filepath.Join(engineDir, "..", "content")
	refPack := filepath.Join(engineDir, "data", "pack")

	// A private copy of the reference cache: the unpack opens it read-only,
	// but the reference tree is never opened from a test.
	cacheDir := t.TempDir()
	cacheFiles, _ := filepath.Glob(filepath.Join(refPack, "main_file_cache.*"))
	if len(cacheFiles) == 0 {
		t.Fatalf("no main_file_cache.* under %s", refPack)
	}
	for _, f := range cacheFiles {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cacheDir, filepath.Base(f)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	src := t.TempDir()
	opts := Options{CacheDir: cacheDir, SrcDir: src, Errorf: t.Errorf}
	for name, unpack := range map[string]func(Options) error{"Title": Title, "Media": Media, "Textures": Textures} {
		if err := unpack(opts); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	// ── 1. sidecars ─────────────────────────────────────────────────────────
	listOpts := func(root string) map[string][]byte {
		out := map[string][]byte{}
		for _, dir := range []string{"fonts", "sprites", "title", "textures"} {
			files, _ := filepath.Glob(filepath.Join(root, dir, "meta", "*.opt"))
			for _, f := range files {
				data, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				out[dir+"/meta/"+filepath.Base(f)] = data
			}
		}
		return out
	}
	shipped, got := listOpts(contentDir), listOpts(src)
	if len(shipped) == 0 {
		t.Fatalf("the reference content ships no .opt sidecars under %s", contentDir)
	}
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for n := range shipped {
			if !yield(n) {
				return
			}
		}
		for n := range got {
			if _, dup := shipped[n]; !dup && !yield(n) {
				return
			}
		}
	}) {
		s, inShipped := shipped[name]
		g, inGot := got[name]
		switch {
		case !inGot:
			t.Errorf("%s: shipped (%q) but not written by the unpack", name, s)
		case !inShipped:
			t.Errorf("%s: written by the unpack (%q) but not shipped", name, g)
		case !bytes.Equal(sheetLine.Find(s), g):
			t.Errorf("%s: unpack wrote %q, the content tree ships %q", name, g, s)
		}
	}
	t.Logf("sidecars: %d written, %d shipped", len(got), len(shipped))

	// ── 2. round trip ───────────────────────────────────────────────────────
	// The unpack names textures by id (the empty tree has no texture.pack),
	// so the index that packs them back is the identity.
	var texturePack strings.Builder
	for id := range 50 {
		fmt.Fprintf(&texturePack, "%d=%d\n", id, id)
	}
	if err := os.MkdirAll(filepath.Join(src, "pack"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "pack", "texture.pack"), []byte(texturePack.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	pack.ClearFsCache()
	out := t.TempDir()
	reg := pack.NewPackRegistry(src, pack.DefaultVerify())
	if err := packsprites.PackTitle(src, out, nil, pack.DefaultVerify()); err != nil {
		t.Fatalf("PackTitle: %v", err)
	}
	if err := packsprites.PackMedia(src, out, nil, pack.DefaultVerify()); err != nil {
		t.Fatalf("PackMedia: %v", err)
	}
	if err := packsprites.PackTexture(reg, src, out, nil); err != nil {
		t.Fatalf("PackTexture: %v", err)
	}

	cache, err := filestream.New(cacheDir, false, true)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	for _, a := range []struct {
		name string
		file int
	}{{"title", 1}, {"media", 4}, {"textures", 6}} {
		want := cache.Read(0, a.file, false)
		gotBytes, err := os.ReadFile(filepath.Join(out, "client", a.name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotBytes, want) {
			t.Errorf("%s: repacked archive (%d bytes) differs from the reference archive (0,%d) (%d bytes)",
				a.name, len(gotBytes), a.file, len(want))
		}
	}
}
