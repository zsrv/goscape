// pkg/pack/compiler/command/cohort_b_test.go
package command

import (
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/codegen"
	"github.com/zsrv/goscape/pkg/pack/compiler/semantics"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

// TestCohortB_HandlersSatisfyInterface compile-time-pins that each cohort B
// handler satisfies semantics.DynamicCommandHandler.
func TestCohortB_HandlersSatisfyInterface(t *testing.T) {
	var _ semantics.DynamicCommandHandler = NewDbFindCommandHandler(false)
	var _ semantics.DynamicCommandHandler = NewQueueVarArgCommandHandler(typ.PrimitiveInt)
	var _ semantics.DynamicCommandHandler = NewLongQueueVarArgCommandHandler(typ.PrimitiveLong)
	var _ semantics.DynamicCommandHandler = NewTimerCommandHandler(typ.PrimitiveInt)
	var _ semantics.DynamicCommandHandler = (*DumpCommandHandler)(nil)
	var _ semantics.DynamicCommandHandler = (*ScriptCommandHandler)(nil)
	_ = codegen.CodeGenerator{} // ensure codegen import used
}

// TestDbFind_WithCount_Matches254 pins the 254 registration: db_find and
// db_find_refine use withCount=FALSE (MetaType.Unit return — no
// POP_INT_DISCARD in statement context), per RuneScriptTS b8c3388
// ServerScriptCompiler.ts:187-188 + DbFindCommandHandler.ts:41. Only the
// *_with_count variants return PrimitiveInt (:189-190).
//
// History: the rev-244 port pinned withCount=true for all four from the
// RuneScriptKt-26 lineage (ClientScriptCompiler.kt L88-89, B6 Class-2).
// The 254 reference script.dat refutes that for the plain variants — the
// T23 full-tree gate showed goscape's extra POP_INT_DISCARD in ~50 scripts.
func TestDbFind_WithCount_Matches254(t *testing.T) {
	// verify that the handlers registered for db_find / db_find_refine have
	// withCount=false (MetaUnit return, no discard).
	for _, name := range []string{"db_find", "db_find_refine"} {
		h := dbFindHandlerForName(name)
		if h == nil {
			t.Fatalf("%s: handler not registered", name)
		}
		if h.withCount {
			t.Errorf("%s: withCount=true, want false (RuneScriptTS b8c3388 ServerScriptCompiler.ts:187-188: Unit return, no POP_INT_DISCARD)", name)
		}
	}
	// verify that db_find_with_count / db_find_refine_with_count still use withCount=true.
	for _, name := range []string{"db_find_with_count", "db_find_refine_with_count"} {
		h := dbFindHandlerForName(name)
		if h == nil {
			t.Fatalf("%s: handler not registered", name)
		}
		if !h.withCount {
			t.Errorf("%s: withCount=false, want true", name)
		}
	}
}

// dbFindHandlerForName registers all dynamic commands and returns the
// DbFindCommandHandler registered under name, or nil.
func dbFindHandlerForName(name string) *DbFindCommandHandler {
	// Build a minimal type manager with the three MetaScript types RegisterAllDynCommands looks up.
	tm := typ.NewTypeManager()
	for _, n := range []string{"queue", "timer", "softtimer"} {
		_ = tm.Register(n, typ.NewMetaScript(n, typ.MetaAny, typ.MetaNothing))
	}
	var found *DbFindCommandHandler
	RegisterAllDynCommands(tm, semantics.StrictFeatureLevel{}, func(n string, h semantics.DynamicCommandHandler) {
		if n == name {
			if dbh, ok := h.(*DbFindCommandHandler); ok {
				found = dbh
			}
		}
	})
	return found
}
