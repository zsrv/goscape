package pack

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/objtype"
)

// clientConfigCRC* are the `build.verify` CRC magic numbers for the
// nine client-jagfile config sub-files (varbit joined at rev-254): a client
// config file that does not match fails the pack (saveTransmittedConfig). The
// rev-254 values are from TS PackShared.ts:445,469,493,517,541,565,589,
// 613,637 @ 2e3bcf43. idk did NOT change at 245.2 OR 254.
//
// 225 values (for reference, updated at 9aadcec4):
//
//	seqCRC      was 1638136604  → 244: 1405403166  (PackShared.ts:435)
//	locCRC      was 891497087   → 244: 1195428820  (PackShared.ts:459)
//	floCRC      new constant    → 244: 1976597026  (PackShared.ts:467)
//	spotanimCRC was -1279835623 → 244:  117013845  (PackShared.ts:507)
//	npcCRC      was -2140681882 → 244: -997428438  (PackShared.ts:531)
//	objCRC      was -840233510  → 244: 1589810970  (PackShared.ts:555)
//	idkCRC      new constant    → 244: -359342366  (PackShared.ts:573)
//	varpCRC     was 705633567   → 244: -1961744050 (PackShared.ts:603)
//
// 244 → 245.2 changes (updated at 3c16994c):
//
//	seqCRC      1405403166  → -1858954999 (PackShared.ts:438)
//	locCRC      1195428820  →  626415911  (PackShared.ts:462)
//	floCRC      1976597026  → -532285888  (PackShared.ts:486)
//	spotanimCRC  117013845  →   96621343  (PackShared.ts:510)
//	npcCRC      -997428438  →  417024969  (PackShared.ts:534)
//	objCRC      1589810970  →  344600333  (PackShared.ts:558)
//	idkCRC      -359342366  → -359342366  (PackShared.ts:582) UNCHANGED
//	varpCRC    -1961744050  → 1480086078  (PackShared.ts:606)
//
// 245.2 → 254 changes (updated at 2e3bcf43):
//
//	seqCRC      -1858954999 →  -716271600 (PackShared.ts:445)
//	locCRC       626415911  →  -826309209 (PackShared.ts:469)
//	floCRC      -532285888  → -1566957964 (PackShared.ts:493)
//	spotanimCRC   96621343  →  -555849646 (PackShared.ts:517)
//	npcCRC       417024969  →  1077655221 (PackShared.ts:541)
//	objCRC       344600333  →   535204494 (PackShared.ts:565)
//	idkCRC      -359342366  →  -359342366 (PackShared.ts:589) UNCHANGED
//	varpCRC     1480086078  →  1039564548 (PackShared.ts:613)
//	varbitCRC   new constant → -1387031023 (PackShared.ts:637)
//
// 254 → 274 changes (updated at dee467c8 — font renames + content drift):
//
//	seqCRC       -716271600 →  -753410077 (PackShared.ts:610)
//	locCRC       -826309209 →   452815002 (PackShared.ts:635)
//	floCRC      -1566957964 →   960212554 (PackShared.ts:660)
//	spotanimCRC  -555849646 → -1587698939 (PackShared.ts:685)
//	npcCRC       1077655221 → -1249602232 (PackShared.ts:710)
//	objCRC        535204494 →   128627047 (PackShared.ts:735)
//	idkCRC       -359342366 →  -359342366 (PackShared.ts:760) UNCHANGED
//	varpCRC      1039564548 →   703279713 (PackShared.ts:785)
//	varbitCRC   -1387031023 →  -234977015 (PackShared.ts:810)
//
// 274 → 289 changes (updated at d27dc320, where each constant is in
// tools/pack/config/codecs/<family>.ts):
//
//	seqCRC       -753410077 → -2029399626
//	locCRC        452815002 →  -795412965
//	floCRC        960212554 →   960212554 UNCHANGED
//	spotanimCRC -1587698939 →  1145838588
//	npcCRC      -1249602232 →   424938091
//	objCRC        128627047 →  1565507783
//	idkCRC       -359342366 →  -359342366 UNCHANGED
//	varpCRC       703279713 →   266133304
//	varbitCRC    -234977015 → -1746090972
//
// 289 → 291 changes (updated at 4da090de; flo and idk are unchanged):
//
//	seqCRC      -2029399626 →   917635080
//	locCRC       -795412965 → -2138603040
//	spotanimCRC  1145838588 → -1877311792
//	npcCRC        424938091 →   840076973
//	objCRC       1565507783 → -1058901751
//	varpCRC       266133304 →   922686970
//	varbitCRC   -1746090972 →  1971565050
const (
	clientConfigCRCSeq      int32 = 917635080
	clientConfigCRCLoc      int32 = -2138603040
	clientConfigCRCFlo      int32 = 960212554
	clientConfigCRCSpotAnim int32 = -1877311792
	clientConfigCRCNpc      int32 = 840076973
	clientConfigCRCObj      int32 = -1058901751
	clientConfigCRCIdk      int32 = -359342366
	clientConfigCRCVarp     int32 = 922686970
	clientConfigCRCVarbit   int32 = 1971565050
)

// PackConfigsForRegistry runs the per-config packing pipeline,
// returning a *Registry whose fields (Obj, Seq, Loc, ...) are the
// *PackFile singletons constructed during the run. NAI-191-NAI-198
// wired the 18 TS configs ported to date; this entry point was added
// at NAI-213 T1 to expose those singletons to subsequent client-pack
// stages (clientinterface, sprites, audio, graphics).
//
// Server outputs land at <outDir>/server/<type>.{dat,idx}.
// Client outputs land in a fresh jagfile at <outDir>/client/config.
//
// verify is the TS build.verify* settings the pack runs under (see Verify);
// DefaultVerify() is the TS default and only fits the pinned content tree.
//
// The three var-domain PackFiles (varp/varn/vars) are constructed
// up-front so the cross-domain uniqueness check has all three name
// maps available. Each *.pack file is small (<1 KB); cost is fixed.
//
// NAI-193-D-PACKFILE-SINGLETONS-DEFERRED: TS uses module-level
// VarpPack/VarnPack/VarsPack singletons; goscape constructs *PackFile
// from srcDir per call (continuation of NAI-191 §2 / NAI-192).
//
// NAI-191-D-VALIDATE-FLAGS: the pack-id checks run in syncConfigPackNames
// at each packAndSave* call site, and the nine CLIENT checksum checks
// (seq/loc/flo/spotanim/npc/obj/idk/varp/varbit) in saveTransmittedConfig.
// Both fail the pack while `build.verify` is on (reg.Verify), as in TS.
//
// NAI-196-D-UNCONDITIONAL-CLIENT-PACK: .param, .seq, .loc, .flo,
// .spotanim, .npc, .obj, .idk, .varp, .varbit (rev-254) run on EVERY
// PackConfigs invocation regardless of source freshness, matching TS
// PackShared.ts:337 (`const rebuildClient = true`) which ungates
// shouldBuild on the eight configs that write to client jag, plus
// .param whose server-side output (param.dat/.idx) other configs
// (.struct/.loc/.npc/.obj) depend on for parsing — TS gates .param
// separately at PackShared.ts:315-331 ("We have to pack params for
// other configs to parse correctly"). .param contributes nothing to
// the client jagfile (TS callback is `() => {}`). NAI-197 extends
// the scope to the four additional client+server configs ported in
// that slice (.seq, .flo, .spotanim, .idk). The server-only nine retain
// their ShouldBuild + GetLatestModified freshness gates (enumerated
// in the NAI-192-D-NO-SRC-NO-OP paragraph below). NAI-199 added two
// server-only specials (category.dat, frame_del.dat); frame_del.dat
// was removed at rev-244 (TS PackShared.ts:355-388 deleted @ 9aadcec4).
// category.dat uses ShouldBuildFile gating and produces .dat without .idx.
//
// NAI-192-D-NO-SRC-NO-OP: applies only to the nine server-only
// freshness-gated branches (.enum, .inv, .mesanim, .struct, .dbtable,
// .dbrow, .hunt, .varn, .vars). The ten unconditional branches always
// run; an empty source directory produces an empty .dat/.idx pair
// (matching TS shouldBuild-output-missing arm).
//
// NAI-195-D-DEADBRANCH-OMITTED: per-config parsers omit dead TS
// branches (empty stringKeys/numberKeys/booleanKeys arrays).
//
// TS source: tools/pack/config/PackShared.ts:261-669 (packConfigs).
func PackConfigsForRegistry(srcDir, outDir string, verify Verify) (*Registry, error) {
	reg, _, err := PackConfigsForRegistryAndModelFlags(srcDir, outDir, verify)
	return reg, err
}

// PackConfigsForRegistryAndModelFlags is like PackConfigsForRegistry but also
// returns the modelFlags slice so callers that need it (e.g. pkg/packall.PackAll
// threading flags into graphics.Pack) can observe the flag writes from the five
// consumers (idk/loc/npc/obj/spotanim). TS PackAll.ts:117-129 @ 9aadcec4.
//
// The returned slice is indexed by model id, length = reg.Model.Max.
// Callers must not modify the returned slice concurrently.
//
// pkg/packall.PackAll callers should use PackConfigsForPackAll instead, which
// takes caller-owned reg, modelFlags, and cache so PackAll controls the
// allocation order (TS PackAll.ts:38-40 initialises modelFlags before cache).
func PackConfigsForRegistryAndModelFlags(srcDir, outDir string, verify Verify) (*Registry, []int, error) {
	reg := NewPackRegistry(srcDir, verify)
	// Allocate modelFlags sized by ModelPack.max (reg.Model.Max after EnsureModel).
	// EnsureModel is lazy; we call it here so the size is known before the
	// pipeline starts. Matches TS PackAll.ts:38-40:
	//   for (let i = 0; i < ModelPack.max; i++) { modelFlags[i] = 0; }
	// Zero-alloc satisfies that init.
	if _, err := reg.EnsureModel(); err != nil {
		return nil, nil, err
	}
	modelFlags := make([]int, reg.Model.Max)
	if err := packConfigsCoreWithModelFlags(srcDir, outDir, reg, modelFlags, nil); err != nil {
		return nil, nil, err
	}
	return reg, modelFlags, nil
}

// PackConfigsForPackAll is the entry point for pkg/packall.PackAll. Unlike
// PackConfigsForRegistryAndModelFlags, the caller pre-allocates reg and
// modelFlags (after EnsureModel) and supplies a live FileStream cache so
// the packed client/config jagfile is written to cache.Write(0, 2, data, 0)
// in the same call. The build-verification settings are reg.Verify.
//
// TS source: tools/pack/config/PackShared.ts:261-641 (packConfigs) +
// tools/pack/PackAll.ts:38-45 (modelFlags zeroing + cache construction).
func PackConfigsForPackAll(srcDir, outDir string, reg *Registry, modelFlags []int, cache *filestream.FileStream) error {
	return packConfigsCoreWithModelFlags(srcDir, outDir, reg, modelFlags, cache)
}

// PackConfigs is the entry point for non-PackAll callers.
func PackConfigs(srcDir, outDir string, verify Verify) error {
	_, err := PackConfigsForRegistry(srcDir, outDir, verify)
	return err
}

// packConfigsCoreWithModelFlags is the real implementation of the config
// pack pipeline. modelFlags is a caller-allocated []int indexed by model
// id (len = reg.Model.Max). Per TS PackShared.ts:137-141 each config packer
// receives the slice and the five consumers (idk/loc/npc/obj/spotanim) write
// bit flags back; the caller observes writes via shared backing array
// semantics after this function returns.
//
// PackConfigsForRegistry allocates modelFlags from reg.Model.Max and
// delegates here. pkg/packall.PackAll calls PackConfigsForPackAll which
// passes caller-allocated reg, modelFlags, and cache so the allocation order
// matches TS PackAll.ts:38-45 (modelFlags zeroed before cache open).
//
// cache is an optional *filestream.FileStream. When non-nil, the packed
// client/config jagfile bytes are written to cache.Write(0, 2, data, 0),
// mirroring TS PackShared.ts:641 @ 9aadcec4:
//
//	cache.write(0, 2, fs.readFileSync('data/pack/client/config'))
//
// Callers that do not yet have a FileStream pass nil (e.g.
// PackConfigsForRegistry).
//
// TS source: tools/pack/config/PackShared.ts:261-669 (packConfigs).
func packConfigsCoreWithModelFlags(srcDir, outDir string, reg *Registry, modelFlags []int, cache *filestream.FileStream) error {
	// TS order (PackAll.ts:126-137, config/PackShared.ts:442-469 @ 1d25566c):
	// revalidatePack first — every config family's pack index is validated,
	// new names are given ids and the index is saved — then, inside
	// packConfigs, loadConstants and the var-name check. So a missing pack
	// id is reported ahead of a duplicate constant, and a var name added in
	// this very pack is already in its index when the names are compared.
	//
	// Build every non-transmitted config index before anything packs — a
	// fresh Content clone ships none of them, and the families reference each
	// other across a fixed order. See generateConfigPackIndexes.
	if err := generateConfigPackIndexes(srcDir, reg); err != nil {
		return err
	}

	constants, err := LoadConstants(srcDir)
	if err != nil {
		return err
	}

	// "var domains are global, so we need to check for conflicts"
	// (config/PackShared.ts:444-469; varp → varbit → varn → vars).
	if err := checkVarNameUniqueness(reg.Varp, reg.Varbit, reg.Varn, reg.Vars); err != nil {
		return err
	}

	scriptsDir := filepath.Join(srcDir, "scripts")
	serverOut := filepath.Join(outDir, "server")
	clientOut := filepath.Join(outDir, "client")

	// Fresh client jagfile; saved unconditionally at end of pipeline
	// per NAI-196-D-UNCONDITIONAL-CLIENT-PACK.
	clientJag, err := jagfile.NewJagfile(nil)
	if err != nil {
		return err
	}

	// `lk` is NOT promoted to Registry — it carries *paramLookups, not
	// a *PackFile, and is consumed only within packConfigsCoreWithModelFlags.
	var lk *paramLookups
	ensureLk := func() error {
		if lk != nil {
			return nil
		}
		newLk, err := loadParamLookups(reg)
		if err != nil {
			return err
		}
		lk = newLk
		return nil
	}

	// .param — unconditional (NAI-196-D-UNCONDITIONAL-CLIENT-PACK).
	// Matches TS PackShared.ts:315 "We have to pack params for other
	// configs to parse correctly" — must run before .struct/.loc/.npc/.obj.
	if _, err := reg.EnsureParam(); err != nil {
		return err
	}
	if err := ensureLk(); err != nil {
		return err
	}
	if err := packAndSaveParam(srcDir, serverOut, reg.Param, lk, constants, modelFlags); err != nil {
		return err
	}

	// Eager LoadParamTypes (replaces former lazy ensureParamTypes).
	// .param was just packed above; param.dat/idx now exist on disk
	// for downstream consumers (.struct, .loc, .npc, .obj).
	// TS source: PackShared.ts:334 (ParamType.load).
	paramTypes, err := objtype.LoadParamTypes(outDir)
	if err != nil {
		return fmt.Errorf("load param types: %w", err)
	}

	// category index — rebuilt from the `category=` references in .loc/.npc/
	// .obj, because categories have no source files of their own and Content
	// gitignores pack/category.pack. Ids are assigned from 0 in crawl order:
	// TS rebuilds the whole index rather than appending, so a removed category
	// renumbers the rest. Must run before .loc/.npc/.obj pack, which resolve
	// `category=` through this index.
	//
	// TS source: tools/pack/PackFile.ts:validateCategoryPack. TS's third gate
	// arm (didFileSetChange on a revalidate stamp) is dev-mode hot-reload,
	// which goscape does not model — same reasoning as the revalidatePack row
	// in docs/PORTING.md.
	{
		categoryPackPath := filepath.Join(srcDir, "pack", "category.pack")
		scriptsDir := filepath.Join(srcDir, "scripts")
		if ShouldBuild(scriptsDir, ".loc", categoryPackPath) ||
			ShouldBuild(scriptsDir, ".npc", categoryPackPath) ||
			ShouldBuild(scriptsDir, ".obj", categoryPackPath) {
			categories, err := CrawlConfigCategories(srcDir)
			if err != nil {
				return err
			}
			categoryPF, err := reg.EnsureCategory()
			if err != nil {
				return err
			}
			// Clear() first: on this branch TS never loads the pack file
			// (validateCategoryPack only calls pack.load in the else arm,
			// PackFile.ts:196-205), so it registers the crawl into the
			// still-empty PackFile and saves exactly that. Entries of an
			// older category.pack beyond the crawl length — categories no
			// config references any more — do not survive, and an empty
			// crawl writes an empty index.
			categoryPF.Clear()
			for i, name := range categories {
				categoryPF.Register(i, name)
			}
			categoryPF.RefreshNames()
			if err := categoryPF.Save(); err != nil {
				return err
			}
			ClearFsCache()
		}
	}

	// category — server-only special. TS PackShared.ts:341-352.
	// Reads <srcDir>/pack/category.pack (already loaded by
	// EnsureCategory). NAI-199-D-TS-CODE-STALENESS-GATE drops TS's
	// second arm `shouldBuild('tools/pack/config', '.ts', dest)`.
	if ShouldBuildFile(
		filepath.Join(srcDir, "pack", "category.pack"),
		filepath.Join(serverOut, "category.dat"),
	) {
		if _, err := reg.EnsureCategory(); err != nil {
			return err
		}
		if err := packAndSaveCategoryDat(serverOut, reg.Category); err != nil {
			return err
		}
	}

	// frame_del — REMOVED at rev-244 (TS PackShared.ts:355-388 deleted at
	// 9aadcec4). The packer block was deleted from TS at commit 9aadcec4;
	// goscape mirrors that removal. Consumer check: no Go runtime code in
	// modules/ or cmd/ reads frame_del.dat; pkg/io/jagfile/jagfile.go:513
	// retains "frame_del.dat" in the known-name table for legacy decode
	// support (225-era caches), which is unrelated to the packer. The TS
	// runtime at 9aadcec4 likewise only retains it in Jagfile.ts:405 as a
	// decode-side name entry.

	// .enum — server-only, freshness-gated.
	if GetLatestModified(scriptsDir, ".enum") > 0 &&
		ShouldBuild(scriptsDir, ".enum", filepath.Join(serverOut, "enum.dat")) {
		enumPack, err := reg.EnsureEnum()
		if err != nil {
			return err
		}
		if err := packAndSaveEnum(srcDir, serverOut, enumPack, lk, constants, modelFlags); err != nil {
			return err
		}
	}

	// .inv — server-only, freshness-gated.
	if GetLatestModified(scriptsDir, ".inv") > 0 &&
		ShouldBuild(scriptsDir, ".inv", filepath.Join(serverOut, "inv.dat")) {
		if _, err := reg.EnsureObj(); err != nil {
			return err
		}
		if _, err := reg.EnsureInv(); err != nil {
			return err
		}
		if err := packAndSaveInv(srcDir, serverOut, reg.Inv, reg.Obj, constants, modelFlags); err != nil {
			return err
		}
	}

	// .mesanim — server-only, freshness-gated.
	if GetLatestModified(scriptsDir, ".mesanim") > 0 &&
		ShouldBuild(scriptsDir, ".mesanim", filepath.Join(serverOut, "mesanim.dat")) {
		if _, err := reg.EnsureSeq(); err != nil {
			return err
		}
		if _, err := reg.EnsureMesAnim(); err != nil {
			return err
		}
		if err := packAndSaveMesAnim(srcDir, serverOut, reg.MesAnim, reg.Seq, constants, modelFlags); err != nil {
			return err
		}
	}

	// .struct — server-only, freshness-gated.
	if GetLatestModified(scriptsDir, ".struct") > 0 &&
		ShouldBuild(scriptsDir, ".struct", filepath.Join(serverOut, "struct.dat")) {
		if _, err := reg.EnsureStruct(); err != nil {
			return err
		}
		if err := packAndSaveStruct(srcDir, serverOut, reg.Struct, paramTypes, lk, constants, modelFlags); err != nil {
			return err
		}
	}

	// .dbtable + .dbrow — paired server-only joint freshness-gated.
	// TS PackShared.ts:393-414 — joint shouldBuild gate, DbTableType.load
	// between packers. Goscape mirrors via mid-pipeline objtype.LoadDbTableTypes.
	if GetLatestModified(scriptsDir, ".dbrow") > 0 || GetLatestModified(scriptsDir, ".dbtable") > 0 {
		if ShouldBuild(scriptsDir, ".dbrow", filepath.Join(serverOut, "dbrow.dat")) ||
			ShouldBuild(scriptsDir, ".dbtable", filepath.Join(serverOut, "dbtable.dat")) {
			if _, err := reg.EnsureDbTable(); err != nil {
				return err
			}
			if err := packAndSaveDbTable(srcDir, serverOut, reg.DbTable, lk, constants, modelFlags); err != nil {
				return err
			}

			// Mid-pipeline DbTableType cache load — .dbrow needs to resolve
			// table=NAME → *DbTableType at pack time. Per
			// [[load_param_types_dir_arg]]: LoadDbTableTypes takes outDir
			// (parent of server/), NOT serverOut.
			dbtableTypes, err := objtype.LoadDbTableTypes(outDir)
			if err != nil {
				return fmt.Errorf("load dbtable types between dbtable/dbrow packers: %w", err)
			}

			if _, err := reg.EnsureDbRow(); err != nil {
				return err
			}
			if err := packAndSaveDbRow(srcDir, serverOut, reg.DbRow, reg.DbTable, dbtableTypes, lk, constants, modelFlags); err != nil {
				return err
			}
		}
	}

	// .seq — unconditional (NAI-196-D-UNCONDITIONAL-CLIENT-PACK).
	// TS PackShared.ts:454-475.
	if _, err := reg.EnsureSeq(); err != nil {
		return err
	}
	if _, err := reg.EnsureAnim(); err != nil {
		return err
	}
	if _, err := reg.EnsureObj(); err != nil {
		return err
	}
	if err := packAndSaveSeq(srcDir, serverOut, reg.Seq, reg.Anim, reg.Obj, constants, clientJag, modelFlags); err != nil {
		return err
	}

	// .loc — unconditional (NAI-196-D-UNCONDITIONAL-CLIENT-PACK).
	if _, err := reg.EnsureLoc(); err != nil {
		return err
	}
	if _, err := reg.EnsureModel(); err != nil {
		return err
	}
	if _, err := reg.EnsureCategory(); err != nil {
		return err
	}
	if _, err := reg.EnsureSeq(); err != nil {
		return err
	}
	if _, err := reg.EnsureTexture(); err != nil {
		return err
	}
	if _, err := reg.EnsureVarbit(); err != nil { // multivar
		return err
	}
	if _, err := reg.EnsureVarp(); err != nil { // multivar
		return err
	}
	if err := packAndSaveLoc(srcDir, serverOut, reg.Loc, reg.Model, reg.Category, reg.Seq, reg.Texture, reg.Varbit, reg.Varp, lk, paramTypes, constants, clientJag, modelFlags); err != nil {
		return err
	}

	// .flo — unconditional (NAI-196-D-UNCONDITIONAL-CLIENT-PACK).
	// TS PackShared.ts:500-521.
	if _, err := reg.EnsureFlo(); err != nil {
		return err
	}
	if _, err := reg.EnsureTexture(); err != nil {
		return err
	}
	if err := packAndSaveFlo(srcDir, serverOut, reg.Flo, reg.Texture, constants, clientJag, modelFlags); err != nil {
		return err
	}

	// .spotanim — unconditional (NAI-196-D-UNCONDITIONAL-CLIENT-PACK).
	// TS PackShared.ts:523-544.
	if _, err := reg.EnsureSpotAnim(); err != nil {
		return err
	}
	if _, err := reg.EnsureModel(); err != nil {
		return err
	}
	if _, err := reg.EnsureSeq(); err != nil {
		return err
	}
	if err := packAndSaveSpotAnim(srcDir, serverOut, reg.SpotAnim, reg.Model, reg.Seq, constants, clientJag, modelFlags); err != nil {
		return err
	}

	// .npc — unconditional (NAI-196-D-UNCONDITIONAL-CLIENT-PACK).
	if _, err := reg.EnsureNpc(); err != nil {
		return err
	}
	if _, err := reg.EnsureModel(); err != nil {
		return err
	}
	if _, err := reg.EnsureCategory(); err != nil {
		return err
	}
	if _, err := reg.EnsureSeq(); err != nil {
		return err
	}
	if _, err := reg.EnsureHunt(); err != nil {
		return err
	}
	if _, err := reg.EnsureVarbit(); err != nil { // multivar
		return err
	}
	if _, err := reg.EnsureVarp(); err != nil { // multivar
		return err
	}
	if err := packAndSaveNpc(srcDir, serverOut, reg.Npc, reg.Model, reg.Category, reg.Seq, reg.Hunt, reg.Varbit, reg.Varp, lk, paramTypes, constants, clientJag, modelFlags); err != nil {
		return err
	}

	// .obj — unconditional (NAI-196-D-UNCONDITIONAL-CLIENT-PACK).
	if _, err := reg.EnsureObj(); err != nil {
		return err
	}
	if _, err := reg.EnsureModel(); err != nil {
		return err
	}
	if _, err := reg.EnsureCategory(); err != nil {
		return err
	}
	if _, err := reg.EnsureSeq(); err != nil {
		return err
	}
	if err := packAndSaveObj(srcDir, serverOut, reg.Obj, reg.Model, reg.Category, reg.Seq, lk, paramTypes, constants, clientJag, modelFlags); err != nil {
		return err
	}

	// .idk — unconditional (NAI-196-D-UNCONDITIONAL-CLIENT-PACK).
	// TS PackShared.ts:592-613.
	if _, err := reg.EnsureIdk(); err != nil {
		return err
	}
	if _, err := reg.EnsureModel(); err != nil {
		return err
	}
	if err := packAndSaveIdk(srcDir, serverOut, reg.Idk, reg.Model, constants, clientJag, modelFlags); err != nil {
		return err
	}

	// .varp — unconditional (NAI-196-D-UNCONDITIONAL-CLIENT-PACK).
	if err := packAndSaveVarp(srcDir, serverOut, reg.Varp, constants, clientJag, modelFlags); err != nil {
		return err
	}

	// .varbit — unconditional (NAI-196-D-UNCONDITIONAL-CLIENT-PACK).
	// NEW at rev-254. TS PackShared.ts:618-640 @ 2e3bcf43.
	if err := packAndSaveVarbit(srcDir, serverOut, reg.Varbit, reg.Varp, constants, clientJag, modelFlags); err != nil {
		return err
	}

	// .hunt — server-only, freshness-gated.
	// TS PackShared.ts:638-645. Eight reference registries — largest
	// fan-out of any single config.
	if GetLatestModified(scriptsDir, ".hunt") > 0 &&
		ShouldBuild(scriptsDir, ".hunt", filepath.Join(serverOut, "hunt.dat")) {
		if _, err := reg.EnsureCategory(); err != nil {
			return err
		}
		if _, err := reg.EnsureHunt(); err != nil {
			return err
		}
		if _, err := reg.EnsureInv(); err != nil {
			return err
		}
		if _, err := reg.EnsureLoc(); err != nil {
			return err
		}
		if _, err := reg.EnsureNpc(); err != nil {
			return err
		}
		if _, err := reg.EnsureObj(); err != nil {
			return err
		}
		if _, err := reg.EnsureParam(); err != nil {
			return err
		}
		if err := packAndSaveHunt(srcDir, serverOut, reg.Hunt, reg.Category, reg.Inv, reg.Loc, reg.Npc, reg.Obj, reg.Param, reg.Varn, reg.Varp, constants, modelFlags); err != nil {
			return err
		}
	}

	// .varn — server-only, freshness-gated.
	if GetLatestModified(scriptsDir, ".varn") > 0 &&
		ShouldBuild(scriptsDir, ".varn", filepath.Join(serverOut, "varn.dat")) {
		if err := packAndSaveVarn(srcDir, serverOut, reg.Varn, constants, modelFlags); err != nil {
			return err
		}
	}

	// .vars — server-only, freshness-gated.
	if GetLatestModified(scriptsDir, ".vars") > 0 &&
		ShouldBuild(scriptsDir, ".vars", filepath.Join(serverOut, "vars.dat")) {
		if err := packAndSaveVars(srcDir, serverOut, reg.Vars, constants, modelFlags); err != nil {
			return err
		}
	}

	configPath := filepath.Join(clientOut, "config")
	if err := clientJag.Save(configPath); err != nil {
		return err
	}
	// TS PackShared.ts:641 @ 9aadcec4: cache.write(0, 2, fs.readFileSync('data/pack/client/config'))
	if cache != nil {
		data, err := os.ReadFile(configPath)
		if err != nil {
			return fmt.Errorf("read client/config for cache write: %w", err)
		}
		cache.Write(0, 2, data, 0)
	}
	return nil
}

// checkVarNameUniqueness is the var-domain conflict check of TS packConfigs
// (tools/pack/config/PackShared.ts:444-469 @ 1d25566c): one Set of names
// filled from VarpPack.names, VarbitPack.names, VarnPack.names and
// VarsPack.names in that order, throwing on the first name already in it.
//
// Each pack contributes its `names` — a Set — so a name listed under two ids
// of the SAME pack is one entry and no conflict; only a name shared between
// two packs is. The error is TS's text (lower-cased, as elsewhere in this
// package), with the two domains added.
//
// Names are visited in ascending id order. TS visits them in the order the
// pack file lists them, which is the same for any index the packer has
// saved (PackFile.save sorts by id).
func checkVarNameUniqueness(pfs ...*PackFile) error {
	seen := map[string]string{} // name → pack type that first declared it
	for _, pf := range pfs {
		for id := range pf.Max {
			name := pf.GetByID(id)
			if name == "" {
				continue
			}
			if prior, dup := seen[name]; dup {
				if prior == pf.Type {
					continue // the same pack's Set already holds it
				}
				return fmt.Errorf("non-unique var name found: %s (declared in %s and again in %s)", name, prior, pf.Type)
			}
			seen[name] = pf.Type
		}
	}
	return nil
}

// readAndValidate is the shared head of all 19 packAndSave* funcs:
// ReadTypedConfigs the .<ext> sources under srcDir, then
// syncConfigPackNames the result against pf. required and parse are
// forwarded verbatim to ReadTypedConfigs.
func readAndValidate(srcDir, ext string, required []string, parse ParseFn, c Constants, pf *PackFile, transmitted bool) (map[string][]ConfigLine, error) {
	cfgs, err := ReadTypedConfigs(srcDir, ext, required, parse, c)
	if err != nil {
		return nil, err
	}
	if err := syncConfigPackNames(srcDir, pf, cfgs, ext, transmitted); err != nil {
		return nil, err
	}
	return cfgs, nil
}

// saveTransmittedConfig is the shared tail of the nine transmitted
// packAndSave* funcs (flo, idk, loc, npc, obj, seq, spotanim, varp,
// varbit — see the transmitted set documented on syncConfigPackNames):
// check the client buffer against crc, save the server pack, then queue
// the client pack into clientJag.
//
// The check is TS readConfigs' tail (config/PackShared.ts:311-318 @ 1d25566c):
//
//	if (Environment.build.verify && validate && !validate(client.dat, server.dat)) {
//	    throw new Error(`${extension} checksum mismatch!\n...`);
//	}
//	saveClient(client.dat, client.idx);
//	saveServer(server.dat, server.idx);
//
// so a mismatch fails the pack before either side is saved.
//
// name is the lowercase file basename (e.g. "varp") used for
// serverOut/<name>.{dat,idx}, the clientJag entry names and, with a leading
// dot, the extension in the error. The CRC magic numbers and their TS line
// references live in the clientConfigCRC* const block above.
func saveTransmittedConfig(verify Verify, name, serverOut string, server, client *PackedData, clientJag *jagfile.Jagfile, crc int32) error {
	if err := VerifyChecksum(verify, "."+name, client.Dat.Data, crc); err != nil {
		return err
	}
	if err := server.Save(
		filepath.Join(serverOut, name+".dat"),
		filepath.Join(serverOut, name+".idx"),
	); err != nil {
		return err
	}
	clientJag.Write(name+".dat", client.Dat)
	clientJag.Write(name+".idx", client.Idx)
	return nil
}

func packAndSaveVarp(srcDir, serverOut string, pf *PackFile, c Constants, clientJag *jagfile.Jagfile, modelFlags []int) error {
	cfgs, err := readAndValidate(srcDir, ".varp", nil, parseVarpConfig, c, pf, true)
	if err != nil {
		return err
	}
	server, client, err := packVarpConfigs(cfgs, pf, modelFlags)
	if err != nil {
		return err
	}
	return saveTransmittedConfig(pf.Verify, "varp", serverOut, server, client, clientJag, clientConfigCRCVarp)
}

// packAndSaveVarbit reads .varbit sources, packs them, writes server
// .dat/.idx, and queues the client .dat/.idx into clientJag. NEW at
// rev-254.
//
// NAI-196-D-UNCONDITIONAL-CLIENT-PACK: this branch runs every
// PackConfigs invocation regardless of source freshness, matching the
// rebuildClient arm at TS PackShared.ts:618.
//
// Required properties ['basevar', 'startbit', 'endbit'] mirror the TS
// readConfigs call (PackShared.ts:622 @ 2e3bcf43) — varbit is the only
// client-jag config family with a non-empty requiredProperties list.
//
// TS source: tools/pack/config/PackShared.ts:618-640 +
// tools/pack/config/VarbitConfig.ts @ 2e3bcf43.
func packAndSaveVarbit(srcDir, serverOut string, pf, varpPack *PackFile, c Constants, clientJag *jagfile.Jagfile, modelFlags []int) error {
	cfgs, err := readAndValidate(srcDir, ".varbit",
		[]string{"basevar", "startbit", "endbit"},
		parseVarbitConfigFor(varpPack), c, pf, true)
	if err != nil {
		return err
	}
	server, client := packVarbitConfigs(cfgs, pf, modelFlags)
	return saveTransmittedConfig(pf.Verify, "varbit", serverOut, server, client, clientJag, clientConfigCRCVarbit)
}

func packAndSaveVarn(srcDir, serverOut string, pf *PackFile, c Constants, modelFlags []int) error {
	cfgs, err := readAndValidate(srcDir, ".varn", nil, parseVarnConfig, c, pf, false)
	if err != nil {
		return err
	}
	pd := packVarnConfigs(cfgs, pf, modelFlags)
	return pd.Save(filepath.Join(serverOut, "varn.dat"), filepath.Join(serverOut, "varn.idx"))
}

func packAndSaveVars(srcDir, serverOut string, pf *PackFile, c Constants, modelFlags []int) error {
	cfgs, err := readAndValidate(srcDir, ".vars", nil, parseVarsConfig, c, pf, false)
	if err != nil {
		return err
	}
	pd := packVarsConfigs(cfgs, pf, modelFlags)
	return pd.Save(filepath.Join(serverOut, "vars.dat"), filepath.Join(serverOut, "vars.idx"))
}

// loadParamLookups constructs the 13 typed-id PackFiles needed by
// lookupParamValue (the 14th, varpPF, is reused from the up-front
// var-domain trio). Called only when .param source is present so the
// cost is amortized for the no-source case.
//
// midi joins the set at the rev-254 pin (upstream 2dc4a811: ScriptVarType
// MIDI=77 resolves dbtable/dbrow/param values via MidiPack.getByName).
//
// NAI-194-D-PACKFILE-SINGLETONS: CLOSED. TS uses module-level
// EnumPack/ObjPack/etc., so a name registered anywhere is visible to every
// consumer. goscape used to construct these from srcDir per call, which
// snapshots each .pack file at construction time — harmless while the indexes
// always existed before packing, but wrong once the packer generates them
// mid-run: a lookup built earlier stays empty and cross-family references fail.
// The lookups now share the Registry's instances, which varpPF already did.
func loadParamLookups(reg *Registry) (*paramLookups, error) {
	varpPF, err := reg.EnsureVarp()
	if err != nil {
		return nil, fmt.Errorf("load varp pack: %w", err)
	}
	lk := &paramLookups{varpPF: varpPF}
	for _, t := range []struct {
		name   string
		ensure func() (*PackFile, error)
		dst    **PackFile
	}{
		{"enum", reg.EnsureEnum, &lk.enumPF},
		{"obj", reg.EnsureObj, &lk.objPF},
		{"loc", reg.EnsureLoc, &lk.locPF},
		{"interface", reg.EnsureInterface, &lk.interfacePF},
		{"struct", reg.EnsureStruct, &lk.structPF},
		{"category", reg.EnsureCategory, &lk.categoryPF},
		{"spotanim", reg.EnsureSpotAnim, &lk.spotanimPF},
		{"npc", reg.EnsureNpc, &lk.npcPF},
		{"inv", reg.EnsureInv, &lk.invPF},
		{"synth", reg.EnsureSynth, &lk.synthPF},
		{"seq", reg.EnsureSeq, &lk.seqPF},
		{"dbrow", reg.EnsureDbRow, &lk.dbrowPF},
		{"midi", reg.EnsureMidi, &lk.midiPF},
	} {
		pf, err := t.ensure()
		if err != nil {
			return nil, fmt.Errorf("load %s pack: %w", t.name, err)
		}
		*t.dst = pf
	}
	return lk, nil
}

// packAndSaveParam reads .param sources, packs them, and writes the
// server .dat/.idx. TS callback is server-only — the param branch is
// not added to the client jagfile (PackShared.ts:323 passes `() => {}`
// as the read-side callback).
//
// TS source: tools/pack/PackShared.ts (param branch of packConfigs).
func packAndSaveParam(srcDir, serverOut string, pf *PackFile, lk *paramLookups, c Constants, modelFlags []int) error {
	cfgs, err := readAndValidate(srcDir, ".param", nil, parseParamConfig, c, pf, false)
	if err != nil {
		return err
	}
	server, _, err := packParamConfigs(cfgs, pf, lk, modelFlags)
	if err != nil {
		return err
	}
	return server.Save(
		filepath.Join(serverOut, "param.dat"),
		filepath.Join(serverOut, "param.idx"),
	)
}

func packAndSaveEnum(srcDir, serverOut string, pf *PackFile, lk *paramLookups, c Constants, modelFlags []int) error {
	cfgs, err := readAndValidate(srcDir, ".enum", nil, parseEnumConfig, c, pf, false)
	if err != nil {
		return err
	}
	pd, err := packEnumConfigs(cfgs, pf, lk, modelFlags)
	if err != nil {
		return err
	}
	return pd.Save(filepath.Join(serverOut, "enum.dat"), filepath.Join(serverOut, "enum.idx"))
}

func packAndSaveInv(srcDir, serverOut string, pf, objPack *PackFile, c Constants, modelFlags []int) error {
	cfgs, err := readAndValidate(srcDir, ".inv", nil, parseInvConfigFor(objPack), c, pf, false)
	if err != nil {
		return err
	}
	pd, err := packInvConfigs(cfgs, pf, modelFlags)
	if err != nil {
		return err
	}
	return pd.Save(filepath.Join(serverOut, "inv.dat"), filepath.Join(serverOut, "inv.idx"))
}

func packAndSaveMesAnim(srcDir, serverOut string, pf, seqPack *PackFile, c Constants, modelFlags []int) error {
	cfgs, err := readAndValidate(srcDir, ".mesanim", nil, parseMesAnimConfigFor(seqPack), c, pf, false)
	if err != nil {
		return err
	}
	pd := packMesAnimConfigs(cfgs, pf, modelFlags)
	return pd.Save(filepath.Join(serverOut, "mesanim.dat"), filepath.Join(serverOut, "mesanim.idx"))
}

func packAndSaveStruct(srcDir, serverOut string, pf *PackFile, paramTypes *objtype.ParamTypeConfigs, lk *paramLookups, c Constants, modelFlags []int) error {
	cfgs, err := readAndValidate(srcDir, ".struct", nil, parseStructConfigFor(paramTypes, lk), c, pf, false)
	if err != nil {
		return err
	}
	pd := packStructConfigs(cfgs, pf, modelFlags)
	return pd.Save(filepath.Join(serverOut, "struct.dat"), filepath.Join(serverOut, "struct.idx"))
}

// packAndSaveLoc reads .loc sources, packs them, writes server
// .dat/.idx, and queues the client .dat/.idx into clientJag.
//
// NAI-196-D-UNCONDITIONAL-CLIENT-PACK: this branch runs every
// PackConfigs invocation regardless of source freshness, matching
// TS PackShared.ts:477 (rebuildClient=true ungates shouldBuild).
//
// TS source: tools/pack/config/LocConfig.ts:172-432.
func packAndSaveLoc(srcDir, serverOut string, locPack, modelPack, categoryPack, seqPack, texturePack, varbitPack, varpPack *PackFile, lk *paramLookups, paramTypes *objtype.ParamTypeConfigs, c Constants, clientJag *jagfile.Jagfile, modelFlags []int) error {
	parse := parseLocConfigFor(categoryPack, seqPack, texturePack, lk, paramTypes)
	cfgs, err := readAndValidate(srcDir, ".loc", nil, parse, c, locPack, true)
	if err != nil {
		return err
	}
	server, client, err := packLocConfigs(cfgs, locPack, modelPack, varbitPack, varpPack, modelFlags)
	if err != nil {
		return err
	}
	return saveTransmittedConfig(locPack.Verify, "loc", serverOut, server, client, clientJag, clientConfigCRCLoc)
}

// packAndSaveNpc reads .npc sources, packs them, writes server
// .dat/.idx, and queues the client .dat/.idx into clientJag.
//
// NAI-196-D-UNCONDITIONAL-CLIENT-PACK: this branch runs every
// PackConfigs invocation regardless of source freshness.
//
// TS source: tools/pack/config/NpcConfig.ts:265-509.
func packAndSaveNpc(srcDir, serverOut string, npcPack, modelPack, categoryPack, seqPack, huntPack, varbitPack, varpPack *PackFile, lk *paramLookups, paramTypes *objtype.ParamTypeConfigs, c Constants, clientJag *jagfile.Jagfile, modelFlags []int) error {
	parse := parseNpcConfigFor(modelPack, categoryPack, seqPack, huntPack, lk, paramTypes)
	cfgs, err := readAndValidate(srcDir, ".npc", nil, parse, c, npcPack, true)
	if err != nil {
		return err
	}
	server, client, err := packNpcConfigs(cfgs, npcPack, varbitPack, varpPack, modelFlags)
	if err != nil {
		return err
	}
	return saveTransmittedConfig(npcPack.Verify, "npc", serverOut, server, client, clientJag, clientConfigCRCNpc)
}

// packAndSaveObj reads .obj sources, packs them, writes server
// .dat/.idx, and queues the client .dat/.idx into clientJag.
//
// NAI-196-D-UNCONDITIONAL-CLIENT-PACK: this branch runs every
// PackConfigs invocation regardless of source freshness.
//
// TS source: tools/pack/config/ObjConfig.ts:196-440.
func packAndSaveObj(srcDir, serverOut string, objPack, modelPack, categoryPack, seqPack *PackFile, lk *paramLookups, paramTypes *objtype.ParamTypeConfigs, c Constants, clientJag *jagfile.Jagfile, modelFlags []int) error {
	parse := parseObjConfigFor(modelPack, categoryPack, seqPack, objPack, lk, paramTypes)
	cfgs, err := readAndValidate(srcDir, ".obj", nil, parse, c, objPack, true)
	if err != nil {
		return err
	}
	server, client, err := packObjConfigs(cfgs, objPack, modelFlags)
	if err != nil {
		return err
	}
	return saveTransmittedConfig(objPack.Verify, "obj", serverOut, server, client, clientJag, clientConfigCRCObj)
}

// packAndSaveSeq reads .seq sources, packs them, writes server
// .dat/.idx, and queues the client .dat/.idx into clientJag.
//
// NAI-196-D-UNCONDITIONAL-CLIENT-PACK: this branch runs every
// PackConfigs invocation regardless of source freshness, matching
// TS PackShared.ts:460 (rebuildClient=true ungates shouldBuild).
//
// TS source: tools/pack/config/SeqConfig.ts:121-208.
func packAndSaveSeq(srcDir, serverOut string, seqPack, animPack, objPack *PackFile, c Constants, clientJag *jagfile.Jagfile, modelFlags []int) error {
	parse := parseSeqConfigFor(animPack, objPack)
	cfgs, err := readAndValidate(srcDir, ".seq", nil, parse, c, seqPack, true)
	if err != nil {
		return err
	}
	server, client := packSeqConfigs(cfgs, seqPack, modelFlags)
	return saveTransmittedConfig(seqPack.Verify, "seq", serverOut, server, client, clientJag, clientConfigCRCSeq)
}

// packAndSaveFlo reads .flo sources, packs them, writes server
// .dat/.idx (which contain only per-id Next() boundaries — no opcode
// bytes), and queues the client .dat/.idx into clientJag.
//
// NAI-196-D-UNCONDITIONAL-CLIENT-PACK: unconditional.
//
// TS source: tools/pack/config/FloConfig.ts:63-104.
func packAndSaveFlo(srcDir, serverOut string, floPack, texturePack *PackFile, c Constants, clientJag *jagfile.Jagfile, modelFlags []int) error {
	parse := parseFloConfigFor(texturePack)
	cfgs, err := readAndValidate(srcDir, ".flo", nil, parse, c, floPack, true)
	if err != nil {
		return err
	}
	server, client := packFloConfigs(cfgs, floPack, modelFlags)
	return saveTransmittedConfig(floPack.Verify, "flo", serverOut, server, client, clientJag, clientConfigCRCFlo)
}

// packAndSaveSpotAnim reads .spotanim sources, packs them, writes
// server .dat/.idx, and queues the client .dat/.idx into clientJag.
//
// NAI-196-D-UNCONDITIONAL-CLIENT-PACK: unconditional.
//
// TS source: tools/pack/config/SpotAnimConfig.ts:92-152.
func packAndSaveSpotAnim(srcDir, serverOut string, spotanimPack, modelPack, seqPack *PackFile, c Constants, clientJag *jagfile.Jagfile, modelFlags []int) error {
	parse := parseSpotAnimConfigFor(modelPack, seqPack)
	cfgs, err := readAndValidate(srcDir, ".spotanim", nil, parse, c, spotanimPack, true)
	if err != nil {
		return err
	}
	server, client := packSpotAnimConfigs(cfgs, spotanimPack, modelFlags)
	return saveTransmittedConfig(spotanimPack.Verify, "spotanim", serverOut, server, client, clientJag, clientConfigCRCSpotAnim)
}

// packAndSaveDbTable reads .dbtable sources, packs them, and writes
// server .dat/.idx. Server-only — does NOT contribute to clientJag.
//
// TS source: tools/pack/config/DbTableConfig.ts:78-224.
func packAndSaveDbTable(srcDir, serverOut string, dbtablePack *PackFile, lk *paramLookups, c Constants, modelFlags []int) error {
	cfgs, err := readAndValidate(srcDir, ".dbtable", nil, parseDbTableConfig, c, dbtablePack, false)
	if err != nil {
		return err
	}
	pd, err := packDbTableConfigs(cfgs, dbtablePack, lk, modelFlags)
	if err != nil {
		return err
	}
	return pd.Save(filepath.Join(serverOut, "dbtable.dat"), filepath.Join(serverOut, "dbtable.idx"))
}

// packAndSaveDbRow reads .dbrow sources, packs them, and writes server
// .dat/.idx. Server-only. Consumes the *DbTableTypeConfigs loaded from
// the just-written dbtable.dat for schema lookup.
//
// TS source: tools/pack/config/DbRowConfig.ts:84-185.
func packAndSaveDbRow(srcDir, serverOut string, dbrowPack, dbtablePack *PackFile, dbtableTypes *objtype.DbTableTypeConfigs, lk *paramLookups, c Constants, modelFlags []int) error {
	parse := parseDbRowConfigFor(dbtablePack)
	cfgs, err := readAndValidate(srcDir, ".dbrow", nil, parse, c, dbrowPack, false)
	if err != nil {
		return err
	}
	pd, err := packDbRowConfigs(cfgs, dbrowPack, dbtableTypes, lk, modelFlags)
	if err != nil {
		return err
	}
	return pd.Save(filepath.Join(serverOut, "dbrow.dat"), filepath.Join(serverOut, "dbrow.idx"))
}

// packAndSaveHunt reads .hunt sources, packs them, and writes server
// .dat/.idx. Server-only — does NOT contribute to clientJag. Takes
// nine *PackFile parameters (eight reference registries + the Hunt
// pack itself); largest registry-dependency surface of any NAI-198
// config.
//
// TS source: tools/pack/config/HuntConfig.ts:383-545.
func packAndSaveHunt(srcDir, serverOut string, huntPack, categoryPack, invPack, locPack, npcPack, objPack, paramPack, varnPack, varpPack *PackFile, c Constants, modelFlags []int) error {
	parse := parseHuntConfigFor(categoryPack, invPack, locPack, npcPack, objPack, paramPack, varnPack, varpPack)
	cfgs, err := readAndValidate(srcDir, ".hunt", nil, parse, c, huntPack, false)
	if err != nil {
		return err
	}
	pd, err := packHuntConfigs(cfgs, huntPack, modelFlags)
	if err != nil {
		return err
	}
	return pd.Save(filepath.Join(serverOut, "hunt.dat"), filepath.Join(serverOut, "hunt.idx"))
}

// packAndSaveIdk reads .idk sources, packs them, writes server
// .dat/.idx, and queues the client .dat/.idx into clientJag.
//
// NAI-196-D-UNCONDITIONAL-CLIENT-PACK: unconditional.
//
// TS source: tools/pack/config/IdkConfig.ts:126-205.
func packAndSaveIdk(srcDir, serverOut string, idkPack, modelPack *PackFile, c Constants, clientJag *jagfile.Jagfile, modelFlags []int) error {
	parse := parseIdkConfigFor(modelPack)
	cfgs, err := readAndValidate(srcDir, ".idk", nil, parse, c, idkPack, true)
	if err != nil {
		return err
	}
	server, client := packIdkConfigs(cfgs, idkPack, modelFlags)
	return saveTransmittedConfig(idkPack.Verify, "idk", serverOut, server, client, clientJag, clientConfigCRCIdk)
}

// generateConfigPackIndexes validates every config family's pack index before
// any family is packed, as TS's revalidatePack does (PackFile.ts:311-364
// @ 1d25566c, called at the top of packAll), in its order.
//
// For the ten NON-TRANSMITTED families and the script index that means
// registering every name the sources define and writing the index back:
// Content gitignores these ("generated for the server only"), so a fresh clone
// has none of them. They cannot be filled in lazily as each family packs,
// because families reference each other across a fixed pack order: npc
// resolves `huntmode=` through the hunt index but packs before hunt, and struct
// resolves `param=` through the param index.
//
// For the nine TRANSMITTED families it is validateConfigPack's verify path:
// their ids are baked into the client cache and Content tracks those .pack
// files, so under `build.verify` a name without an id — or an id without a
// config — fails the pack here, ahead of every checksum, which is the error
// TS reports first. With `build.verify` off TS registers and saves them like
// the others (PackFile.ts:143-151, :184-186), up front for the same
// cross-reference reason.
//
// TS source: tools/pack/PackFile.ts:131-187 (validateConfigPack), :255-274
// (regenScriptPack) @ 1d25566c.
func generateConfigPackIndexes(srcDir string, reg *Registry) error {
	for _, f := range []struct {
		ext         string
		ensure      func() (*PackFile, error)
		transmitted bool
	}{
		{".dbrow", reg.EnsureDbRow, false},
		{".dbtable", reg.EnsureDbTable, false},
		{".enum", reg.EnsureEnum, false},
		{".flo", reg.EnsureFlo, true},
		{".hunt", reg.EnsureHunt, false},
		{".idk", reg.EnsureIdk, true},
		{".inv", reg.EnsureInv, false},
		{".loc", reg.EnsureLoc, true},
		{".mesanim", reg.EnsureMesAnim, false},
		{".npc", reg.EnsureNpc, true},
		{".obj", reg.EnsureObj, true},
		{".param", reg.EnsureParam, false},
		// Scripts keep their brackets: the compiler loads this index as its
		// "runescript" symbol table, and without it nothing compiles.
		{".rs2", reg.EnsureScript, false},
		{".seq", reg.EnsureSeq, true},
		{".spotanim", reg.EnsureSpotAnim, true},
		{".struct", reg.EnsureStruct, false},
		{".varp", reg.EnsureVarp, true},
		{".varn", reg.EnsureVarn, false},
		{".vars", reg.EnsureVars, false},
		{".varbit", reg.EnsureVarbit, true},
	} {
		pf, err := f.ensure()
		if err != nil {
			return err
		}
		if f.ext == ".rs2" {
			err = registerMissingNames(srcDir, pf, f.ext, true)
		} else {
			err = validateConfigPack(srcDir, pf, f.ext, f.transmitted, nil)
		}
		if err != nil {
			return err
		}
	}
	ClearFsCache()
	return nil
}

// RegenScriptPack brings pack/script.pack up to date with the scripts under
// srcDir: every `[trigger,name]` the sources define that the index does not
// list is given the next id, and the index is saved if anything was added.
// TS regenScriptPack (tools/pack/PackFile.ts:255-274 @ 1d25566c), which
// revalidatePack runs on every pack — the script compiler takes its ids from
// this file, and a script without one is silently left out of script.dat,
// calls to it compiled as -1.
//
// The pack does this inside generateConfigPackIndexes. It is exported for a
// compile that runs without a pack in front of it.
func RegenScriptPack(srcDir string, verify Verify) error {
	pf, err := NewPackRegistry(srcDir, verify).EnsureScript()
	if err != nil {
		return err
	}
	return registerMissingNames(srcDir, pf, ".rs2", true)
}

// registerMissingNames adds any config name absent from pf's index, assigning
// ids in crawl order, and persists the index when anything was added.
//
// Ordering matters: ids are written into the packed .dat files, so ranging a
// map here would make two packs of identical content differ.
func registerMissingNames(srcDir string, pf *PackFile, ext string, includeBrackets bool) error {
	names, err := CrawlConfigNames(srcDir, ext, includeBrackets, pf.Verify)
	if err != nil {
		return err
	}
	return registerNames(pf, names)
}

func registerNames(pf *PackFile, names []string) error {
	added := false
	for _, name := range names {
		if _, ok := pf.Names[name]; ok {
			continue
		}
		pf.Add(name)
		added = true
	}
	if !added {
		return nil
	}
	return pf.Save()
}

// validateConfigPack ports validateConfigPack (tools/pack/PackFile.ts:131-187
// @ 1d25566c) for one config family, under pf.Verify.
//
// A server-only family registers every name it does not know and saves its
// index. A TRANSMITTED family (flo, idk, loc, npc, obj, seq, spotanim, varp,
// varbit — the `true` registrations at PackFile.ts:285-305) does that only
// with `build.verify` off. With it on:
//
//   - a config with no id line fails the pack, naming every such config
//     (PackFile.ts:153-174; `cert_*` names are the obj packer's own);
//   - a name in the .pack file that no source defines fails the pack
//     (PackFile.ts:176-182).
//
// configNames is the set of names the sources define, for the second check;
// nil means the crawl's own result, which is what TS uses.
func validateConfigPack(srcDir string, pf *PackFile, ext string, transmitted bool, configNames map[string]struct{}) error {
	names, err := CrawlConfigNames(srcDir, ext, false, pf.Verify)
	if err != nil {
		return err
	}
	if !transmitted || !pf.Verify.Build() {
		return registerNames(pf, names)
	}
	var missing []string
	for _, name := range names {
		if strings.HasPrefix(name, "cert_") {
			continue
		}
		if _, ok := pf.Names[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return missingIDs(pf, missing)
	}
	if configNames == nil {
		configNames = make(map[string]struct{}, len(names))
		for _, name := range names {
			configNames[name] = struct{}{}
		}
	}
	return ValidateConfigPackNames(pf, configNames, ext)
}

// syncConfigPackNames is validateConfigPack at the point a family is packed,
// with the names ReadTypedConfigs just parsed as the config-name set.
// Normally a no-op: generateConfigPackIndexes ran ahead of packing. Kept so a
// caller reaching this seam directly still validates (or self-heals).
func syncConfigPackNames(srcDir string, pf *PackFile, cfgs map[string][]ConfigLine, ext string, transmitted bool) error {
	configNames := make(map[string]struct{}, len(cfgs))
	for name := range cfgs {
		configNames[name] = struct{}{}
	}
	return validateConfigPack(srcDir, pf, ext, transmitted, configNames)
}
