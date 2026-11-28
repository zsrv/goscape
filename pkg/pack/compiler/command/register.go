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
	// db_getfield.
	//
	// 254 (RuneScriptTS b8c3388 ServerScriptCompiler.ts:187-190): db_find and
	// db_find_refine register with withCount=FALSE → MetaType.Unit return →
	// NO Discard in statement context (DbFindCommandHandler.ts:41). Only the
	// *_with_count variants return PrimitiveInt. The rev-244 era pinned
	// withCount=true for all four from the RuneScriptKt-26 lineage
	// (ClientScriptCompiler.kt L88-89, the B6 Class-2 fix); the 254 reference
	// script.dat proves the TS compiler is authoritative here — goscape's
	// extra POP_INT_DISCARD after every statement-context db_find produced
	// +3 bytes and +1 instruction of branch-offset drift in ~50 scripts
	// (caught by the T23 full-tree gate).
	//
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

// noSource is the source location of the instructions a handler emits
// itself — the type string of a queue or timer, db_find's stack type, the
// pieces of a dump, a placeholder's value. The TS handlers call
// `context.instruction(opcode, operand)` without the optional source, and
// the writer's line table (BaseScriptWriter.generateLineNumberTable) only
// starts an entry at an instruction that has one: such an instruction stays
// on the line of the one before it, and the command that follows — emitted
// with the expression's source — is where the line changes back. goscape
// gave these instructions the expression's source, which moved the entry one
// instruction up whenever the argument before it came from another line (an
// argument list over several lines, a constant: its text is parsed as line
// 1). RUN: fixture vectors g3-01249, r-line-*.
var noSource lexer.NodeSourceLocation
