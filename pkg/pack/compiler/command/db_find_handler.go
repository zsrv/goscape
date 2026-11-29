// pkg/pack/compiler/command/db_find_handler.go
package command

// DbFindCommandHandler handles dynamic type-checking and code generation for
// the `db_find` and `db_find_refine` commands. Mirrors the pinned jar's
// DbFindCommandHandler.
//
// The handler:
//  1. Checks arg 0 as a dbcolumn<any> type (the column to search in).
//  2. Uses the column's inner type to type-hint arg 1 (the key value).
//  3. Rejects Tuple inner types with a diagnostic.
//  4. Sets the expression type to PrimitiveInt (withCount) or MetaUnit.
//
// GenerateCode:
//  1. Emits all arguments via VisitNode.
//  2. Emits PushConstantInt(stackType) — the BaseVarType of the column's inner type.
//  3. Emits Command.

import (
	"github.com/zsrv/goscape/pkg/pack/compiler/codegen"
	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
	"github.com/zsrv/goscape/pkg/pack/compiler/semantics"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

// DbFindCommandHandler implements DynamicCommandHandler for `db_find` and
// `db_find_refine`.
type DbFindCommandHandler struct {
	// withCount determines whether the expression returns an int (true) or unit.
	// Mirrors TS DbFindCommandHandler.withCount.
	withCount bool
}

// NewDbFindCommandHandler constructs a DbFindCommandHandler.
// The pinned jar constructs it with withCount=true for both commands.
func NewDbFindCommandHandler(withCount bool) *DbFindCommandHandler {
	return &DbFindCommandHandler{withCount: withCount}
}

// dbFindColumnAny is a dbcolumn<any> sentinel for the first argument hint.
// Mirrors TS `new DbColumnType(MetaType.Any)`.
var dbFindColumnAny = typ.NewDbColumnType(typ.MetaAny)

// dbFindNothingColumn is what the pinned jar's db_find code generator throws
// for a column of the type `nothing`.
const dbFindNothingColumn = "java.lang.ClassCastException: class me.filby.neptune.runescript.compiler.type.MetaType$Nothing cannot be cast to class " +
	"me.filby.neptune.serverscript.compiler.type.DbColumnType (me.filby.neptune.runescript.compiler.type.MetaType$Nothing and " +
	"me.filby.neptune.serverscript.compiler.type.DbColumnType are in unnamed module of loader 'app')"

// TypeCheck ports DbFindCommandHandler.ts typeCheck verbatim.
func (h *DbFindCommandHandler) TypeCheck(ctx *semantics.TypeCheckingContext) {
	// Check arg 0 as a dbcolumn<any>; extract the column's inner type.
	columnExpr := ctx.CheckArgument(0, dbFindColumnAny, false)

	// Type-hint the key argument using the dbcolumn's inner type, if resolved.
	var keyType typ.Type
	if columnExpr != nil {
		if t := semantics.ExprType(columnExpr); t != nil {
			if inner, ok := typ.IsDbColumnType(t); ok {
				keyType = inner
			}
		}
	}
	ctx.CheckArgument(1, keyType, false)

	// Build the expected tuple: (dbcolumn<keyType>, keyType).
	colHint := keyType
	if colHint == nil {
		colHint = typ.MetaAny
	}
	expected := typ.TupleFromList([]typ.Type{
		typ.NewDbColumnType(colHint),
		colHint,
	})

	// Check that the key type is not a Tuple type. Mirrors TS L31-38:
	// if (keyType instanceof TupleType) { columnExpr.reportError(...) }
	// else { context.checkArgumentTypes(expectedTypes); }
	if _, ok := keyType.(*typ.TupleType); ok {
		// TS reports the error on columnExpr and skips checkArgumentTypes.
		// Mirrors NAI-205-D-NO-NODE-REPORT-ERROR.
		if columnExpr != nil {
			diagnostics.ReportErrorAt(ctx.Diagnostics, columnExpr, "Tuple columns are not supported.")
		}
	} else {
		ctx.CheckArgumentTypes(expected, true, false)
	}

	// Set the return type.
	if h.withCount {
		ctx.SetType(typ.PrimitiveInt)
	} else {
		ctx.SetType(typ.MetaUnit)
	}
}

// GenerateCode ports DbFindCommandHandler.ts generateCode verbatim.
// Emits: args + PushConstantInt(stackType) + Command.
// stackType is the int value of the column inner's BaseVarType.
// Mirrors TS L44-L60.
func (h *DbFindCommandHandler) GenerateCode(ctx semantics.CodeGenContext) bool {
	cgc := ctx.(*codegen.CodeGeneratorContext)

	args := cgc.Arguments()

	// Extract the column inner's BaseVarType from arg 0's resolved type. The
	// jar: `(arguments[0].type as DbColumnType).inner.baseType`
	// (DbFindCommandHandler.kt:43) — a cast that fails for the one other type
	// the type check lets through, `nothing`. RUN: `db_find(@l, 1);` in a
	// label script ends the jar in dbFindNothingColumn (testdata/vectors245.2
	// q-l-db0-00, q-l-dbf-*).
	var stackType typ.BaseVarType
	if len(args) > 0 {
		if t := semantics.ExprType(args[0]); t != nil {
			if inner, ok := typ.IsDbColumnType(t); ok {
				if base, ok2 := inner.BaseType(); ok2 {
					stackType = base
				}
			} else if t == typ.MetaNothing {
				panic(dbFindNothingColumn)
			}
		}
	}

	// Emit all arguments.
	for _, arg := range args {
		cgc.VisitNode(arg)
	}

	// Emit the stack type as an integer constant. Mirrors TS L57:
	// context.instruction(Opcode.PushConstantInt, stackType).
	// pushed with no line of its own, as the vararg handlers' type codes are
	// (the jar's handler has no lineInstruction before it; RUN:
	// testdata/vectors245.2 r-ltab-40, -50 …)
	cgc.Instruction(codegen.PushConstantInt, int(stackType), lexer.NodeSourceLocation{})

	// Emit the Command.
	cgc.Command()

	return true
}
