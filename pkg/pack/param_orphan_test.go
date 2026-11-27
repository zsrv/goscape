package pack

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// TestPackConfigs_OrphanParamIsAnInt: a line in pack/param.pack that no
// .param file defines. At this pin validateConfigPack refuses such a line of
// ANY family while BUILD_VERIFY is on (PackFile.ts:117-121 @ 9aadcec4), so
// it survives only with BUILD_VERIFY off; then packParamConfigs writes a
// config that holds nothing but its name (ParamConfig.ts:216-265). Read back,
// such a param has ParamType's field default `type = ScriptVarType.INT`
// (ParamType.ts:61), so every later step treats it as an int param.
//
// RUN at this pin, tools/pack/Build.ts (bun) with BUILD_VERIFY=false:
//   - over this very tree (param.pack "0=cand_orphan", one struct): param.dat
//     is `00 01 fa "cand_orphan" 0a 00` and struct.dat `00 01 f9 01 000000 00
//     00000005 fa "cand_struct" 0a 00` — an int value — the bytes below;
//   - over the reference content with `208=cand_orphan` appended to
//     param.pack, the same struct and a proc returning `oc_param($o,
//     cand_orphan) + struct_param(cand_struct, cand_orphan)`: exit 0, the
//     param compiles as an int. With BUILD_VERIFY on the pack stops with
//     "param: cand_orphan was not found in any .param files" (goscape: same).
//
// goscape's NewParamType left Type at 0, which is no ScriptVarType: the
// struct value failed to resolve ("invalid property value ...
// param=cand_orphan,5") and the pack stopped where TS completes it.
func TestPackConfigs_OrphanParamIsAnInt(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "pack", "param.pack"), "0=cand_orphan\n")
	writeFile(t, filepath.Join(dir, "scripts", "configs", "cand.struct"), "[cand_struct]\nparam=cand_orphan,5\n")
	out := filepath.Join(dir, "out")

	ClearFsCache()
	// BUILD_VERIFY off: the orphan line is refused with it on, and a
	// made-up tree cannot match the pinned checksums.
	if err := PackConfigs(dir, out, Verify{SkipBuild: true}); err != nil {
		t.Fatalf("PackConfigs: %v", err)
	}

	if got, _ := os.ReadFile(filepath.Join(dir, "pack", "param.pack")); string(got) != "0=cand_orphan\n" {
		t.Errorf("pack/param.pack = %q, want the orphan line kept", got)
	}
	paramDat, err := os.ReadFile(filepath.Join(out, "server", "param.dat"))
	if err != nil {
		t.Fatal(err)
	}
	if want := append([]byte{0x00, 0x01, 0xfa}, "cand_orphan\n\x00"...); !bytes.Equal(paramDat, want) {
		t.Errorf("param.dat = % x, want % x", paramDat, want)
	}
	structDat, err := os.ReadFile(filepath.Join(out, "server", "struct.dat"))
	if err != nil {
		t.Fatal(err)
	}
	wantStruct := append([]byte{0x00, 0x01, 0xf9, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x05, 0xfa}, "cand_struct\n\x00"...)
	if !bytes.Equal(structDat, wantStruct) {
		t.Errorf("struct.dat = % x, want % x", structDat, wantStruct)
	}

	params, err := objtype.LoadParamTypes(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := params.Configs[0]; got.Type != objtype.ScriptVarTypeInt || got.GetType() != "int" {
		t.Errorf("orphan param: Type = %d (%s), want %d (int)", got.Type, got.GetType(), objtype.ScriptVarTypeInt)
	}
}
