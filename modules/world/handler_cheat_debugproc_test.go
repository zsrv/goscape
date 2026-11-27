package world

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// debugprocParam is one marshalled parameter as testdata/debugproc/gen.ts
// wrote it: a number, a string, or {"undefined": true}.
type debugprocParam struct {
	Int       *int
	Str       *string
	Undefined bool
}

func (p *debugprocParam) UnmarshalJSON(b []byte) error {
	var n int
	if json.Unmarshal(b, &n) == nil {
		p.Int = &n
		return nil
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		p.Str = &s
		return nil
	}
	var m map[string]bool
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	p.Undefined = m["undefined"]
	return nil
}

// TestMarshalDebugprocArgsMatchTS replays testdata/debugproc/expected.json.
// The file was produced by RUNNING Engine-TS @e1dea19f under bun:
// testdata/debugproc/gen.ts cuts the parameter loop out of
// ClientCheatHandler.handle (ClientCheatHandler.ts:66-146) and the split of
// the arguments into int and string locals out of the ScriptState
// constructor (ScriptState.ts:135-145), as text, and runs them on a list of
// cheats.
//
//	bun run testdata/debugproc/gen.ts <Engine-TS checkout> > testdata/debugproc/expected.json
func TestMarshalDebugprocArgsMatchTS(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "debugproc", "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Cheat        string           `json:"cheat"`
		Types        []string         `json:"types"`
		Params       []debugprocParam `json:"params"`
		IntLocals    []debugprocParam `json:"intLocals"`
		StringLocals []debugprocParam `json:"stringLocals"`
		Thrown       *string          `json:"thrown"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("expected.json has no cases")
	}

	types := map[string]objtype.ScriptVarType{
		"INT":    objtype.ScriptVarTypeInt,
		"STRING": objtype.ScriptVarTypeString,
		"STAT":   objtype.ScriptVarTypeStat,
		"COORD":  objtype.ScriptVarTypeCoord,
	}

	ran := 0
	for _, tc := range cases {
		if tc.Thrown != nil {
			t.Fatalf("%q: TS threw %s; the test does not model that", tc.Cheat, *tc.Thrown)
		}
		// A STAT parameter that names no stat is `undefined` in TS, which
		// the ScriptState constructor files under the STRING locals. goscape
		// has no undefined to pass; those rows are not compared.
		if slices.ContainsFunc(tc.Params, func(p debugprocParam) bool { return p.Undefined }) {
			continue
		}
		if slices.Contains(tc.Types, "COORD") {
			continue
		}
		ran++

		sf := &script.ScriptFile{}
		for _, name := range tc.Types {
			typ, ok := types[name]
			if !ok {
				t.Fatalf("%q: no Go constant for parameter type %s", tc.Cheat, name)
			}
			sf.ParamTypes = append(sf.ParamTypes, byte(typ))
		}
		var wantInts []int
		for _, v := range tc.IntLocals {
			wantInts = append(wantInts, *v.Int)
		}
		var wantStrings []string
		for _, v := range tc.StringLocals {
			wantStrings = append(wantStrings, *v.Str)
		}

		s := newTestServer(t)
		_, args := splitCheat(tc.Cheat)
		gotInts, gotStrings := s.marshalDebugprocArgs(sf, args, strings.ToLower(tc.Cheat))
		if !slices.Equal(gotInts, wantInts) || !slices.Equal(gotStrings, wantStrings) {
			t.Errorf("%q %v: int locals %v, string locals %q; TS %v, %q",
				tc.Cheat, tc.Types, gotInts, gotStrings, wantInts, wantStrings)
		}
	}
	if ran == 0 {
		t.Fatal("no case was compared")
	}
}
