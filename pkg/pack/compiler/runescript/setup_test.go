// pkg/pack/compiler/runescript/setup_test.go
package runescript

import (
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/semantics"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

func newSetupTestCompiler(features semantics.StrictFeatureLevel) *ServerScriptCompiler {
	return &ServerScriptCompiler{
		TypeManager:     typ.NewTypeManager(),
		Triggers:        nil, // populated in Setup
		CompilerSymbols: map[string]*CompilerTypeInfo{},
		Features:        features,
		DynHandlers:     map[string]semantics.DynamicCommandHandler{},
	}
}

func TestSetup_RegistersCorePrimitives(t *testing.T) {
	c := newSetupTestCompiler(semantics.StrictFeatureLevel{})
	c.Setup()
	if c.TypeManager.FindOrNil("int", false) == nil {
		t.Error("'int' not registered after Setup")
	}
	if c.TypeManager.FindOrNil("string", false) == nil {
		t.Error("'string' not registered after Setup")
	}
	if c.TypeManager.FindOrNil("category", false) == nil {
		t.Error("'category' not registered after Setup")
	}
}

// TestSetup_TypeNamesOfTheBundledCompiler: the names a source can write as
// a type are the ones @lostcityrs/runescript 0.9.4 registers. Both lists are
// from a RUN of it, `[proc,t] def_<name> $v;` for each name: the second list
// is the names it answers with "'<name>' is not a valid type.", the first
// the ones it knows (declarable or not). `any`, `type`, `param` and
// `intparam` are type names in the compiler's later versions and were
// registered here; `ai_walktrigger` is one in 0.9.4 and was not.
func TestSetup_TypeNamesOfTheBundledCompiler(t *testing.T) {
	c := newSetupTestCompiler(semantics.StrictFeatureLevel{})
	c.Setup()
	valid := strings.Fields(`ai_walktrigger area boolean category char component coord dbcolumn dbrow dbtable
		entityoverlay enum fontmetrics graphic hitmark hunt idkit int interface inv jingle label loc locshape long
		mapelement mapzone mesanim midi model movespeed namedobj npc npc_mode npc_stat npc_uid obj overlayinterface
		player_uid proc queue seq softtimer spotanim stat string stringvector struct synth texture timer
		toplevelinterface varbit varp verifyobj walktrigger wma writeinv`)
	invalid := strings.Fields(`any clientscript command constant debugproc error hook idk intparam nosuchtype nothing
		param runescript type unit varn vars`)
	for _, name := range valid {
		if c.TypeManager.FindOrNil(name, false) == nil {
			t.Errorf("%q is not a type name, the reference has it", name)
		}
	}
	for _, name := range invalid {
		if c.TypeManager.FindOrNil(name, false) != nil {
			t.Errorf("%q is a type name, the reference has none", name)
		}
	}
}

func TestSetup_ProcsGate_DisableSkipsProc(t *testing.T) {
	c := newSetupTestCompiler(semantics.StrictFeatureLevel{DisableProcs: true})
	c.Setup()
	if c.TypeManager.FindOrNil("proc", false) != nil {
		t.Error("DisableProcs=true: 'proc' type should NOT be registered")
	}
}

func TestSetup_ProcsGate_DefaultRegistersProc(t *testing.T) {
	c := newSetupTestCompiler(semantics.StrictFeatureLevel{})
	c.Setup()
	if c.TypeManager.FindOrNil("proc", false) == nil {
		t.Error("default: 'proc' type SHOULD be registered")
	}
}

func TestSetup_AddsSymLoadersForKnownCompilerSymbols(t *testing.T) {
	c := newSetupTestCompiler(semantics.StrictFeatureLevel{})
	c.CompilerSymbols["loc"] = &CompilerTypeInfo{Map: map[string]string{}}
	c.Setup()
	hasLoc := false
	for _, l := range c.SymbolLoaders {
		if _, ok := l.(*CompilerTypeInfoLoader); ok {
			hasLoc = true
			break
		}
	}
	if !hasLoc {
		t.Error("CompilerSymbols['loc'] present: expected at least one CompilerTypeInfoLoader")
	}
}

func TestSetup_AddsSymConstantLoader(t *testing.T) {
	c := newSetupTestCompiler(semantics.StrictFeatureLevel{})
	c.CompilerSymbols["constant"] = &CompilerTypeInfo{
		Map: map[string]string{"MAX": "99"},
	}
	c.Setup()
	hasConstantLoader := false
	for _, l := range c.SymbolLoaders {
		if _, ok := l.(*CompilerTypeInfoConstantLoader); ok {
			hasConstantLoader = true
			break
		}
	}
	if !hasConstantLoader {
		t.Error("CompilerSymbols['constant'] present: expected CompilerTypeInfoConstantLoader")
	}
}
