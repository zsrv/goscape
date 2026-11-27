// Package compiler ports the symbol-table data type that the bytecode
// compiler consumes. TS source: tools/pack/Compiler.ts:21-107
// (CompilerTypeInfo class). The runServerCompiler driver assembles a
// TypeInfo per source kind and hands the result to CompileServerScript.
package compiler

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// TypeInfo holds the name/id/type-info maps for ONE symbol category
// (commands, varp, obj, …) consumed by the bytecode compiler.
//
// Per TS Compiler.ts:21-36 (class CompilerTypeInfo):
//
//	max: number = -1;
//	map: Record<string, string> = {};
//	vartype: Record<string, string> = {};
//	protect: Record<string, boolean> = {};
//	require, require2, set, set2, corrupt, corrupt2: Record<string, string>;
//	conditional: Record<string, boolean>;
//
// NAI-200-D-DUAL-MAP: TS `map: Record<string, string>` accepts BOTH
// numeric-IDs-coerced-to-strings (from add(id, name)) AND genuine
// string keys (from loadRecords/loadMap). Go cannot mix int and string
// keys in one map. The single TS field is split here into:
//
//   - Map     map[int]string    — int-keyed; Load + LoadArray write.
//   - NameMap map[string]string — string-keyed; LoadRecords + LoadMap write.
//
// Auxiliary maps (VarType, Protect, Require, …) are all map[int]<T>
// because every TS write to them uses a numeric ID — falls out of the
// dual-map split.
//
// NAI-200 ships zero writers for the auxiliary maps. The runServerCompiler
// driver is the first caller that populates them (see spec §9 R2).
type TypeInfo struct {
	Max int // = lastId + 1 (TS-faithful); -1 = empty. See Add doc.

	Map     map[int]string
	NameMap map[string]string

	// Len and Blank are set by Load only. Len is the length of the array TS
	// loadPack builds (highest array-index id + 1); Blank holds the ids whose
	// line gives the empty string for a name ("7="). Such an id is not in
	// Map — every loop that skips an absent id (`if (!names[i]) continue`)
	// skips it too — but the loops that write every slot print it as empty,
	// where an id no line names at all prints "undefined".
	Len   int
	Blank map[int]bool

	VarType     map[int]string
	Protect     map[int]bool
	Require     map[int]string
	Require2    map[int]string
	Conditional map[int]bool
	Set         map[int]string
	Set2        map[int]string
	Corrupt     map[int]string
	Corrupt2    map[int]string
}

// newTypeInfo returns a zero-valued *TypeInfo with all maps initialized
// and Max=-1. All five public constructors call this so callers may
// invoke Add immediately without nil-map panic. Mirrors TS class field
// defaults at Compiler.ts:22-36.
func newTypeInfo() *TypeInfo {
	return &TypeInfo{
		Max:         -1,
		Map:         map[int]string{},
		NameMap:     map[string]string{},
		Blank:       map[int]bool{},
		VarType:     map[int]string{},
		Protect:     map[int]bool{},
		Require:     map[int]string{},
		Require2:    map[int]string{},
		Conditional: map[int]bool{},
		Set:         map[int]string{},
		Set2:        map[int]string{},
		Corrupt:     map[int]string{},
		Corrupt2:    map[int]string{},
	}
}

// Add records id→name in Map. If updateMax is true and id exceeds the
// current Max, Max is set to id+1. TS callers iterate inclusively
// (`for id := 0; id <= info.max; id++`, e.g. Compiler.ts:205, 215,
// 235, 246, 256, 266) and guard absent ids inside the loop body —
// the loop visits one slot past the last assigned id, intentionally
// empty. runServerCompiler's symbol-table assembly mirrors this `<= Max`
// pattern with a `Map[id]` presence check.
//
// TS Compiler.ts:100-106:
//
//	add(id: number, name: string, updateMax: boolean = true) {
//	    this.map[id] = name;
//	    if (updateMax && this.max < id) {
//	        this.max = id + 1;
//	    }
//	}
func (p *TypeInfo) Add(id int, name string, updateMax bool) {
	p.Map[id] = name
	if updateMax && p.Max < id {
		p.Max = id + 1
	}
}

// maxPackID bounds the ids Load accepts. TS has no bound short of the
// largest array index (2^32 - 2), but one such line makes its array that
// long and the loops over it run — and build a string — for as long:
// DEVIATION pack-id-bound, an id above this is an error here instead.
const maxPackID = 1 << 24

// Load reads a .pack file (one `id=name` entry per line) the way the symbol
// generator does: TS NameMap.loadPack (tools/pack/NameMap.ts:19-34 @3c16994c)
//
//	fs.readFileSync(path, 'ascii').replace(/\r/g, '').split('\n').filter(x => x)
//	    .reduce((acc, x) => { const [id, name] = x.split('='); acc[id] = name; return acc; }, [] as string[])
//
// whose result CompilerSymbols.ts walks with `for (let i = 0; i < names.length; i++)`.
// What that means, line by line (each case RUN, testdata/loadpack):
//
//   - every "\r" is removed, wherever it is; empty lines are dropped;
//   - the id is the text before the first '=' and the name the text between
//     the first and the second; a line with no '=' has no name (undefined);
//   - `acc[id] = name` sets an ARRAY ELEMENT only when id is a canonical
//     array index — "0", "17", never "007", "+5", "-1", " 2", "1e1" or "".
//     Anything else becomes a property the loops never see: the line is
//     dropped;
//   - the names "null" and "null:null" are names like any other (the
//     component loop alone skips "null:null");
//   - a later line for the same id replaces the earlier one.
//
// Map holds the ids with a non-empty name, Blank those with an empty one,
// Len the array's length; Max is kept as Add leaves it and covers every id.
//
// Missing file → empty *TypeInfo (Max=-1), nil error. Genuine IO
// errors (read of a directory, permission failure, etc.) → (nil, err).
func Load(path string) (*TypeInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return newTypeInfo(), nil
		}
		return nil, err
	}

	p := newTypeInfo()
	for line := range strings.SplitSeq(strings.ReplaceAll(string(data), "\r", ""), "\n") {
		if line == "" {
			continue
		}
		idStr, rest, hasName := strings.Cut(line, "=")
		name, _, _ := strings.Cut(rest, "=")
		id, ok := arrayIndex(idStr)
		if !ok {
			continue
		}
		if id > maxPackID {
			return nil, fmt.Errorf("%s: id %d is out of range", path, id)
		}
		p.Len = max(p.Len, id+1)
		delete(p.Map, id)
		delete(p.Blank, id)
		switch {
		case !hasName: // acc[id] = undefined
		case name == "":
			p.Blank[id] = true
		default:
			p.Add(id, name, true)
		}
		p.Max = max(p.Max, id)
	}
	return p, nil
}

// arrayIndex reports whether s is a canonical JavaScript array index — the
// decimal form of an integer in 0 .. 2^32-2 with no sign, space or leading
// zero — and its value.
func arrayIndex(s string) (int, bool) {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil || n == 1<<32-1 || strconv.FormatUint(n, 10) != s {
		return 0, false
	}
	return int(n), true
}

// LoadArray builds a *TypeInfo by treating each slice index as an ID
// and lowercasing the value. Mirrors TS Compiler.ts:62-70
// (CompilerTypeInfo.loadArray).
//
// Used by runServerCompiler for static enum-like sources:
// fontmetrics (['p11','p12','b12','q8']) and locshape (23 entries).
func LoadArray(input []string) *TypeInfo {
	p := newTypeInfo()
	for i, s := range input {
		p.Add(i, strings.ToLower(s), true)
	}
	return p
}

// LoadRecords builds a *TypeInfo from a string-keyed map. The
// valueAsKey flag flips which side of the input becomes the NameMap key.
//
//	false: NameMap[k] = v   (value stored as-is)
//	true:  NameMap[v] = lowercase(k)
//
// TS Compiler.ts:72-84 (CompilerTypeInfo.loadRecords) did
// `pack.map[key] = value.toLowerCase()` for the false branch.
// RuneScriptKt-26 supersedes the TS compiler and reads constant.sym
// (written with raw case by CompilerSymbols.ts) without any lowercasing.
// Lowercasing the value here produces wrong bytecode for mixed-case
// string constants (e.g. "You need..." → "you need..."; B6 Class-1 fix).
//
// The valueAsKey=true path (NameMap[v] = lowercase(k)) is unused in the
// current call graph but preserved for TS-structural fidelity.
//
// Used by runServerCompiler for the constant table loaded
// from data/src/scripts/**/*.constant files.
func LoadRecords(input map[string]string, valueAsKey bool) *TypeInfo {
	p := newTypeInfo()
	for k, v := range input {
		if valueAsKey {
			p.NameMap[v] = strings.ToLower(k)
		} else {
			p.NameMap[k] = v
		}
	}
	return p
}

// LoadMap builds a *TypeInfo from a map[string]int (mirroring TS
// Map<string, number>). The valueAsKey flag flips the direction.
// Mirrors TS Compiler.ts:86-98 (CompilerTypeInfo.loadMap).
//
//	false: NameMap[lowercase(k)] = Itoa(v)
//	true:  NameMap[Itoa(v)]      = lowercase(k)
//
// Iteration-order note: TS Map<string,number> is insertion-ordered;
// Go map[string]int iteration is randomized. Order only matters when
// two distinct keys collide on the same value (valueAsKey=true case).
// In every Compiler.ts call site the input is a static enum
// (PlayerStatMap, NpcStatMap, NpcModeMap) with unique-value-per-key —
// collisions don't occur. See spec §5.6 / §9 R6.
//
// Used by runServerCompiler for stat / npc_stat / npc_mode.
func LoadMap(input map[string]int, valueAsKey bool) *TypeInfo {
	p := newTypeInfo()
	for k, v := range input {
		if valueAsKey {
			p.NameMap[strconv.Itoa(v)] = strings.ToLower(k)
		} else {
			p.NameMap[strings.ToLower(k)] = strconv.Itoa(v)
		}
	}
	return p
}
