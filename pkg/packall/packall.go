// Package packall is the top-level pack orchestrator. It lives in its
// own package to avoid an import cycle between pkg/pack (shared
// Registry / freshness / packfile types) and the per-stage subpackages
// under pkg/pack/<stage> that depend on it.
package packall

import (
	"fmt"
	"log/slog"

	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/pack/audio"
	"github.com/zsrv/goscape/pkg/pack/clientinterface"
	"github.com/zsrv/goscape/pkg/pack/compiler"
	"github.com/zsrv/goscape/pkg/pack/graphics"
	"github.com/zsrv/goscape/pkg/pack/maps"
	"github.com/zsrv/goscape/pkg/pack/sprites"
	"github.com/zsrv/goscape/pkg/pack/wordenc"
)

// PackAll is the goscape equivalent of TS packAll (PackAll.ts:17-52).
//
// Pipeline (TS-faithful order):
//  1. ClearFsCache
//  2. PackConfigsForRegistry (server-side configs + registry of *PackFile singletons)
//  3. clientinterface.Pack
//  4. compiler.RunServerCompiler
//  5. sprites.PackTitle / PackMedia / PackTexture (PixPack-backed)
//  6. wordenc.Pack
//  7. audio.PackSound
//  8. graphics.Pack
//  9. audio.PackMidi
//
// 10. maps.Pack
//
// dataPackDir is the cache directory RunServerCompiler reads (the 7
// entity-type loaders: InvType, Component, VarP, VarN, VarS, Param,
// DbTableType).
//
// Errors from any stage are wrapped with the stage name and returned
// immediately. Subsequent stages do not execute.
//
// verify is Engine-TS's BUILD_VERIFY / BUILD_VERIFY_FOLDER /
// BUILD_VERIFY_PACK (pack.Verify). pack.DefaultVerify() is the TS default —
// all on — under which a packed client config or interface archive that does
// not match its pinned checksum, a transmitted config without a pack id, a
// source file in the wrong kind of directory or a texture id without a file
// fails the pack with an error that errors.Is(err, pack.ErrVerify). The
// checksums are those of the content tree Engine-TS pins, so any other
// content must be packed with at least BUILD_VERIFY off, exactly as with TS.
//
// TS reacts to that error per caller, and goscape's callers do the same:
// tools/pack/Build.ts and the boot-time pack in src/app.ts:12-28 @e1dea19f
// print it and exit 1 (goscape-cli pack); src/cache/DevThread.ts:23-41 posts
// a dev_failure and the world keeps running on the old cache (modules/world's
// rebuild worker).
//
// NAI-212-D-REVALIDATEPACK-INSIDE-PACKCONFIGS: TS packAll calls
// revalidatePack() before packConfigs(). PackConfigs constructs+saves
// every PackFile it touches internally, making a standalone revalidate
// a no-op in goscape. Permanent.
func PackAll(srcDir, outDir, dataPackDir string, verify pack.Verify) error {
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

	reg, err := pack.PackConfigsForRegistry(srcDir, outDir, verify)
	if err != nil {
		return fmt.Errorf("PackAll: PackConfigs: %w", err)
	}
	if err := clientinterface.Pack(reg, srcDir, outDir); err != nil {
		return fmt.Errorf("PackAll: ClientInterface: %w", err)
	}
	if err := compiler.RunServerCompiler(srcDir, outDir, dataPackDir); err != nil {
		return fmt.Errorf("PackAll: RunServerCompiler: %w", err)
	}
	if err := sprites.PackTitle(srcDir, outDir); err != nil {
		return fmt.Errorf("PackAll: Title: %w", err)
	}
	if err := sprites.PackMedia(srcDir, outDir); err != nil {
		return fmt.Errorf("PackAll: Media: %w", err)
	}
	if err := sprites.PackTexture(reg, srcDir, outDir); err != nil {
		return fmt.Errorf("PackAll: Texture: %w", err)
	}
	if err := wordenc.Pack(srcDir, outDir); err != nil {
		return fmt.Errorf("PackAll: Wordenc: %w", err)
	}
	if err := audio.PackSound(reg, srcDir, outDir); err != nil {
		return fmt.Errorf("PackAll: Sound: %w", err)
	}
	if err := graphics.Pack(reg, srcDir, outDir); err != nil {
		return fmt.Errorf("PackAll: Graphics: %w", err)
	}
	if err := audio.PackMidi(srcDir, outDir); err != nil {
		return fmt.Errorf("PackAll: Midi: %w", err)
	}
	if err := maps.Pack(srcDir, outDir); err != nil {
		return fmt.Errorf("PackAll: Maps: %w", err)
	}

	// PSG: record the format only now that every stage has succeeded. Writing
	// it up front would leave a failed run's genuinely-stale outputs sitting
	// behind an all-clear stamp.
	if err := pack.WriteFormatStamp(outDir); err != nil {
		return fmt.Errorf("PackAll: %w", err)
	}

	return nil
}
