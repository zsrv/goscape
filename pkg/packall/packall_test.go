package packall

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"github.com/zsrv/goscape/pkg/pack"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// seedWordencRaw creates a synthetic wordenc blob at <rawDir>/wordenc.
// The blob is not a valid Jagfile, but wordenc.Pack only reads and passes
// through raw bytes (no parsing at pack time), so any non-empty content works.
func seedWordencRaw(t *testing.T, rawDir string) {
	t.Helper()
	if err := os.MkdirAll(rawDir, 0o755); err != nil {
		t.Fatalf("MkdirAll rawDir: %v", err)
	}
	// 4 bytes of synthetic blob — wordenc.Pack treats them as opaque.
	if err := os.WriteFile(filepath.Join(rawDir, "wordenc"), []byte{0x01, 0x02, 0x03, 0x04}, 0o644); err != nil {
		t.Fatalf("WriteFile wordenc: %v", err)
	}
}

// TestPackAll_TwelveStageSmoke pins NAI-213 spec §PackAll arc-close.
//
// Drives a fixture with minimal sources for the relevant stages through
// the full orchestration (PackConfigs + ClientInterface + RunServerCompiler +
// Title + Media + Texture + Wordenc + Sound + Graphics + Midi + Maps +
// VersionList + BuildStamp + OndemandZip). Asserts each stage produced
// its expected artifact:
//   - PackConfigs server: <outDir>/server/obj.dat exists.
//   - PackConfigs client: <outDir>/client/config jagfile exists.
//   - RunServerCompiler: <outDir>/server/script.dat exists.
//   - Sound: <outDir>/client/sounds jagfile exists.
//   - Texture: <outDir>/client/textures jagfile exists.
//   - Cache: main_file_cache.dat + idx0-4 exist (truncated on pack).
//   - BuildStamp: <outDir>/server/build is exactly 4 bytes.
//   - OndemandZip: <outDir>/ondemand.zip is a valid zip (may be empty
//     if the minimal fixture produces no cache entries in archives 1-4).
//
// dataPackDir is passed as outDir so RunServerCompiler reads back the
// cache PackConfigs just wrote.
//
// The fixture seeds the four freshness-gated config types whose .dat
// files are required by compiler.RunServerCompiler's loadConfigs:
// .inv, .varn, .vars, .dbtable. Without at least one source file of
// each type, PackConfigs skips the freshness-gated branch and leaves
// the .dat absent, causing loadConfigs to fail with ErrNotExist.
// The other three loadConfigs entries need no seeding: component
// (LoadComponentTypes is lenient on ErrNotExist), param and varp
// (+ client/config jagfile, always written by PackConfigs).
//
// Client-stage no-src/no-op tolerance: title/fonts/binary/sprites/models/
// jingles/songs/maps are NOT seeded; those stages either no-op (via
// NAI-192-D-NO-SRC-NO-OP mirrors) or write minimal jagfiles iterating
// empty registries.
//
// Rev-244: wordenc stage reads from rawDir/wordenc (not txt files).
// A synthetic 4-byte blob is provided to exercise the full pipeline
// without requiring the real Engine-TS blob.
func TestPackAll_TwelveStageSmoke(t *testing.T) {
	dir := t.TempDir()

	// Minimal .obj fixture mirrors pkg/pack/obj_test.go shape.
	writeFile(t, filepath.Join(dir, "scripts", "o.obj"),
		"[bronze_sword]\nname=Bronze sword\n")
	writeFile(t, filepath.Join(dir, "pack", "obj.pack"),
		"0=bronze_sword\n")

	// Minimal .rs2 script: a single empty proc.
	writeFile(t, filepath.Join(dir, "scripts", "helper.rs2"),
		"[proc,helper]\nreturn;\n")
	writeFile(t, filepath.Join(dir, "pack", "script.pack"),
		"0=[proc,helper]\n")

	// Freshness-gated configs required by loadConfigs (inv, varn, vars,
	// dbtable). Each needs at least one source file so GetLatestModified
	// returns > 0 and PackConfigs writes the corresponding .dat.
	writeFile(t, filepath.Join(dir, "scripts", "i.inv"), "[backpack]\n")
	writeFile(t, filepath.Join(dir, "pack", "inv.pack"), "0=backpack\n")
	writeFile(t, filepath.Join(dir, "scripts", "n.varn"), "[npc_hp]\ntype=int\n")
	writeFile(t, filepath.Join(dir, "pack", "varn.pack"), "0=npc_hp\n")
	writeFile(t, filepath.Join(dir, "scripts", "s.vars"), "[shared_xp]\ntype=int\n")
	writeFile(t, filepath.Join(dir, "pack", "vars.pack"), "0=shared_xp\n")
	writeFile(t, filepath.Join(dir, "scripts", "d.dbtable"), "[records]\n")
	writeFile(t, filepath.Join(dir, "pack", "dbtable.pack"), "0=records\n")

	// Sound: empty .pack/.order so PackSound writes a terminator-only sounds.dat.
	_ = os.WriteFile(filepath.Join(dir, "pack", "synth.order"), []byte(""), 0o644)

	// VersionList: free2play.csv required by versionlist.Pack for the map_index section.
	if err := os.MkdirAll(filepath.Join(dir, "maps"), 0o755); err != nil {
		t.Fatalf("MkdirAll maps: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "maps", "free2play.csv"), []byte(""), 0o644); err != nil {
		t.Fatalf("WriteFile free2play.csv: %v", err)
	}

	// Rev-244: wordenc.Pack reads rawDir/wordenc (replaces 4-txt builder).
	rawDir := filepath.Join(dir, "raw")
	seedWordencRaw(t, rawDir)

	outDir := filepath.Join(dir, "out")
	if err := PackAll(dir, outDir, outDir, rawDir, pack.NoVerify()); err != nil {
		t.Fatalf("PackAll: %v", err)
	}

	for _, p := range []string{
		filepath.Join(outDir, "server", "obj.dat"),
		filepath.Join(outDir, "server", "script.dat"),
		filepath.Join(outDir, "client", "config"),
	} {
		if fi, err := os.Stat(p); err != nil {
			t.Errorf("missing %s: %v", p, err)
		} else if fi.Size() == 0 {
			// Header-only files (8 bytes) are acceptable; truly-empty
			// (0 bytes) is not.
			t.Errorf("%s is 0 bytes", p)
		}
	}

	for _, p := range []string{
		filepath.Join(outDir, "client", "sounds"),
		filepath.Join(outDir, "client", "textures"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("expected client artifact %s: %v", p, err)
		}
	}

	// rev-244 B6: cache files (main_file_cache.dat + idx0-4) must exist.
	for _, name := range []string{
		"main_file_cache.dat",
		"main_file_cache.idx0",
		"main_file_cache.idx1",
		"main_file_cache.idx2",
		"main_file_cache.idx3",
		"main_file_cache.idx4",
	} {
		if _, err := os.Stat(filepath.Join(outDir, name)); err != nil {
			t.Errorf("cache file missing %s: %v", name, err)
		}
	}

	// rev-244 B6: server/build must be exactly 4 bytes.
	if fi, err := os.Stat(filepath.Join(outDir, "server", "build")); err != nil {
		t.Errorf("server/build missing: %v", err)
	} else if fi.Size() != 4 {
		t.Errorf("server/build size = %d, want 4", fi.Size())
	}

	// rev-244 B6: ondemand.zip must exist and be a valid zip.
	zipPath := filepath.Join(outDir, "ondemand.zip")
	zipData, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("ondemand.zip missing: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		t.Fatalf("ondemand.zip is not a valid zip: %v", err)
	}
	// Entry names must match the "${archive}.${file}" pattern.
	for _, f := range zr.File {
		var archive, file int
		if n, scanErr := fmt.Sscanf(f.Name, "%d.%d", &archive, &file); scanErr != nil || n != 2 {
			t.Errorf("ondemand.zip entry %q: want 'archive.file' format: %v", f.Name, scanErr)
		}
	}

	// rev-244 B6: truncation test — pack again, cache must not grow stale
	// entries (createNew=true zeroes the cache file each run).
	if err := PackAll(dir, outDir, outDir, rawDir, pack.NoVerify()); err != nil {
		t.Fatalf("PackAll (repack): %v", err)
	}
	// Re-run assertions pass: build file is still 4 bytes.
	if fi, err := os.Stat(filepath.Join(outDir, "server", "build")); err != nil {
		t.Errorf("server/build missing after repack: %v", err)
	} else if fi.Size() != 4 {
		t.Errorf("server/build size after repack = %d, want 4", fi.Size())
	}
}

// TestPackAll_PackConfigsErrorPropagates pins NAI-212 spec §7 PackAll
// test 2: error from a stage is wrapped with the stage name.
//
// We trigger a PackConfigs failure by writing a .varn / .vars name
// collision (cross-domain uniqueness check at pack_configs.go:625
// returns an error). The PackAll wrapper must prefix "PackAll:" or
// "PackConfigs:" so the caller can identify which stage failed.
func TestPackAll_PackConfigsErrorPropagates(t *testing.T) {
	dir := t.TempDir()

	// Cross-domain collision: same name "duplicate_name" registered as
	// both varn and vars triggers checkVarNameUniqueness.
	writeFile(t, filepath.Join(dir, "scripts", "n.varn"),
		"[duplicate_name]\ntype=int\n")
	writeFile(t, filepath.Join(dir, "scripts", "s.vars"),
		"[duplicate_name]\ntype=int\n")
	writeFile(t, filepath.Join(dir, "pack", "varn.pack"),
		"0=duplicate_name\n")
	writeFile(t, filepath.Join(dir, "pack", "vars.pack"),
		"0=duplicate_name\n")

	rawDir := filepath.Join(dir, "raw")
	// No wordenc needed: PackConfigs failure happens before Wordenc stage.

	outDir := filepath.Join(dir, "out")
	err := PackAll(dir, outDir, outDir, rawDir, pack.NoVerify())
	if err == nil {
		t.Fatal("want error, got nil")
	}
	if !strings.Contains(err.Error(), "PackConfigs") {
		t.Errorf("error %q does not name the failing stage (\"PackConfigs\")",
			err.Error())
	}
}

// TestPackAll_VerifyIsFatalByDefault pins how Engine-TS treats content that
// is not the tree its checksums are pinned for: under the default settings
// (BUILD_VERIFY, BUILD_VERIFY_FOLDER and BUILD_VERIFY_PACK all true,
// Environment.ts:103-107 @9aadcec4) packAll throws, and the callers stop —
// tools/pack/Build.ts and the boot pack in src/app.ts:18-31 print the error
// and process.exit(1). goscape used to print the mismatches and finish the
// pack.
//
// Each setting is what stands between a made-up tree and a pack, in the
// order TS reaches them: the folder rule (revalidatePack), then the
// checksums (packConfigs onwards).
func TestPackAll_VerifyIsFatalByDefault(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "scripts", "o.obj"), "[bronze_sword]\nname=Bronze sword\n")
	writeFile(t, filepath.Join(dir, "pack", "obj.pack"), "0=bronze_sword\n")
	writeFile(t, filepath.Join(dir, "scripts", "helper.rs2"), "[proc,helper]\nreturn;\n")
	rawDir := filepath.Join(dir, "raw")
	seedWordencRaw(t, rawDir)

	outDir := filepath.Join(dir, "out")
	err := PackAll(dir, outDir, outDir, rawDir, pack.DefaultVerify())
	if !errors.Is(err, pack.ErrVerify) || !strings.Contains(err.Error(), `must be located inside a "configs" directory.`) {
		t.Fatalf("TS defaults: err = %v, want the folder rule as a pack.ErrVerify", err)
	}

	pack.ClearFsCache()
	err = PackAll(dir, outDir, outDir, rawDir, pack.Verify{SkipFolder: true})
	if !errors.Is(err, pack.ErrVerify) || !strings.Contains(err.Error(), "checksum mismatch!") {
		t.Fatalf("folder rule off: err = %v, want a checksum mismatch as a pack.ErrVerify", err)
	}
	if !strings.Contains(err.Error(), "PackAll: PackConfigs: ") {
		t.Errorf("error %q does not name the failing stage", err)
	}
	// A failed pack is not stamped as a good one.
	if _, statErr := os.Stat(pack.FormatStampPath(outDir)); statErr == nil {
		t.Error("format stamp written for a pack that failed verification")
	}
}

// TestPackAll_FailedVerificationWritesNothing: TS packAll runs
// revalidatePack before it opens the cache (PackAll.ts:35-41 @9aadcec4), so a
// pack that fails a verification leaves data/pack as it was. RUN at this pin
// beside goscape-cli pack (the reference content with one fault at a time):
// the pinned packer's output directory stayed empty in every case; goscape
// had already created main_file_cache.dat / .idx0-4 — and, when the fault
// was a texture.pack line with no file, packed the configs as well.
func TestPackAll_FailedVerificationWritesNothing(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"a transmitted config without an id": {"scripts/configs/a.obj": "[zz_new]\nname=Zz\n"},
		"a texture.pack line without a file": {"pack/texture.pack": "0=zz_notex\n"},
		"an interface outside interfaces/":   {"scripts/a.if": "[com_0]\n", "pack/interface.pack": "0=a\n"},
	} {
		t.Run(name, func(t *testing.T) {
			src := t.TempDir()
			for rel, body := range files {
				p := filepath.Join(src, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			out := filepath.Join(t.TempDir(), "out")
			pack.ClearFsCache()
			err := PackAll(src, out, out, filepath.Join(src, "raw"), pack.DefaultVerify())
			if !errors.Is(err, pack.ErrVerify) {
				t.Fatalf("PackAll: err = %v, want a verification error", err)
			}
			var written []string
			_ = filepath.WalkDir(out, func(p string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					written = append(written, strings.TrimPrefix(p, out))
				}
				return nil
			})
			if len(written) != 0 {
				t.Errorf("files written by a pack that failed verification: %v", written)
			}
		})
	}
}
