// Package compiler — extended in NAI-202 to host BuildSymbols and its
// supporting helpers. NAI-200 introduced TypeInfo + Load family.
// NAI-202 introduces the runServerCompiler driver port that consumes
// them.
package compiler

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/script"
)

// loadCompilerConstants walks scriptsDir recursively for *.constant
// files and returns a flat map of constant name → raw textual value.
// Mirrors TS Compiler.ts:149-171 @ 1d25566c.
//
// NAI-202-D-CONSTANT-LOOSE-PARSER: this is goscape's second .constant
// parser. TS has two semantically different parsers — PackShared.ts:322
// is strict (dedup-error, no quote-strip, exactly one '=');
// Compiler.ts:149 is loose (last-writer-wins, surrounding-quote strip,
// drop-past-second '='). Goscape mirrors that two-parser shape rather
// than collapsing them.
//
// Missing scriptsDir → empty map, nil error.
func loadCompilerConstants(scriptsDir string) (map[string]string, error) {
	m := map[string]string{}
	err := forEachCompilerConstant(scriptsDir, func(name, value string) {
		m[name] = value // last writer wins; no dedup error
	})
	if err != nil {
		return nil, err
	}
	return m, nil
}

// forEachCompilerConstant calls fn for every constant declaration under
// scriptsDir, in file order then line order.
//
// The files are read with pack.LoadDirExtFull, as TS does
// (Compiler.ts:150 loadDirExtFull → Parse.ts loadFileFull): each line is
// trimmed, `//` and `/* */` comments are stripped — also when they follow
// a value on the same line — and lines left empty are dropped. This
// loader used to read the raw lines, so `^x = 5 /* five */` had the value
// "5 /* five */" and an indented or whitespace-only line was an error.
//
// Per remaining line (TS-faithful, in order):
//   - split on "=", take first segment as name, second as value;
//     anything past the second "=" is discarded
//   - trim name and value
//   - if name starts with "^", strip the leading "^"
//   - if value starts AND ends with `"`, strip both
//
// A line with no "=" returns an error naming the file and the line — TS
// throws on the parts[1] undefined access.
func forEachCompilerConstant(scriptsDir string, fn func(name, value string)) error {
	info, err := os.Stat(scriptsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat %s: %w", scriptsDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: not a directory", scriptsDir)
	}

	var lineErr error
	err = pack.LoadDirExtFull(scriptsDir, ".constant", func(lines []string, file string) {
		if lineErr != nil {
			return
		}
		for _, line := range lines {
			if len(line) == 0 || strings.HasPrefix(line, "//") {
				continue
			}
			parts := strings.Split(line, "=")
			if len(parts) < 2 {
				lineErr = fmt.Errorf("%s: line missing '=': %q", file, line)
				return
			}
			name := strings.TrimPrefix(strings.TrimSpace(parts[0]), "^")
			value := strings.TrimSpace(parts[1])
			if len(value) >= 2 && strings.HasPrefix(value, "\"") && strings.HasSuffix(value, "\"") {
				value = value[1 : len(value)-1]
			}
			fn(name, value)
		}
	})
	if err != nil {
		return err
	}
	return lineErr
}

// populateCommandInfo populates the command TypeInfo with one entry per
// ScriptOpcodeMap key plus pointer-flag enrichments from
// ScriptOpcodePointers. Wraps populateCommandInfoFrom with the package
// globals; the seam exists so tests can pass synthetic data.
func populateCommandInfo(info *TypeInfo) {
	populateCommandInfoFrom(info, script.ScriptOpcodeMap, script.ScriptOpcodePointers)
}

// populateCommandInfoFrom is the testable seam under populateCommandInfo.
// Mirrors TS Compiler.ts:110-150 (allCommands sort + commandInfo build).
//
// Engine-TS 8139461a fixed a one-line bug at Compiler.ts:144: the corrupt2 arm
// was written to commandInfo.corrupt[opcode], overwriting the corrupt arm
// assigned one line above, instead of to commandInfo.corrupt2[opcode].
// goscape had faithfully reproduced the bug (info.Corrupt2 was never
// populated); it now follows the fix, so an opcode with distinct corrupt and
// corrupt2 pointer sets reports both.
func populateCommandInfoFrom(
	info *TypeInfo,
	opmap map[string]script.Opcode,
	pointers map[script.Opcode]script.Pointers,
) {
	type entry struct {
		name   string
		opcode script.Opcode
	}
	entries := make([]entry, 0, len(opmap))
	for n, op := range opmap {
		entries = append(entries, entry{n, op})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].opcode < entries[j].opcode
	})

	for _, e := range entries {
		op := int(e.opcode)
		info.Add(op, strings.ToLower(e.name), true)

		ptrs, hasPtrs := pointers[e.opcode]
		if !hasPtrs {
			continue
		}

		if len(ptrs.Require) > 0 {
			info.Require[op] = strings.Join(ptrs.Require, ",")
			if len(ptrs.Require2) > 0 {
				info.Require2[op] = strings.Join(ptrs.Require2, ",")
			}
		}

		if len(ptrs.Set) > 0 {
			if ptrs.Conditional {
				info.Conditional[op] = true
			}
			info.Set[op] = strings.Join(ptrs.Set, ",")
			if len(ptrs.Set2) > 0 {
				info.Set2[op] = strings.Join(ptrs.Set2, ",")
			}
		}

		if len(ptrs.Corrupt) > 0 {
			info.Corrupt[op] = strings.Join(ptrs.Corrupt, ",")
			if len(ptrs.Corrupt2) > 0 {
				info.Corrupt2[op] = strings.Join(ptrs.Corrupt2, ",")
			}
		}
	}
}

// scriptVarTypeName returns the TS-style name for a ScriptVarType code.
// Mirrors TS ScriptVarType.getType (ScriptVarType.ts:85-170). Unexported;
// used internally by the varp/varn/vars enrichment passes (NAI-202).
//
// Why not method on each VarPlayerType/VarNpcType/VarSharedType:
// goscape's existing objtype.ParamType.GetType() (paramtype.go:105) is
// the only entity that has this method. Adding three more parallel
// methods scatters identical switch statements across four files.
// Centralizing here is the cheaper maintenance posture.
func scriptVarTypeName(t objtype.ScriptVarType) string {
	switch t {
	case objtype.ScriptVarTypeInt:
		return "int"
	case objtype.ScriptVarTypeString:
		return "string"
	case objtype.ScriptVarTypeEnum:
		return "enum"
	case objtype.ScriptVarTypeObj:
		return "obj"
	case objtype.ScriptVarTypeLoc:
		return "loc"
	case objtype.ScriptVarTypeComponent:
		return "component"
	case objtype.ScriptVarTypeNamedObj:
		return "namedobj"
	case objtype.ScriptVarTypeStruct:
		return "struct"
	case objtype.ScriptVarTypeBoolean:
		return "boolean"
	case objtype.ScriptVarTypeCoord:
		return "coord"
	case objtype.ScriptVarTypeCategory:
		return "category"
	case objtype.ScriptVarTypeSpotanim:
		return "spotanim"
	case objtype.ScriptVarTypeNPC:
		return "npc"
	case objtype.ScriptVarTypeInv:
		return "inv"
	case objtype.ScriptVarTypeSynth:
		return "synth"
	case objtype.ScriptVarTypeSeq:
		return "seq"
	case objtype.ScriptVarTypeStat:
		return "stat"
	case objtype.ScriptVarTypeInterface:
		return "interface"
	// pack-media-compiler-1: TS ScriptVarType.getType (Engine-TS/src/cache/
	// config/ScriptVarType.ts:64-79) covers these 7 cases too. goscape's
	// switch pre-fix omitted them, so any compiler symbol whose declared
	// type was autoint / varp / player_uid / npc_uid / npc_stat / idkit /
	// dbrow emitted the literal "unknown" string — affecting symbol-table
	// rendering and downstream tooling that round-trips the name.
	case objtype.ScriptVarTypeAutoInt:
		return "autoint"
	case objtype.ScriptVarTypeVarp:
		return "varp"
	case objtype.ScriptVarTypePlayerUid:
		return "player_uid"
	case objtype.ScriptVarTypeNpcUid:
		return "npc_uid"
	case objtype.ScriptVarTypeNpcStat:
		return "npc_stat"
	case objtype.ScriptVarTypeIdkit:
		return "idkit"
	case objtype.ScriptVarTypeDbrow:
		return "dbrow"
	case objtype.ScriptVarTypeMidi:
		// 254 (2dc4a811): midi column type — ScriptVarType.getType
		// 'midi' case. Same omission class as pack-media-compiler-1.
		return "midi"
	default:
		return "unknown"
	}
}

// populateDbColumns synthesizes the dbcolumn TypeInfo from DbTableType
// column metadata. Mirrors TS Compiler.ts:275-297.
//
// Bitfield-encoded column ids:
//   - primary id  = (table.ID & 0xffff) << 12 | (column & 0x7f) << 4
//   - tuple id    = primary | ((tuple + 1) & 0xf)     // only if len(types) > 1
//
// .Add is called with updateMax=false on all entries — dbcolumn.Max
// stays at -1 (matching TS Compiler.ts:286,292 third arg).
//
// .VarType[primary] is the comma-joined list of all type names.
// .VarType[tuple_n] is the single tuple type name.
//
// Skips: nil table entries; columns whose Types[col] is nil.
func populateDbColumns(info *TypeInfo, tables *objtype.DbTableTypeConfigs) {
	if tables == nil {
		return
	}
	for _, table := range tables.Configs {
		if table == nil {
			continue
		}
		for column, types := range table.Types {
			if types == nil {
				continue
			}
			primary := int(((table.ID & 0xffff) << 12) | ((column & 0x7f) << 4))

			typeNames := make([]string, len(types))
			for i, t := range types {
				typeNames[i] = scriptVarTypeName(t)
			}
			columnName := ""
			if column < len(table.ColumnNames) {
				columnName = table.ColumnNames[column]
			}
			primaryLabel := fmt.Sprintf("%s:%s", table.DebugName, columnName)
			info.Add(primary, primaryLabel, false)
			info.VarType[primary] = strings.Join(typeNames, ",")

			if len(types) > 1 {
				for tuple := range types {
					tupleID := primary | ((tuple + 1) & 0xf)
					tupleLabel := fmt.Sprintf("%s:%s:%d", table.DebugName, columnName, tuple)
					info.Add(tupleID, tupleLabel, false)
					info.VarType[tupleID] = typeNames[tuple]
				}
			}
		}
	}
}

// enrichWriteinvInfo populates writeinv.Protect[id] from
// InvType.Protect for every id present in writeinv.Map. Mirrors TS
// Compiler.ts:203-212.
func enrichWriteinvInfo(info *TypeInfo, configs *objtype.InvTypeConfigs) {
	if configs == nil {
		return
	}
	for id := 0; id <= info.Max; id++ {
		if _, ok := info.Map[id]; !ok {
			continue
		}
		if id < 0 || id >= len(configs.Configs) {
			continue
		}
		inv := configs.Configs[id]
		if inv == nil {
			continue
		}
		info.Protect[id] = inv.Protect
	}
}

// enrichVarpInfo populates varp.VarType and varp.Protect from
// VarPlayerType fields. Mirrors TS Compiler.ts:234-243.
func enrichVarpInfo(info *TypeInfo, configs *objtype.VarpTypeConfigs) {
	if configs == nil {
		return
	}
	for id := 0; id <= info.Max; id++ {
		if _, ok := info.Map[id]; !ok {
			continue
		}
		if id < 0 || id >= len(configs.Configs) {
			continue
		}
		varp := configs.Configs[id]
		if varp == nil {
			continue
		}
		info.VarType[id] = scriptVarTypeName(varp.Type)
		info.Protect[id] = varp.Protect
	}
}

// enrichVarbitInfo populates varbit.VarType and varbit.Protect from the
// BASE VAR's VarPlayerType fields — a varbit inherits both its script
// var type and its protect flag from the varp it overlays. NEW at
// rev-254. Mirrors TS Compiler.ts:240-250 @ 2e3bcf43:
//
//	const varbit = VarBitType.get(id);
//	const basevar = VarPlayerType.get(varbit.basevar);
//	varbitInfo.vartype[id] = ScriptVarType.getType(basevar.type);
//	varbitInfo.protect[id] = basevar.protect;
//
// Go adds nil/bounds guards where TS would throw on an undefined
// basevar (defensive; varbit.pack entries always have basevar set via
// the readConfigs requiredProperties check).
func enrichVarbitInfo(info *TypeInfo, varbits *objtype.VarBitTypeConfigs, varps *objtype.VarpTypeConfigs) {
	if varbits == nil || varps == nil {
		return
	}
	for id := 0; id <= info.Max; id++ {
		if _, ok := info.Map[id]; !ok {
			continue
		}
		varbit := varbits.Get(id)
		if varbit == nil {
			continue
		}
		if varbit.Basevar < 0 || varbit.Basevar >= len(varps.Configs) {
			continue
		}
		basevar := varps.Configs[varbit.Basevar]
		if basevar == nil {
			continue
		}
		info.VarType[id] = scriptVarTypeName(basevar.Type)
		info.Protect[id] = basevar.Protect
	}
}

// enrichVarnInfo populates varn.VarType from VarNpcType.Type.
//
// NEW semantics (CompilerSymbols.ts:167-178 @ Engine-TS@9aadcec4):
// iterates info.Map (varn pack entries), enriching only ids present in
// varn.pack. This matches the NEW CompilerSymbols.ts which iterates
// `varns` (the varn.pack slice) directly.
//
// DEVIATION from OLD Compiler.ts:245-253 (Engine-TS@e1dea19f):
// OLD had a typo at line 247 — the loop guard read `varpInfo.map[id]`
// instead of `varnInfo.map[id]`, meaning varn ids without a varp at the
// same id were silently skipped, and varp-only ids could incorrectly
// receive a vartype write. NEW CompilerSymbols.ts fixes this by iterating
// varn entries directly. Go is updated to NEW semantics here so the
// in-memory compiler symbol table agrees with what the jar sees via
// varn.sym.
//
// rev244-b6-cs-delta3: enrichVarnInfo updated from OLD to NEW semantics.
func enrichVarnInfo(info *TypeInfo, configs *objtype.VarnTypeConfigs) {
	if configs == nil {
		return
	}
	for id := 0; id <= info.Max; id++ {
		if _, ok := info.Map[id]; !ok {
			continue
		}
		if id < 0 || id >= len(configs.Configs) {
			continue
		}
		varn := configs.Configs[id]
		if varn == nil {
			continue
		}
		info.VarType[id] = scriptVarTypeName(varn.Type)
	}
}

// enrichVarsInfo populates vars.VarType from VarSharedType.Type. Mirrors
// TS Compiler.ts:255-263.
func enrichVarsInfo(info *TypeInfo, configs *objtype.VarsTypeConfigs) {
	if configs == nil {
		return
	}
	for id := 0; id <= info.Max; id++ {
		if _, ok := info.Map[id]; !ok {
			continue
		}
		if id < 0 || id >= len(configs.Configs) {
			continue
		}
		vars := configs.Configs[id]
		if vars == nil {
			continue
		}
		info.VarType[id] = scriptVarTypeName(vars.Type)
	}
}

// enrichParamInfo populates param.VarType from ParamType.GetType(). Mirrors
// TS Compiler.ts:265-273. Uses ParamType's existing instance method
// rather than scriptVarTypeName — they share the same switch but the
// method is already exported.
func enrichParamInfo(info *TypeInfo, configs *objtype.ParamTypeConfigs) {
	if configs == nil {
		return
	}
	for id := 0; id <= info.Max; id++ {
		if _, ok := info.Map[id]; !ok {
			continue
		}
		if id < 0 || id >= len(configs.Configs) {
			continue
		}
		param := configs.Configs[id]
		if param == nil {
			continue
		}
		info.VarType[id] = param.GetType()
	}
}

// configLoaders bundles the entity-type configurations consumed by the
// enrichment passes. Unexported — internal seam for testability so
// buildSymbolsCore can be exercised with synthetic in-memory configs
// instead of binary .dat/.idx fixtures.
type configLoaders struct {
	inv     *objtype.InvTypeConfigs
	comp    *objtype.ComponentTypeConfigs
	varp    *objtype.VarpTypeConfigs
	varbit  *objtype.VarBitTypeConfigs
	varn    *objtype.VarnTypeConfigs
	varsCfg *objtype.VarsTypeConfigs
	param   *objtype.ParamTypeConfigs
	dbtable *objtype.DbTableTypeConfigs
}

// emptyConfigLoaders returns a *configLoaders with every field set to an
// empty (but non-nil) Configs slice — exercises the
// inclusive-<=Max-with-presence-guard pattern for the case where no
// entity-type data is available.
func emptyConfigLoaders() *configLoaders {
	return &configLoaders{
		inv:     &objtype.InvTypeConfigs{Configs: []*objtype.InvType{}},
		comp:    &objtype.ComponentTypeConfigs{Configs: []*objtype.ComponentType{}},
		varp:    &objtype.VarpTypeConfigs{Configs: []*objtype.VarPlayerType{}},
		varbit:  &objtype.VarBitTypeConfigs{Configs: []*objtype.VarBitType{}},
		varn:    &objtype.VarnTypeConfigs{Configs: []*objtype.VarNpcType{}},
		varsCfg: &objtype.VarsTypeConfigs{Configs: []*objtype.VarSharedType{}},
		param:   &objtype.ParamTypeConfigs{Configs: []*objtype.ParamType{}},
		dbtable: &objtype.DbTableTypeConfigs{Configs: []*objtype.DbTableType{}},
	}
}

// loadConfigs reads the 8 entity-type configurations from dataPackDir.
// Mirrors the cluster of TS .load() calls at Compiler.ts:202, 213, 229,
// 240, 252, 262, 272, 282 @ 2e3bcf43 (varbit joined at rev-254).
func loadConfigs(dataPackDir string) (*configLoaders, error) {
	inv, err := objtype.LoadInvTypes(dataPackDir)
	if err != nil {
		return nil, fmt.Errorf("LoadInvTypes: %w", err)
	}
	comp, err := objtype.LoadComponentTypes(dataPackDir)
	if err != nil {
		return nil, fmt.Errorf("LoadComponentTypes: %w", err)
	}
	varp, err := objtype.LoadVarpTypes(dataPackDir)
	if err != nil {
		return nil, fmt.Errorf("LoadVarpTypes: %w", err)
	}
	varbit, err := objtype.LoadVarBitTypes(dataPackDir)
	if err != nil {
		return nil, fmt.Errorf("LoadVarBitTypes: %w", err)
	}
	varn, err := objtype.LoadVarnTypes(dataPackDir)
	if err != nil {
		return nil, fmt.Errorf("LoadVarnTypes: %w", err)
	}
	varsCfg, err := objtype.LoadVarsTypes(dataPackDir)
	if err != nil {
		return nil, fmt.Errorf("LoadVarsTypes: %w", err)
	}
	param, err := objtype.LoadParamTypes(dataPackDir)
	if err != nil {
		return nil, fmt.Errorf("LoadParamTypes: %w", err)
	}
	dbtable, err := objtype.LoadDbTableTypes(dataPackDir)
	if err != nil {
		return nil, fmt.Errorf("LoadDbTableTypes: %w", err)
	}
	return &configLoaders{
		inv: inv, comp: comp, varp: varp, varbit: varbit, varn: varn,
		varsCfg: varsCfg, param: param, dbtable: dbtable,
	}, nil
}

// BuildSymbols ports TS runServerCompiler (Compiler.ts:109-329) up to —
// but not including — the final CompileServerScript({symbols}) call,
// which is deferred to NAI-203+.
//
// srcDir: path containing scripts/ and pack/ subdirs.
// dataPackDir: path containing client/ and server/ subdirs with cache
// .dat/.idx for InvType, Component, VarP, VarBit, VarN, VarS, Param,
// DbTableType.
//
// Returns the 34-key symbol-category dict the bytecode compiler's
// typechecker consumes. Categories match TS Compiler.ts:337-376
// @ 2e3bcf43 ("varbit" joined at rev-254; "midi" from pack/midi.pack,
// Compiler.ts:199+368, joined at T23 when the 254 full-tree gate hit
// unresolved midi_song() symbols in tutorial scripts).
func BuildSymbols(srcDir, dataPackDir string) (map[string]*TypeInfo, error) {
	loaders, err := loadConfigs(dataPackDir)
	if err != nil {
		return nil, fmt.Errorf("BuildSymbols: %w", err)
	}
	return buildSymbolsCore(srcDir, loaders)
}

// buildSymbolsCore is the testable seam under BuildSymbols. Takes
// pre-loaded *configLoaders so unit tests can construct synthetic
// configs without writing binary cache fixtures.
func buildSymbolsCore(srcDir string, loaders *configLoaders) (map[string]*TypeInfo, error) {
	packDir := filepath.Join(srcDir, "pack")
	scriptsDir := filepath.Join(srcDir, "scripts")

	// 1. commandInfo from ScriptOpcodeMap + ScriptOpcodePointers.
	commandInfo := newTypeInfo()
	populateCommandInfo(commandInfo)

	// 2. constantInfo from <srcDir>/scripts/**/*.constant.
	constants, err := loadCompilerConstants(scriptsDir)
	if err != nil {
		return nil, fmt.Errorf("BuildSymbols: constants: %w", err)
	}
	constantInfo := LoadRecords(constants, false)

	// 3. 23 .pack file Loads (varbit joined at rev-254).
	var loadErr error
	loadOrFail := func(packType string) *TypeInfo {
		p := filepath.Join(packDir, packType+".pack")
		info, lerr := Load(p)
		if lerr != nil && loadErr == nil {
			loadErr = fmt.Errorf("Load(%s): %w", packType, lerr)
		}
		return info
	}
	npcInfo := loadOrFail("npc")
	objInfo := loadOrFail("obj")
	invInfo := loadOrFail("inv")
	seqInfo := loadOrFail("seq")
	idkInfo := loadOrFail("idk")
	spotanimInfo := loadOrFail("spotanim")
	locInfo := loadOrFail("loc")
	componentInfo := loadOrFail("interface")
	interfaceInfo := newTypeInfo() // synthesized below
	overlayInfo := newTypeInfo()   // synthesized below
	varpInfo := loadOrFail("varp")
	varbitInfo := loadOrFail("varbit")
	varnInfo := loadOrFail("varn")
	varsInfo := loadOrFail("vars")
	paramInfo := loadOrFail("param")
	structInfo := loadOrFail("struct")
	enumInfo := loadOrFail("enum")
	huntInfo := loadOrFail("hunt")
	mesanimInfo := loadOrFail("mesanim")
	synthInfo := loadOrFail("synth")
	categoryInfo := loadOrFail("category")
	runescriptInfo := loadOrFail("script") // script.pack → "runescript" symbol key
	dbtableInfo := loadOrFail("dbtable")
	dbcolumnInfo := newTypeInfo() // synthesized below
	dbrowInfo := loadOrFail("dbrow")
	// TS Compiler.ts:199 @ 2e3bcf43: midiInfo from pack/midi.pack — plain
	// load, no enrichment (feeds midi_song()/midi_jingle() string symbols).
	midiInfo := loadOrFail("midi")
	// TS Compiler.ts:204 re-loads inv.pack for writeinv (separate
	// TypeInfo with its own .Protect map enriched below).
	writeinvInfo := loadOrFail("inv")
	if loadErr != nil {
		return nil, fmt.Errorf("BuildSymbols: %w", loadErr)
	}

	// 4. writeinv (InvType.Protect).
	enrichWriteinvInfo(writeinvInfo, loaders.inv)

	// 5. interface / overlayinterface (Component.ComName + Component.Overlay).
	populateInterfaceOverlay(componentInfo, interfaceInfo, overlayInfo, loaders.comp)

	// 6. varp/varbit/varn/vars/param vartype + protect enrichments.
	enrichVarpInfo(varpInfo, loaders.varp)
	enrichVarbitInfo(varbitInfo, loaders.varbit, loaders.varp)
	enrichVarnInfo(varnInfo, loaders.varn)
	enrichVarsInfo(varsInfo, loaders.varsCfg)
	enrichParamInfo(paramInfo, loaders.param)

	// 7. dbcolumn synth.
	populateDbColumns(dbcolumnInfo, loaders.dbtable)

	// 8. stat / npc_stat / npc_mode via LoadMap valueAsKey=true.
	statInfo := LoadMap(objtype.PlayerStatMap, true)
	npcStatInfo := LoadMap(objtype.NpcStatMap, true)
	npcModeInfo := LoadMap(objtype.NpcModeMap, true)

	// 9. fontmetrics / locshape (static LoadArray).
	fontmetricsInfo := LoadArray([]string{"p11_full", "p12_full", "b12_full", "q8_full"})
	locshapeInfo := LoadArray([]string{
		"wall_straight", "wall_diagonalcorner", "wall_l", "wall_squarecorner",
		"walldecor_straight_nooffset", "walldecor_straight_offset",
		"walldecor_diagonal_offset", "walldecor_diagonal_nooffset",
		"walldecor_diagonal_both", "wall_diagonal",
		"centrepiece_straight", "centrepiece_diagonal",
		"roof_straight", "roof_diagonal_with_roofedge", "roof_diagonal",
		"roof_l_concave", "roof_l_convex", "roof_flat",
		"roofedge_straight", "roofedge_diagonalcorner", "roofedge_l",
		"roofedge_squarecorner",
		"grounddecor",
	})

	// 10. Assemble the 34-key dict, mirroring TS Compiler.ts:337-376
	// @ 2e3bcf43 order (incl. the "midi" key, Compiler.ts:368).
	symbols := map[string]*TypeInfo{
		"command":          commandInfo,
		"constant":         constantInfo,
		"npc":              npcInfo,
		"obj":              objInfo,
		"inv":              invInfo,
		"writeinv":         writeinvInfo,
		"seq":              seqInfo,
		"idk":              idkInfo,
		"spotanim":         spotanimInfo,
		"loc":              locInfo,
		"component":        componentInfo,
		"interface":        interfaceInfo,
		"overlayinterface": overlayInfo,
		"varp":             varpInfo,
		"varbit":           varbitInfo,
		"varn":             varnInfo,
		"vars":             varsInfo,
		"param":            paramInfo,
		"struct":           structInfo,
		"enum":             enumInfo,
		"hunt":             huntInfo,
		"mesanim":          mesanimInfo,
		"synth":            synthInfo,
		"category":         categoryInfo,
		"runescript":       runescriptInfo,
		"dbtable":          dbtableInfo,
		"dbcolumn":         dbcolumnInfo,
		"dbrow":            dbrowInfo,
		"midi":             midiInfo,
		"stat":             statInfo,
		"npc_stat":         npcStatInfo,
		"npc_mode":         npcModeInfo,
		"fontmetrics":      fontmetricsInfo,
		"locshape":         locshapeInfo,
	}

	return symbols, nil
}

// populateInterfaceOverlay derives the `interface` and `overlayinterface`
// TypeInfos from componentInfo (loaded from interface.pack) enriched
// with Component.ComName / Component.Overlay from the cache loader, as
// tools/pack/Compiler.ts:213-227 @ Engine-TS@1d25566c does:
//
//	const com = Component.get(id);
//	const name = com.comName || componentInfo.map[id];
//	interfaceInfo.add(id, name);
//	if (com.overlay) {
//	    overlayInfo.add(id, name);
//	}
//
// EVERY entry of interface.pack is an `interface` symbol, the `a:b` names of
// components included; the overlays are `overlayinterface` symbols as well.
// goscape used to leave the `a:b` names out of `interface` (the three-way
// split of a tools/pack/CompilerSymbols.ts that this pin does not have), so
// a component name was refused where an interface is wanted —
// `def_interface $v = inventory:inv;`, `~u(inventory:inv)` for an interface
// parameter, `if ($interface = inventory:inv)` — which the reference
// compiles (RUN, testdata/literals274).
//
// NAI-212-D-INTERFACE-FALLBACK-FROM-COMPONENTINFO: defensive fallback
// when loaders.comp is empty or missing entries. When compile runs
// inside packall.PackAll, packall calls clientinterface.Pack first
// (packall/packall.go:51) so loaders.comp is populated and the
// fallback is dormant. Standalone callers — primarily
// `goscape-cli compile` via compiler.LoadCompilerSymbols
// (cmd_compile.go:91) — do NOT run clientinterface.Pack first, and
// LoadComponentTypes returns empty configs when the client/interface
// jagfile is missing (componenttype.go:133-134). In that state every
// entry keeps its interface.pack name (no ComName override, no overlay
// flag), so `interface`-typed identifier lookups still resolve.
// Permanent — removing the fallback would break `goscape-cli compile` on
// a fresh dataPackDir.
func populateInterfaceOverlay(
	componentInfo, interfaceInfo, overlayInfo *TypeInfo,
	components *objtype.ComponentTypeConfigs,
) {
	for id := 0; id <= componentInfo.Max; id++ {
		baseName, present := componentInfo.Map[id]
		if !present {
			continue
		}
		var com *objtype.ComponentType
		if components != nil && id >= 0 && id < len(components.Configs) {
			com = components.Configs[id]
		}
		name := baseName
		if com != nil && com.ComName != "" {
			name = com.ComName
		}
		interfaceInfo.Add(id, name, true)
		if com != nil && com.Overlay {
			overlayInfo.Add(id, name, true)
		}
	}
}
