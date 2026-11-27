package pack

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// TestPackConfigs_OrphanParamIsAnInt: a line in pack/param.pack that no
// .param file defines. At this pin validateConfigPack rejects it under
// BUILD_VERIFY ("param: cand_orphan was not found in any .param files",
// PackFile.ts:117-121 @3c16994c — the loop covers every family); with
// BUILD_VERIFY off TS keeps the line and packParamConfigs writes a config
// that holds nothing but its name (ParamConfig.ts:216-265). Read back, such a
// param has ParamType's field default `type = ScriptVarType.INT`
// (ParamType.ts:60), so every later step treats it as an int param.
//
// RUN at this pin, tools/pack/Build.ts (bun) over a tree holding only
// pack/param.pack `0=cand_orphan` and a struct `[cand_struct]
// param=cand_orphan,5`, BUILD_VERIFY=false: param.dat is `00 01 fa
// "cand_orphan" 0a 00`; struct.dat is `00 01 f9 01 000000 00 00000005 fa
// "cand_struct" 0a 00` — an int value. (With BUILD_VERIFY=true the same tree
// stops at the orphan error above, RUN.)
//
// goscape's NewParamType left Type at 0, which is no ScriptVarType: the
// struct value failed to resolve and the compiler was handed a param of type
// "unknown", so the pack stopped.
func TestPackConfigs_OrphanParamIsAnInt(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "pack", "param.pack"), "0=cand_orphan\n")
	writeFile(t, filepath.Join(dir, "scripts", "configs", "cand.struct"), "[cand_struct]\nparam=cand_orphan,5\n")
	out := filepath.Join(dir, "out")

	ClearFsCache()
	// build.verify off: a made-up tree cannot match the pinned checksums.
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
