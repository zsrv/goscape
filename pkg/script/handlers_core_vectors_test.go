package script

import (
	_ "embed"
	"strconv"
	"testing"
)

//go:embed testdata/ts274_coreops_vectors.txt
var coreOpsVectors string

// vecScripts are the scripts the call opcodes can name (core.mts SCRIPTS).
var vecScripts = map[string]struct{ ints, strs, il, sl uint16 }{
	"PROC":   {2, 1, 3, 2},
	"CALLER": {0, 0, 2, 1},
	"PROC0":  {0, 0, 0, 0},
}

// vecRegisterScripts gives the fixture a provider holding vecScripts under
// the ids of the file's tokens. The provider is built once per file: nothing
// a handler does changes a registered script.
func vecRegisterScripts(fx *vecFixture) map[string]*ScriptFile {
	f := fx.file
	if f.provider == nil {
		f.provider = NewProvider()
		f.scripts = map[string]*ScriptFile{}
		for name, d := range vecScripts {
			id, ok := f.toks[name]
			if !ok {
				continue
			}
			sf := minimalScript(make([]Opcode, 10)...)
			sf.Name = "[proc," + name + "]"
			sf.IntArgCount, sf.StringArgCount, sf.IntLocalCount, sf.StringLocalCount = d.ints, d.strs, d.il, d.sl
			f.provider.RegisterAt(uint32(id), sf)
			f.scripts[name] = sf
		}
	}
	fx.s.Provider = f.provider
	for name, sf := range f.scripts {
		fx.scriptIDs[sf] = f.toks[name]
	}
	return f.scripts
}

func TestCoreOps_ReferenceVectors(t *testing.T) {
	var scripts map[string]*ScriptFile
	atoi := func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	replayVectors(t, coreOpsVectors, &vecOptions{
		rows:  2600,
		setup: func(fx *vecFixture) { scripts = vecRegisterScripts(fx) },
		translate: map[string]func(*vecFixture, vecCall) []string{
			// the shared vars are compared as state (W vars[id]=v)
			"W.SetVarsInt":    func(*vecFixture, vecCall) []string { return nil },
			"W.SetVarsString": func(*vecFixture, vecCall) []string { return nil },
		},
		preps: map[string]func(*vecFixture, string){
			"varp": func(fx *vecFixture, arg string) {
				for _, p := range []*recPlayer{fx.p1, fx.p2} {
					if p != nil {
						for _, name := range []string{"VARP", "VARPPROT", "VARPTX"} {
							p.varps[fx.file.toks[name]] = int32(atoi(arg))
						}
					}
				}
			},
			"varbase": func(fx *vecFixture, arg string) {
				// the mock keeps a varbit's value under its id; TS reads it
				// out of the base varp: (base >> startbit) & mask
				base := atoi(arg)
				for _, p := range []*recPlayer{fx.p1, fx.p2} {
					if p != nil {
						for _, name := range []string{"VARBIT", "VARBITPROT", "VARBIT1"} {
							vb := fx.file.cfg.varbits[fx.file.toks[name]]
							mask := 1<<(vb.Endbit-vb.Startbit+1) - 1
							p.varbits[vb.ID] = int32(base >> vb.Startbit & mask)
						}
					}
				}
			},
			"varn": func(fx *vecFixture, arg string) {
				if fx.n1 != nil {
					fx.n1.varns[fx.file.toks["VARN"]] = int32(atoi(arg))
				}
				if fx.n2 != nil {
					fx.n2.varns[fx.file.toks["VARN"]] = int32(atoi(arg) + 1)
				}
			},
			"vars": func(fx *vecFixture, _ string) {
				fx.world.ints[fx.file.toks["VARS"]] = 4242
				fx.world.strings[fx.file.toks["VARSSTR"]] = "shared"
			},
			"locals": func(fx *vecFixture, _ string) {
				fx.s.IntLocals = []int{10, 20, 30}
				fx.s.StringLocals = []string{"a", "b"}
			},
			"frames": func(fx *vecFixture, arg string) {
				for range atoi(arg) {
					fx.s.Frames[fx.s.FrameSP] = Frame{Script: scripts["CALLER"], PC: 7, IntLocals: []int{1, 2}, StringLocals: []string{"z"}}
					fx.s.FrameSP++
				}
			},
			"switch": func(fx *vecFixture, _ string) {
				fx.s.Script.SwitchTables = []SwitchTable{{5: 10, 7: -2, 0: 3, 9: 0, -1: 4}}
			},
		},
	})
}
