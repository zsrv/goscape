// Package packall is the top-level pack orchestrator. It lives in its
// own package to avoid an import cycle between pkg/pack (shared
// Registry / freshness / packfile types) and the per-stage subpackages
// under pkg/pack/<stage> that depend on it.
package packall

import (
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/pack/audio"
	"github.com/zsrv/goscape/pkg/pack/clientinterface"
	"github.com/zsrv/goscape/pkg/pack/compiler"
	"github.com/zsrv/goscape/pkg/pack/graphics"
	"github.com/zsrv/goscape/pkg/pack/maps"
	"github.com/zsrv/goscape/pkg/pack/sprites"
	"github.com/zsrv/goscape/pkg/pack/wordenc"
)

// PackAll packs the whole content tree, in the order of the packer's stages in
// TS (tools/pack/Build.ts @ba0a2ae0):
//
//  1. ClearFsCache; the pack registry
//  2. PackConfigsForPackAll    → client/config, the server's configs
//  3. clientinterface.Pack     → client/interface, server/interface.dat
//  4. compiler.RunServerCompiler → server/script.dat, .idx
//  5. sprites.PackTitle        → client/title
//  6. sprites.PackMedia        → client/media
//  7. sprites.PackTexture      → client/textures
//  8. wordenc.Pack             → client/wordenc
//  9. audio.PackSound          → client/sounds
//  10. graphics.Pack            → client/models, server/frame_del.dat
//  11. audio.PackMidi           → client/jingles, client/songs
//  12. maps.Pack                → client/maps, server/maps, mapview/worldmap.jag
//
// This revision's client has no cache of its own: every archive is a file.
//
// dataPackDir is the cache directory RunServerCompiler reads (the 7
// entity-type loaders: InvType, Component, VarP, VarN, VarS, Param,
// DbTableType).
//
// rawDir is the directory containing engine-owned raw blobs (wordenc Jagfile).
// Callers should pass "data/raw" (the TS-faithful project-root-relative path).
// Tests may supply a temp-dir fixture. Mirrors TS's hardcoded relative path.
//
// verify is Engine-TS's build.verify / build.verifyFolder / build.verifyPack
// (pack.Verify). pack.DefaultVerify() is the TS default — all on — under
// which a packed archive that does not match its pinned checksum, a
// transmitted config without a pack id, a source file in the wrong kind of
// directory or a texture id without a file fails the pack with an error that
// errors.Is(err, pack.ErrVerify). The checksums are those of the content tree
// Engine-TS pins, so any other content must be packed with at least
// build.verify off, exactly as with TS (BUILD_VERIFY=false).
//
// TS reacts to that error per caller, and goscape's callers do the same:
// tools/pack/Build.ts and the boot-time pack in src/app.ts:14-27 print it and
// exit 1 (goscape-cli pack); src/cache/DevThread.ts:34-40 posts a dev_failure
// and the world keeps running on the old cache (modules/world's rebuild
// worker).
//
// Errors from any stage are wrapped with the stage name and returned
// immediately. Subsequent stages do not execute.
//
// NAI-212-D-REVALIDATEPACK-INSIDE-PACKCONFIGS: TS packAll calls
// revalidatePack() before packConfigs(). PackConfigs constructs+saves
// every PackFile it touches internally, making a standalone revalidate
// a no-op in goscape. Permanent.
func PackAll(srcDir, outDir, dataPackDir, rawDir string, verify pack.Verify) error {
	return packAll(srcDir, outDir, dataPackDir, rawDir, symbolsDir(outDir), verify)
}

// symbolsDir is a sibling of outDir named "symbols" (e.g. data/pack →
// data/symbols), TS's historical 'data/symbols' output path.
func symbolsDir(outDir string) string {
	return filepath.Join(filepath.Dir(outDir), "symbols")
}

// StageError is the error of one stage of the pack. What the stage says, Err,
// is what Engine-TS throws and tells the players of a live-reload world.
type StageError struct {
	Stage string
	Err   error
}

func (e *StageError) Error() string { return "PackAll: " + e.Stage + ": " + e.Err.Error() }
func (e *StageError) Unwrap() error { return e.Err }

func packAll(srcDir, outDir, dataPackDir, rawDir, symbolsDir string, verify pack.Verify) error {
	pack.ClearFsCache()

	// PSG: incremental freshness is keyed on SOURCE mtimes, so it cannot see
	// that this packer emits a different byte layout than the one that built
	// outDir. Compare the recorded format against ours and, on a mismatch,
	// latch a full rebuild for the run. The stamp is written only on success,
	// at the bottom of this function.
	//
	// This lives here rather than in the CLI because PackAll is not the CLI's
	// alone: modules/world/rebuild_worker.go calls it in-process for the
	// ::rebuild cheat, so a server upgraded to a new binary hits the same
	// hazard. See docs/superpowers/specs/2026-08-31-pack-staleness-guard-design.md.
	formatChanged, restoreForce := pack.BeginPack(outDir)
	defer restoreForce()
	if formatChanged {
		slog.Default().Info("packer format changed since this cache was built; forcing a full rebuild",
			"out_dir", outDir, "format_version", pack.FormatVersion)
	}

	reg := pack.NewPackRegistry(srcDir, verify)
	if err := pack.PackConfigsForPackAll(srcDir, outDir, reg); err != nil {
		return &StageError{"PackConfigs", err}
	}
	if err := clientinterface.Pack(reg, srcDir, outDir); err != nil {
		return &StageError{"ClientInterface", err}
	}
	// The symbols are a file of goscape's: upstream's compiler holds them in
	// memory. See symbols-export-go-only in docs/PORTING.md.
	if err := compiler.WriteCompilerSymbols(srcDir, outDir, symbolsDir); err != nil {
		return &StageError{"WriteCompilerSymbols", err}
	}
	if err := compiler.RunServerCompiler(srcDir, outDir, dataPackDir); err != nil {
		return &StageError{"RunServerCompiler", err}
	}
	if err := sprites.PackTitle(srcDir, outDir, verify); err != nil {
		return &StageError{"Title", err}
	}
	if err := sprites.PackMedia(srcDir, outDir, verify); err != nil {
		return &StageError{"Media", err}
	}
	if err := sprites.PackTexture(reg, srcDir, outDir); err != nil {
		return &StageError{"Texture", err}
	}
	// wordenc.Pack reads from rawDir/wordenc (TS-faithful convention).
	if err := wordenc.Pack(rawDir, outDir, verify); err != nil {
		return &StageError{"Wordenc", err}
	}
	if err := audio.PackSound(reg, srcDir, outDir); err != nil {
		return &StageError{"Sound", err}
	}
	if err := graphics.Pack(reg, srcDir, outDir); err != nil {
		return &StageError{"Graphics", err}
	}
	if err := audio.PackMidi(srcDir, outDir); err != nil {
		return &StageError{"Midi", err}
	}
	if err := maps.Pack(srcDir, outDir, maps.ChecksFor(reg, rawDir, verify)); err != nil {
		return &StageError{"Maps", err}
	}

	// PSG: record the format only now that every stage has succeeded. Writing
	// it up front would leave a failed run's genuinely-stale outputs sitting
	// behind an all-clear stamp.
	if err := pack.WriteFormatStamp(outDir); err != nil {
		return fmt.Errorf("PackAll: %w", err)
	}

	return nil
}
