package pack

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// TestPackConfigs_OrphanParamIsAnInt: a line in pack/param.pack that no
// .param file defines. param is a server-only family, so TS keeps the line
// (validateConfigPack only rejects orphans of transmitted families,
// PackFile.ts:117-123 @ 2e3bcf43) and packParamConfigs writes a config that
// holds nothing but its name (ParamConfig.ts:219-265). Read back, such a
// param has ParamType's field default `type = ScriptVarType.INT`
// (ParamType.ts:60), so every later step treats it as an int param.
//
// RUN at the pin, tools/pack/Build.ts (bun) over exactly this tree
// (BUILD_VERIFY on and off, same bytes; the run stops later, at the .seq
// checksum or the missing directories, after both files are written):
// param.dat is `00 01 fa "cand_orphan" 0a 00`; struct.dat is `00 01 f9 01
// 000000 00 00000005 fa "cand_struct" 0a 00` — an int value. And through
// tools/pack/Compiler.ts with that param.dat, `oc_param($o, cand_orphan)`
// compiles as an int (it does not as a string: "Type mismatch: 'int' was
// given but 'string' was expected.").
//
// goscape's NewParamType left Type at 0, which is no ScriptVarType: the
// struct value failed to resolve and the compiler was handed a param of type
// "unknown" (RUN: goscape-cli compile -> "cand_orphan: unable to find type:
// 'unknown'"), so the pack stopped.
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
