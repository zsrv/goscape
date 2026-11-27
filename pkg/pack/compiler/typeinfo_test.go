package compiler

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// TestNewTypeInfo_ZeroValues pins spec §5.8: constructors return *TypeInfo
// with Max=-1 and all maps non-nil so callers can write immediately.
func TestNewTypeInfo_ZeroValues(t *testing.T) {
	p := newTypeInfo()
	if p.Max != -1 {
		t.Fatalf("Max: got %d, want -1", p.Max)
	}
	if p.Map == nil {
		t.Fatal("Map: got nil, want non-nil empty map")
	}
	if len(p.Map) != 0 {
		t.Fatalf("Map: got len %d, want 0", len(p.Map))
	}
	if p.NameMap == nil {
		t.Fatal("NameMap: got nil, want non-nil empty map")
	}
	if p.VarType == nil || p.Protect == nil || p.Require == nil || p.Require2 == nil ||
		p.Conditional == nil || p.Set == nil || p.Set2 == nil ||
		p.Corrupt == nil || p.Corrupt2 == nil {
		t.Fatal("auxiliary maps must be non-nil so NAI-201 populator can write without re-init")
	}
}

// TestAdd_UpdateMaxFalse pins spec §7.11: updateMax=false skips Max bump
// even when id > Max.
func TestAdd_UpdateMaxFalse(t *testing.T) {
	p := newTypeInfo()
	p.Add(0, "a", true)
	p.Add(5, "b", false)
	p.Add(2, "c", true)

	if p.Max != 3 {
		t.Fatalf("Max: got %d, want 3 (-1→1 via id=0; skip via updateMax=false; 1→3 via id=2)", p.Max)
	}
	if p.Map[0] != "a" || p.Map[5] != "b" || p.Map[2] != "c" {
		t.Fatalf("Map: got %v, want {0:a, 5:b, 2:c}", p.Map)
	}
}

// TestAdd_MaxMonotonic pins spec §7.12: Max is monotonic non-decreasing —
// a smaller id following a larger id does NOT shrink Max.
func TestAdd_MaxMonotonic(t *testing.T) {
	p := newTypeInfo()
	p.Add(0, "a", true)
	p.Add(5, "b", true)
	p.Add(2, "c", true)

	if p.Max != 6 {
		t.Fatalf("Max: got %d, want 6 (id=5 bumps to 6; id=2 does NOT re-bump since 6<2 is false)", p.Max)
	}
}

// TestLoad_HappyPath pins spec §7.1: three dense entries land as
// Map[i]=name, Max=3.
func TestLoad_HappyPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "category.pack")
	if err := os.WriteFile(path, []byte("0=alpha\n1=bravo\n2=charlie\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	p, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if p.Max != 3 {
		t.Fatalf("Max: got %d, want 3", p.Max)
	}
	if p.Map[0] != "alpha" || p.Map[1] != "bravo" || p.Map[2] != "charlie" {
		t.Fatalf("Map: got %v, want {0:alpha,1:bravo,2:charlie}", p.Map)
	}
	if len(p.NameMap) != 0 {
		t.Fatalf("NameMap: got %v, want empty (Load writes only Map)", p.NameMap)
	}
}

// TestLoad_MissingFile pins spec §7.2: nonexistent path returns
// empty *TypeInfo, nil error (TS !fs.existsSync early-return).
func TestLoad_MissingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "does_not_exist.pack")

	p, err := Load(path)
	if err != nil {
		t.Fatalf("err: got %v, want nil", err)
	}
	if p == nil {
		t.Fatal("p: got nil, want empty *TypeInfo")
	}
	if p.Max != -1 {
		t.Fatalf("Max: got %d, want -1", p.Max)
	}
	if len(p.Map) != 0 {
		t.Fatalf("Map: got %v, want empty", p.Map)
	}
}

// TestLoad_FilterCases: blank lines and lines with no '=' are skipped; an
// empty name and the names "null" / "null:null" are kept. TS
// CompilerTypeInfo.load at the 274 pin (Compiler.ts:38-58 @ 1d25566c) has no
// rule for those two names — the skip this test used to pin is the 225-era
// one. RUN: with `171=null` in the reference midi.pack, `midi_song("null")`
// compiles to PUSH_CONSTANT_INT 171; goscape answered "Type mismatch:
// 'npc_mode' was given but 'midi' was expected."
func TestLoad_FilterCases(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mixed.pack")
	content := "0=valid_alpha\n\n1=\n2=null\n3=null:null\nnot_an_equals_line\n4=valid_beta\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	p, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	wantMap := map[int]string{0: "valid_alpha", 1: "", 2: "null", 3: "null:null", 4: "valid_beta"}
	if !maps.Equal(p.Map, wantMap) {
		t.Fatalf("Map: got %v, want %v", p.Map, wantMap)
	}
	if p.Max != 5 {
		t.Fatalf("Max: got %d, want 5 (last Add(4, _, true) bumps 3→5)", p.Max)
	}
}

// TestLoad_IDsGoThroughParseInt: `const [id, name] = line.split('=');
// pack.add(parseInt(id), name)`. The name stops at a second '='; the id is
// whatever parseInt makes of the text before the first; and with no number in
// it the entry lands under the key "NaN" without touching max.
//
// RUN, one line appended to the reference obj.pack and a script naming the
// new obj compiled through tools/pack/Compiler.ts:
//
//	30010=cand_a=b    oc_name(cand_a)    -> PUSH_CONSTANT_INT 30010
//	 30012=cand_lead  oc_name(cand_lead) -> PUSH_CONSTANT_INT 30012
//	30013x=cand_junk  oc_name(cand_junk) -> PUSH_CONSTANT_INT 30013
//	0x10=cand_hex     oc_name(cand_hex)  -> PUSH_CONSTANT_INT 16
//	abc=cand_nan      oc_name(cand_nan)  -> PUSH_CONSTANT_INT 0
//
// goscape parsed the id strictly and dropped the last four lines, so the
// script did not compile ("could not be resolved to a symbol").
func TestLoad_IDsGoThroughParseInt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "obj.pack")
	content := "0=first\n30010=cand_a=b\n 30012=cand_lead\n30013x=cand_junk\n0x10=cand_hex\nabc=cand_nan\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	wantMap := map[int]string{0: "first", 30010: "cand_a", 30012: "cand_lead", 30013: "cand_junk", 16: "cand_hex"}
	if !maps.Equal(p.Map, wantMap) {
		t.Errorf("Map: got %v, want %v", p.Map, wantMap)
	}
	if want := map[string]string{"NaN": "cand_nan"}; !maps.Equal(p.NameMap, want) {
		t.Errorf("NameMap: got %v, want %v", p.NameMap, want)
	}
	// add(): -1<0 → 1; 1<30010 → 30011; 30011<30012 → 30013; 30013<30013 no;
	// 16 no; NaN no.
	if p.Max != 30013 {
		t.Errorf("Max: got %d, want 30013", p.Max)
	}
	// The bridge carries the NaN entry to the compiler under that key.
	if got := ToCompilerTypeInfo(p).Map["NaN"]; got != "cand_nan" {
		t.Errorf("bridged Map[NaN]: got %q, want cand_nan", got)
	}
}

// TestLoad_IOError pins spec §7.4: passing a directory path triggers a
// genuine IO error (not IsNotExist) and returns (nil, err).
func TestLoad_IOError(t *testing.T) {
	dir := t.TempDir() // dir IS a directory; os.ReadFile on it returns a non-nil error

	p, err := Load(dir)
	if err == nil {
		t.Fatal("err: got nil, want non-nil (read of directory)")
	}
	if p != nil {
		t.Fatalf("p: got %+v, want nil on IO error", p)
	}
}

// TestLoad_DuplicateID pins spec §7.5: TS-faithful no-validation —
// later `0=second` silently overwrites earlier `0=first`. Max bumps
// only once (on the first Add(0,_,true): -1→1) because the second
// Add(0,_,true) sees Max=1 and 1<0 is false.
func TestLoad_DuplicateID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dup.pack")
	if err := os.WriteFile(path, []byte("0=first\n0=second\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	p, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if p.Map[0] != "second" {
		t.Fatalf("Map[0]: got %q, want %q (second write overwrites silently)", p.Map[0], "second")
	}
	if p.Max != 1 {
		t.Fatalf("Max: got %d, want 1", p.Max)
	}
}

// TestLoadArray_HappyPath pins spec §7.6: each index → Add(i,
// lowercase(s), true); Max = len(input).
func TestLoadArray_HappyPath(t *testing.T) {
	p := LoadArray([]string{"Alpha", "BRAVO", "Charlie"})

	if p.Map[0] != "alpha" || p.Map[1] != "bravo" || p.Map[2] != "charlie" {
		t.Fatalf("Map: got %v, want {0:alpha,1:bravo,2:charlie}", p.Map)
	}
	if p.Max != 3 {
		t.Fatalf("Max: got %d, want 3 (len-1 + 1)", p.Max)
	}
}

// TestLoadArray_Empty pins spec §7.7: empty input → no Add calls →
// Max remains -1.
func TestLoadArray_Empty(t *testing.T) {
	p := LoadArray([]string{})

	if p.Max != -1 {
		t.Fatalf("Max: got %d, want -1", p.Max)
	}
	if len(p.Map) != 0 {
		t.Fatalf("Map: got %v, want empty", p.Map)
	}
}

// TestLoadRecords_ValueAsKeyFalse pins the RuneScriptKt-26 parity rule for
// constant loading: with valueAsKey=false, NameMap[key] = value as-is
// (no lowercasing). RuneScriptKt reads constant.sym which contains raw
// (case-preserved) values written by CompilerSymbols.ts; lowercasing here
// would corrupt mixed-case string constants (e.g. "You need..." → "you need...").
//
// Updated from prior pin (which mirrored old TS loadRecords value.toLowerCase())
// as part of the B6 byte-diff fix (Class 1: 72 scripts, same length, wrong case).
func TestLoadRecords_ValueAsKeyFalse(t *testing.T) {
	p := LoadRecords(map[string]string{"Foo": "BAR", "Baz": "QUX"}, false)

	// Values MUST be preserved as-is — no lowercasing.
	if p.NameMap["Foo"] != "BAR" || p.NameMap["Baz"] != "QUX" {
		t.Fatalf("NameMap: got %v, want {Foo:BAR,Baz:QUX} (values case-preserved, not lowercased)", p.NameMap)
	}
	if len(p.Map) != 0 {
		t.Fatalf("Map: got %v, want empty (LoadRecords writes only NameMap)", p.Map)
	}
	if p.Max != -1 {
		t.Fatalf("Max: got %d, want -1 (LoadRecords doesn't call Add)", p.Max)
	}
}

// TestLoadRecords_ValueAsKeyFalse_MixedCaseStringConstant pins that a
// mixed-case constant value (like "You need...") survives LoadRecords
// without case alteration. This is the exact Class-1 byte-diff scenario:
// goscape was emitting "you need..." where the reference expects "You need..."
// because the source .constant file contains the capitalised form.
func TestLoadRecords_ValueAsKeyFalse_MixedCaseStringConstant(t *testing.T) {
	input := map[string]string{
		"mes_members_feature": "You need to be on a members' server to use this feature.",
	}
	p := LoadRecords(input, false)
	want := "You need to be on a members' server to use this feature."
	if got := p.NameMap["mes_members_feature"]; got != want {
		t.Fatalf("NameMap[mes_members_feature] = %q, want %q (case must be preserved)", got, want)
	}
}

// TestLoadRecords_ValueAsKeyTrue pins spec §7.9: with valueAsKey=true,
// NameMap[value] = lowercase(key). The new map KEY (the TS `value`)
// is UNCHANGED — only the new map VALUE (the TS `key`) is lowercased.
// This pins the TS asymmetry at Compiler.ts:77 (`pack.map[value] =
// key.toLowerCase()`).
func TestLoadRecords_ValueAsKeyTrue(t *testing.T) {
	p := LoadRecords(map[string]string{"FOO": "BAR", "BAZ": "QUX"}, true)

	// KEYS of NameMap should be original (uppercase) values "BAR"/"QUX";
	// VALUES should be lowercased original keys "foo"/"baz".
	if p.NameMap["BAR"] != "foo" || p.NameMap["QUX"] != "baz" {
		t.Fatalf("NameMap: got %v, want {BAR:foo,QUX:baz} — key=value-preserved, value=lowercase(key)", p.NameMap)
	}
}

// TestLoadMap_ValueAsKeyFalse pins spec §7.10: with valueAsKey=false,
// NameMap[lowercase(k)] = Itoa(v).
func TestLoadMap_ValueAsKeyFalse(t *testing.T) {
	p := LoadMap(map[string]int{"FOO": 7, "BAR": 9}, false)

	if p.NameMap["foo"] != "7" || p.NameMap["bar"] != "9" {
		t.Fatalf("NameMap: got %v, want {foo:7,bar:9}", p.NameMap)
	}
}

// TestLoadMap_ValueAsKeyTrue pins spec §7.10: with valueAsKey=true,
// NameMap[Itoa(v)] = lowercase(k). The numeric value is stringified
// via Itoa (no lowercase op); only the original string key k is
// lowercased. Mirrors TS Compiler.ts:91 (key.toLowerCase()).
func TestLoadMap_ValueAsKeyTrue(t *testing.T) {
	p := LoadMap(map[string]int{"FOO": 7, "BAR": 9}, true)

	if p.NameMap["7"] != "foo" || p.NameMap["9"] != "bar" {
		t.Fatalf("NameMap: got %v, want {7:foo,9:bar}", p.NameMap)
	}
}
