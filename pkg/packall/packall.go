// Package packall is the top-level pack orchestrator. It lives in its
// own package to avoid an import cycle between pkg/pack (shared
// Registry / freshness / packfile types) and the per-stage subpackages
// under pkg/pack/<stage> that depend on it.
package packall

import (
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/pack/audio"
	"github.com/zsrv/goscape/pkg/pack/clientinterface"
	"github.com/zsrv/goscape/pkg/pack/compiler"
	"github.com/zsrv/goscape/pkg/pack/graphics"
	"github.com/zsrv/goscape/pkg/pack/maps"
	"github.com/zsrv/goscape/pkg/pack/modelflags"
	"github.com/zsrv/goscape/pkg/pack/sprites"
	"github.com/zsrv/goscape/pkg/pack/versionlist"
	"github.com/zsrv/goscape/pkg/pack/wordenc"
)

// PackAll is the goscape equivalent of TS packAll (PackAll.ts @ 9aadcec4).
//
// Pipeline (TS-faithful order):
//  1. ClearFsCache
//  2. Alloc reg + EnsureModel → alloc modelFlags (TS PackAll.ts:38-40)
//  3. FileStream created with createNew=true (truncates cache on every pack)
//  4. PackConfigsForPackAll (server-side configs + registry + modelFlags + cache.Write(0,2))
//  5. clientinterface.Pack (cache.Write(0,3))
//  6. compiler.RunServerCompiler (native compiler; no jar download)
//  7. sprites.PackTitle    → cache.Write(0,1)
//  8. sprites.PackMedia    → cache.Write(0,4)
//  9. sprites.PackTexture  → cache.Write(0,6)
//
// 10. wordenc.Pack         → cache.Write(0,7)
// 11. audio.PackSound      → cache.Write(0,8)
// 12. graphics.Pack        → cache.Write(1,id) + cache.Write(2,id)
// 13. audio.PackMidi       → cache.Write(3,id)
// 14. maps.Pack            → cache.Write(4,id)
// 15. versionlist.Pack     → cache.Write(0,5)
//
// rev-274: TS PackAll.ts (dee467c8) DROPPED the trailing server/build stamp
// and ondemand.zip emission (both present at the 254 pin 2e3bcf43). Nothing
// replaces them — the 274 archive HTTP routes serve OnDemand.cache.read(0,N)
// directly. The WriteServerBuild / WriteOndemandZip emissions + their
// rev244-b6-build-stamp / rev244-b6-ondemand-zip exceptions are retired here.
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
//
// rev244-b6-packall-modelflags: TS packAll(modelFlags) out-param is read by
// NO caller at the pin (app.ts:28-29, DevThread.ts:24-25, Build.ts:163-166).
// Go keeps PackAll(srcDir,outDir,dataPackDir,rawDir,verify) and owns the slice
// internally. NO-OP at the boundary; CLOSES the B1-deferred DevThread row +
// B3-deferred app.ts packAll row.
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

	// TS PackAll.ts:38-40: modelFlags zeroed to ModelPack.max before cache open.
	reg := pack.NewPackRegistry(srcDir, verify)
	if _, err := reg.EnsureModel(); err != nil {
		return &StageError{"EnsureModel", err}
	}
	modelFlags := make([]int, reg.Model.Max)

	// TS PackAll.ts:43: const cache = new FileStream('data/pack', true)
	// createNew=true truncates the cache on every pack (TS parity).
	cache, err := filestream.New(outDir, true, false)
	if err != nil {
		return &StageError{"open cache", err}
	}
	defer cache.Close()

	if err := pack.PackConfigsForPackAll(srcDir, outDir, reg, modelFlags, cache); err != nil {
		return &StageError{"PackConfigs", err}
	}
	if err := clientinterface.Pack(reg, srcDir, outDir, modelFlags, cache); err != nil {
		return &StageError{"ClientInterface", err}
	}
	// TS PackAll.ts:49 @ 9aadcec4: generateCompilerSymbols() ran BEFORE
	// the RuneScriptCompiler jar invocation. At the rev-254 pin (2e3bcf43)
	// upstream DELETED CompilerSymbols.ts (symbols live in-memory in the
	// @lostcityrs/runescript compiler); goscape KEEPS the export as a
	// documented Go-only feature — see the symbols-export-go-only
	// exception in pkg/pack/compiler/symbols_export.go / docs/PORTING.md.
	// The full-tree parity manifest (testdata/ref274_manifest.txt) EXCLUDES
	// data/symbols/ (no upstream baseline exists; the retired pre-254
	// manifest included it).
	if err := compiler.WriteCompilerSymbols(srcDir, outDir, symbolsDir); err != nil {
		return &StageError{"WriteCompilerSymbols", err}
	}
	references, err := compiler.RunServerCompiler(srcDir, outDir, dataPackDir)
	if err != nil {
		return &StageError{"RunServerCompiler", err}
	}
	if err := sprites.PackTitle(srcDir, outDir, cache, verify); err != nil {
		return &StageError{"Title", err}
	}
	if err := sprites.PackMedia(srcDir, outDir, cache, verify); err != nil {
		return &StageError{"Media", err}
	}
	if err := sprites.PackTexture(reg, srcDir, outDir, cache); err != nil {
		return &StageError{"Texture", err}
	}
	// wordenc.Pack reads from rawDir/wordenc (TS-faithful convention).
	if err := wordenc.Pack(rawDir, cache, verify); err != nil {
		return &StageError{"Wordenc", err}
	}
	if err := audio.PackSound(reg, srcDir, outDir, cache); err != nil {
		return &StageError{"Sound", err}
	}
	if err := graphics.Pack(reg, srcDir, cache); err != nil {
		return &StageError{"Graphics", err}
	}
	if err := audio.PackMidi(reg, srcDir, cache); err != nil {
		return &StageError{"Midi", err}
	}
	// EnsureMap so the mapPack is available for cache write-back keying.
	// maps.Pack skips cache writes when mapPack is nil; with a live cache
	// we must supply the real PackFile. TS PackAll.ts:69 @ 9aadcec4.
	if _, err := reg.EnsureMap(); err != nil {
		return &StageError{"EnsureMap", err}
	}
	if err := maps.Pack(srcDir, outDir, reg.Map, cache, maps.ChecksFor(reg, rawDir, verify)); err != nil {
		return &StageError{"Maps", err}
	}
	// The configs and interfaces have flagged the models they name; what is
	// on the map and in the scripts comes on top (TS media/VersionList.ts
	// @fba2f4a3).
	if err := modelflags.Collect(outDir, modelFlags, references); err != nil {
		return &StageError{"ModelFlags", err}
	}
	if err := versionlist.Pack(reg, srcDir, outDir, modelFlags, cache); err != nil {
		return &StageError{"VersionList", err}
	}

	// rev-274: server/build stamp + ondemand.zip emission removed — see the
	// package doc above. TS PackAll.ts (dee467c8) no longer writes either.

	// PSG: record the format only now that every stage has succeeded. Writing
	// it up front would leave a failed run's genuinely-stale outputs sitting
	// behind an all-clear stamp.
	if err := pack.WriteFormatStamp(outDir); err != nil {
		return fmt.Errorf("PackAll: %w", err)
	}

	return nil
}
