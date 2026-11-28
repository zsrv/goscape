// pkg/pack/compiler/command/register.go — canonical dynamic-command registry.
// Ports TS ServerScriptCompiler.setupDefaultTypeCheckers
// (ServerScriptCompiler.ts L84-L201).
package command

import (
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
	"github.com/zsrv/goscape/pkg/pack/compiler/semantics"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

// RegisterAllDynCommands invokes register(name, handler) once per known
// dynamic command. The register callback adopts each handler — typically by
// inserting into a map[string]semantics.DynamicCommandHandler that is
// passed to both TypeChecker and CodeGenerator constructors. Mirrors TS
// addDynamicCommandHandler-call sites in setupDefaultTypeCheckers.
//
// features.DisableX gates per-handler registration so the compiler can
// honor a feature-disabled cache build. Mirrors TS
// ServerScriptCompiler.setup() L84-212 per-feature `if features.X` blocks.
func RegisterAllDynCommands(
	tm *typ.TypeManager,
	features semantics.StrictFeatureLevel,
	register func(name string, h semantics.DynamicCommandHandler),
) {
	queueType := tm.FindOrNil("queue", false)
	timerType := tm.FindOrNil("timer", false)
	softTimerType := tm.FindOrNil("softtimer", false)

	// queue / .queue / weakqueue / .weakqueue / strongqueue / .strongqueue.
	// Mirrors TS L87-L94.
	for _, name := range []string{"queue", ".queue", "weakqueue", ".weakqueue", "strongqueue", ".strongqueue"} {
		register(name, NewQueueCommandHandler(queueType))
	}

	// queue* vararg variants. Mirrors TS L95-L102.
	// Gated on features.DisableQueueTyped per TS L95-102.
	if !features.DisableQueueTyped {
		for _, name := range []string{"queue*", ".queue*", "weakqueue*", ".weakqueue*", "strongqueue*", ".strongqueue*"} {
			register(name, NewQueueVarArgCommandHandler(queueType))
		}
	}

	// longqueue / .longqueue + vararg variants. Mirrors TS L103-L110.
	for _, name := range []string{"longqueue", ".longqueue"} {
		register(name, NewLongQueueCommandHandler(queueType))
	}
	// Gated on features.DisableQueueTyped per TS L108-110.
	if !features.DisableQueueTyped {
		for _, name := range []string{"longqueue*", ".longqueue*"} {
			register(name, NewLongQueueVarArgCommandHandler(queueType))
		}
	}

	// settimer / .settimer. Mirrors TS L111-L116.
	for _, name := range []string{"settimer", ".settimer"} {
		register(name, NewTimerCommandHandler(timerType))
	}
	// softtimer / .softtimer. Mirrors TS L117-L122.
	for _, name := range []string{"softtimer", ".softtimer"} {
		register(name, NewTimerCommandHandler(softTimerType))
	}

	// loc/npc/obj _param variants. Mirrors TS L104-L113 — the lc/nc/oc shapes
	// take a leading entity argument typed via the constructor; the .._param
	// shapes (loc_param/npc_param/obj_param) use the active pointer and take
	// only the param-ref argument.
	//
	// Retires NAI-207-D-PARAM-NO-CONSTRAINT: ScriptVarLoc/Npc/Obj/Struct
	// constants exist now, so the nil-constraint workaround is no longer
	// needed. Required for real content packs — bare `oc_param($obj, $param)`
	// calls fail type-check without the OBJ constraint because the handler's
	// expected-tuple collapses from [obj, param<T>] to just [param<T>],
	// reporting an `'obj,param<T>' was given but 'param' was expected'`
	// length-mismatch instead of accepting the call.
	register("lc_param", NewParamCommandHandler(typ.ScriptVarLoc))
	register("loc_param", NewParamCommandHandler(nil))
	register("nc_param", NewParamCommandHandler(typ.ScriptVarNpc))
	register("npc_param", NewParamCommandHandler(nil))
	register("oc_param", NewParamCommandHandler(typ.ScriptVarObj))
	register("obj_param", NewParamCommandHandler(nil))

	// enum. Mirrors TS L123-L125.
	// Gated on features.DisableEnums per TS L123-125.
	if !features.DisableEnums {
		register("enum", &EnumCommandHandler{})
	}

	// struct_param. Mirrors TS L126-L128 — gated on features.DisableStructs.
	if !features.DisableStructs {
		register("struct_param", NewParamCommandHandler(typ.ScriptVarStruct))
	}

	// db_find / db_find_refine / db_find_with_count / db_find_refine_with_count /
	// db_getfield. Mirrors TS L129-L155.
	// Gated on features.DisableDBTables per TS L129-155.
	if !features.DisableDBTables {
		register("db_find", NewDbFindCommandHandler(false))
		register("db_find_refine", NewDbFindCommandHandler(false))
		register("db_find_with_count", NewDbFindCommandHandler(true))
		register("db_find_refine_with_count", NewDbFindCommandHandler(true))
		register("db_getfield", &DbGetFieldCommandHandler{})
	}

	// debug commands. Mirrors TS L156-L160.
	register("dump", &DumpCommandHandler{})
	register("script", &ScriptCommandHandler{})
}

// noSource is the source of an instruction a command handler emits itself:
// none. The reference's handlers call `context.instruction(opcode, operand)`
// without the third argument (QueueVarArgCommandHandler.ts:48,
// DbFindCommandHandler.ts:66, DumpCommandHandler.ts:53 … at runescript
// 0.9.4), and an instruction without a source starts no entry in the
// script's line table (BaseScriptWriter.ts:226-230). goscape gave these
// instructions the call's source, which starts an entry whenever the
// instruction before is of another line — a call whose last argument is on
// another line than its name, or is a constant (whose expansion carries the
// line before).
var noSource = lexer.NodeSourceLocation{}
