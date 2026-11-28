package world

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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
// The file was produced by RUNNING Engine-TS @3c16994c under bun:
// testdata/debugproc/gen.ts cuts the parameter loop out of
// ClientCheatHandler.handle (ClientCheatHandler.ts:66-146) and the split of
// the arguments into int and string locals out of the ScriptState
// constructor (ScriptState.ts:131-146), as text, and runs them on a list of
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

	ran, undefinedRows := 0, 0
	for _, tc := range cases {
		if tc.Thrown != nil {
			t.Fatalf("%q: TS threw %s; the test does not model that", tc.Cheat, *tc.Thrown)
		}
		// A STAT parameter that names no stat is `undefined` in TS, which
		// the ScriptState constructor files under the STRING locals: an
		// unset string local, which goscape holds as "". (These rows used
		// to be skipped; goscape passed -1 among the ints.)
		if slices.ContainsFunc(tc.Params, func(p debugprocParam) bool { return p.Undefined }) {
			undefinedRows++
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
			if v.Undefined {
				wantStrings = append(wantStrings, "")
				continue
			}
			wantStrings = append(wantStrings, *v.Str)
		}

		s := newTestServer(t)
		_, args := splitCheat(tc.Cheat)
		gotInts, gotStrings := s.marshalDebugprocArgs(sf, args, tc.Cheat)
		if !slices.Equal(gotInts, wantInts) || !slices.Equal(gotStrings, wantStrings) {
			t.Errorf("%q %v: int locals %v, string locals %q; TS %v, %q",
				tc.Cheat, tc.Types, gotInts, gotStrings, wantInts, wantStrings)
		}
	}
	if ran == 0 {
		t.Fatal("no case was compared")
	}
	if undefinedRows != 3 {
		t.Fatalf("%d rows with an undefined STAT parameter, want the 3 of expected.json", undefinedRows)
	}
}

// TestDebugprocScriptNameMatchesTS: which script a cheat is looked up under
// as a debugproc, for a given node_debugproc_char. The expected values were
// produced by RUNNING the head of ClientCheatHandler.handle and its
// debugproc test (ClientCheatHandler.ts:46-61 @3c16994c), cut out of the
// pinned file as text, under bun; "" is "not a debugproc" (the lookup was
// never made).
func TestDebugprocScriptNameMatchesTS(t *testing.T) {
	for _, tc := range []struct{ char, cheat, lookup string }{
		{"~", "~foo", "[debugproc,foo]"},
		{"~", "~foo 1 2", "[debugproc,foo]"},
		{"~", "~", "[debugproc,]"},
		{"~", "foo", ""},
		{"~", "~~foo", "[debugproc,~foo]"},
		{"~~", "~~foo", ""},
		{"~~", "~foo", ""},
		{"", "~foo", ""},
		{"", "foo", ""},
		{"ab", "abc", ""},
		{"a", "abc", "[debugproc,bc]"},
		{"A", "abc", ""},
		{"A", "Abc", ""},
		{"!", "!Maxme", "[debugproc,maxme]"},
	} {
		cmd, _ := splitCheat(tc.cheat)
		name, ok := debugprocScriptName(cmd, tc.char)
		if name != tc.lookup || ok != (tc.lookup != "") {
			t.Errorf("node_debugproc_char %q, cheat %q: looked up %q (debugproc=%v), TS %q",
				tc.char, tc.cheat, name, ok, tc.lookup)
		}
	}
}

// TestHandleClientCheat_DebugprocCharLongerThanOneCharacter: TS compares
// `cmd[0]` — one character — with the whole setting (ClientCheatHandler.ts:
// 60), so a setting of two characters matches nothing and switches
// debugprocs off. goscape matched it as a prefix and ran the script.
func TestHandleClientCheat_DebugprocCharLongerThanOneCharacter(t *testing.T) {
	p, _, s := teleTestPlayer(t)
	p.staffModLevel = 4
	s.cfg.NodeDebugprocChar = "~~"
	stageDebugprocSuspendScript(t, s, "ping", []byte{})
	stageDebugprocSuspendScript(t, s, "~ping", []byte{})

	// Not a debugproc: no command is called "~~ping", so TS :619 `return true`.
	handlerResult(t, true, "ClientCheatHandler.ts:619")(handleClientCheat(p, cheatPayload("~~ping")))
	if p.faceSquareX != -1 {
		t.Errorf("faceSquareX = %d: a debugproc ran for \"~~ping\" with node_debugproc_char \"~~\"", p.faceSquareX)
	}

	// With the one-character setting the same cheat is [debugproc,~ping].
	s.cfg.NodeDebugprocChar = "~"
	handlerResult(t, true, "ClientCheatHandler.ts:619")(handleClientCheat(p, cheatPayload("~~ping")))
	if p.faceSquareX == -1 {
		t.Error("[debugproc,~ping] did not run for \"~~ping\" with node_debugproc_char \"~\"")
	}
}
