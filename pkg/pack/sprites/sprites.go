// Package sprites ports tools/pack/sprite/{title,media,textures}.ts.
//
// Each Pack* function is a thin wrapper over pkg/pixpack.ConvertImage
// that bundles per-image results into a Jagfile under
// <outDir>/client/<name>.
package sprites

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/pixpack"
)

// PackTitle ports tools/pack/sprite/title.ts (30 LOC).
//
// Reads 4 PNGs from <srcDir>/title, 4 fonts from <srcDir>/fonts, and
// raw title.jpg from <srcDir>/binary. Bundles into Jagfile at
// <outDir>/client/title.
//
// NAI-192-D-NO-SRC-NO-OP mirror: missing <srcDir>/title → no-op cleanly.
//
// cache is an optional *filestream.FileStream. When non-nil, the packed
// client/title jagfile bytes are written to cache.Write(0, 1, data, 0),
// mirroring TS title.ts:52: `cache.write(0, 1, fs.readFileSync('data/pack/client/title'))`.
//
// verify is the TS build.verify* settings: under `build.verify` the saved
// archive must match pack.TitleCRCMagic or the pack fails (title.ts:47-50
// @1d25566c).
func PackTitle(srcDir, outDir string, cache *filestream.FileStream, verify pack.Verify) error {
	if _, err := os.Stat(filepath.Join(srcDir, "title")); os.IsNotExist(err) {
		return nil
	}
	index := packet.Alloc(3)

	// Conversion order determines the layout of the shared index packet, so
	// it is part of the output bytes, not a free choice. Engine-TS 8139461a
	// reordered it to fonts-then-title-art (title.ts:24-31 @1d25566c).
	//
	// rev-274 (title.ts @ dee467c8) renamed the four font assets + their
	// .dat jagfile entries to *_full (both the convertImage source lookup
	// and the title.write entry name use e.name).
	type entry struct{ name, subdir string }
	all := []entry{
		{"p11_full", "fonts"}, {"p12_full", "fonts"}, {"b12_full", "fonts"}, {"q8_full", "fonts"},
		{"logo", "title"}, {"titlebox", "title"}, {"titlebutton", "title"}, {"runes", "title"},
	}
	results := make([]*packet.Packet, len(all))
	for i, e := range all {
		p, err := pixpack.ConvertImage(index, filepath.Join(srcDir, e.subdir), e.name)
		if err != nil {
			return err
		}
		results[i] = p
	}

	jag := jagfile.NewEmptyJagfile(false)
	jpg, err := os.ReadFile(filepath.Join(srcDir, "binary", "title.jpg"))
	if err != nil {
		return err
	}
	titleDat := packet.Alloc(len(jpg) + 8)
	titleDat.PData(jpg)

	// Jagfile member order is byte-visible. Engine-TS 8139461a writes
	// p11/p12/b12/q8, logo, title, titlebox, titlebutton, runes, index —
	// title.jpg is interleaved after logo and index.dat goes LAST
	// (title.ts:33-43 @1d25566c).
	for i, e := range all {
		jag.Write(e.name+".dat", results[i])
		if e.name == "logo" {
			jag.Write("title.dat", titleDat)
		}
	}
	jag.Write("index.dat", index)

	dest := filepath.Join(outDir, "client", "title")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if err := jag.Save(dest); err != nil {
		return err
	}

	// TS sprite/title.ts:47-52 @1d25566c — read the saved file back, gate the
	// FILE bytes (not the pre-save packet) and only then write the cache.
	// New at 8139461a; title had no gate before.
	data, err := os.ReadFile(dest)
	if err != nil {
		return fmt.Errorf("PackTitle: read client/title: %w", err)
	}
	if err := pack.VerifyChecksum(verify, "title", data, pack.TitleCRCMagic); err != nil {
		return err
	}
	if cache != nil {
		cache.Write(0, 1, data, 0)
	}
	return nil
}

// BackPieces are the parts of sprites/back.png, the frame around the game, that
// the client has as sprites of their own. TS BACK_PIECES (Images.ts @fba2f4a3).
var BackPieces = []pixpack.Region{
	{Name: "backbase1", X: 0, Y: 453, W: 496, H: 50},
	{Name: "backbase2", X: 496, Y: 466, W: 269, H: 37},
	{Name: "backhmid1", X: 516, Y: 160, W: 249, H: 45},
	{Name: "backhmid2", X: 0, Y: 338, W: 553, H: 19},
	{Name: "backleft1", X: 0, Y: 4, W: 4, H: 334},
	{Name: "backleft2", X: 0, Y: 357, W: 17, H: 96},
	{Name: "backright1", X: 722, Y: 4, W: 43, H: 156},
	{Name: "backright2", X: 743, Y: 205, W: 22, H: 261},
	{Name: "backtop1", X: 0, Y: 0, W: 765, H: 4},
	{Name: "backvmid1", X: 516, Y: 4, W: 34, H: 156},
	{Name: "backvmid2", X: 516, Y: 205, W: 37, H: 133},
	{Name: "backvmid3", X: 496, Y: 357, W: 57, H: 109},
}

// mediaOrder is the order of the sprites in the original archive, after the
// back pieces. TS MEDIA_ORDER (Images.ts @fba2f4a3).
var mediaOrder = strings.Fields(`
	mapback chatback invback
	magicon magicoff prayeron prayeroff prayerglow
	wornicons sideicons compass
	miscgraphics miscgraphics2 miscgraphics3
	staticons staticons2 combaticons combaticons2 combaticons3 combatboxes
	tradebacking headicons hitmarks cross mapdots sworddecor
	redstone1 redstone2 redstone3
	leftarrow rightarrow steelborder steelborder2 scrollbar
	mapscene mapfunction magicon2 magicoff2 gnomeball_buttons
	mapmarker mod_icons mapedge
`)

// PackMedia ports packMedia of tools/pack/sprite/Images.ts (@fba2f4a3).
//
// It converts <srcDir>/sprites/*.png and the pieces of back.png and bundles
// them into the jagfile <outDir>/client/media: the sprites of the original
// archive in its order, then any others, and index.dat last.
//
// Under `build.verify` the archive must be the original one
// (pack.MediaCRCMagic). cache is optional; when non-nil the archive goes to
// (0, 4) of it.
//
// A content tree without a sprites directory packs an archive without sprites
// (goscape only: TS fails on the missing back.png).
func PackMedia(srcDir, outDir string, cache *filestream.FileStream, verify pack.Verify) error {
	index := packet.Alloc(3)
	jag := jagfile.NewEmptyJagfile(false)

	spritesDir := filepath.Join(srcDir, "sprites")
	var names []string
	for _, file := range pack.ListFilesExt(spritesDir, ".png") {
		if name := strings.TrimSuffix(filepath.Base(file), ".png"); name != "back" {
			names = append(names, name)
		}
	}
	if pack.FileExists(spritesDir) {
		pieces, err := pixpack.ConvertRegions(index, spritesDir, "back", BackPieces)
		if err != nil {
			return err
		}
		for i, piece := range BackPieces {
			jag.Write(piece.Name+".dat", pieces[i])
			// A sprite with the name of a piece is not a sprite any more.
			names = slices.DeleteFunc(names, func(name string) bool { return name == piece.Name })
		}
	}
	rank := func(name string) int {
		if i := slices.Index(mediaOrder, name); i >= 0 {
			return i
		}
		return len(mediaOrder)
	}
	slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(rank(a), rank(b)) })
	for _, name := range names {
		p, err := pixpack.ConvertImage(index, spritesDir, name)
		if err != nil {
			return err
		}
		jag.Write(name+".dat", p)
	}
	jag.Write("index.dat", index)

	dest := filepath.Join(outDir, "client", "media")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if err := jag.Save(dest); err != nil {
		return err
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		return fmt.Errorf("PackMedia: read client/media: %w", err)
	}
	if err := pack.VerifyChecksum(verify, "media", data, pack.MediaCRCMagic); err != nil {
		return err
	}
	if cache != nil {
		cache.Write(0, 4, data, 0)
	}
	return nil
}

// PackTexture ports tools/pack/sprite/textures.ts (21 LOC).
//
// Iterates id ∈ [0, 50), converts <srcDir>/textures/<reg.Texture.GetByID(id)>.png,
// bundles into Jagfile at <outDir>/client/textures.
//
// NAI-213-D-PACKTEXTURE-MISSING-ID-SKIP: TS crashes on missing IDs
// (passes undefined to convertImage → reads "/.png"); goscape skips
// them gracefully. Tolerance-divergence; production datapack has all
// 50 IDs populated so the path is unreachable in practice.
//
// cache is an optional *filestream.FileStream. When non-nil, the packed
// client/textures jagfile bytes are written to cache.Write(0, 6, data, 0),
// mirroring TS textures.ts:43: `cache.write(0, 6, fs.readFileSync('data/pack/client/textures'))`.
//
// Under `build.verify` (reg.Verify) the saved archive must match
// pack.TextureCRCMagic or the pack fails (textures.ts:38-41 @1d25566c).
func PackTexture(reg *pack.Registry, srcDir, outDir string, cache *filestream.FileStream) error {
	texturePack, err := reg.EnsureTexture()
	if err != nil {
		return err
	}
	index := packet.Alloc(3)

	texturesDir := filepath.Join(srcDir, "textures")
	results := make([]*packet.Packet, 50)
	for id := range 50 {
		name := texturePack.GetByID(id)
		if name == "" {
			continue
		}
		p, err := pixpack.ConvertImage(index, texturesDir, name)
		if err != nil {
			return err
		}
		results[id] = p
	}

	// Engine-TS 8139461a moved index.dat to LAST (textures.ts:30-34
	// @1d25566c); jagfile member order is byte-visible.
	jag := jagfile.NewEmptyJagfile(false)
	for id, p := range results {
		if p == nil {
			continue
		}
		jag.Write(strconv.Itoa(id)+".dat", p)
	}
	jag.Write("index.dat", index)

	dest := filepath.Join(outDir, "client", "textures")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if err := jag.Save(dest); err != nil {
		return err
	}

	// TS sprite/textures.ts:38-43 @1d25566c — new gate at 8139461a, over the
	// saved file bytes, ahead of the cache write.
	data, err := os.ReadFile(dest)
	if err != nil {
		return fmt.Errorf("PackTexture: read client/textures: %w", err)
	}
	if err := pack.VerifyChecksum(reg.Verify, "textures", data, pack.TextureCRCMagic); err != nil {
		return err
	}
	if cache != nil {
		cache.Write(0, 6, data, 0)
	}
	return nil
}
