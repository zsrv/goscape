// pkg/pack/compiler/command/debug_dump_handler.go
package command

// DumpCommandHandler is a developer debug command that converts
// `dump(expr1, expr2, ...)` into the joined string `"expr1=<expr1>, expr2=<expr2>, ..."`.
// Mirrors TS debug/DumpCommandHandler.ts.
//
// TypeCheck:
//   - Rejects zero arguments.
//   - Accepts any non-tuple, non-unit type (int or string base type).
//   - Sets expression type to PrimitiveString.
//
// GenerateCode:
//   - Emits LineInstruction.
//   - For each argument: emits PushConstantString("expr="), then visits the expr,
//     then converts to string if needed, and emits separator ","  for non-last args.
//   - Emits JoinString(parts).

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	"github.com/zsrv/goscape/pkg/pack/compiler/codegen"
	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/semantics"
	"github.com/zsrv/goscape/pkg/pack/compiler/symbol"
	"github.com/zsrv/goscape/pkg/pack/compiler/trigger"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

const (
	// dumpDiagInvalidSignature mirrors TS DIAGNOSTIC_INVALID_SIGNATURE.
	dumpDiagInvalidSignature = "Type mismatch: '<unit>' was given but 'any...' was expected."
	// dumpDiagTupleType mirrors TS DIAGNOSTIC_TUPLE_TYPE.
	dumpDiagTupleType = "Unable to dump multi-value types: %s"
	// dumpDiagUnitType mirrors TS DIAGNOSTIC_UNIT_TYPE.
	dumpDiagUnitType = "Unable to debug expression with no return value."
)

// DumpCommandHandler implements DynamicCommandHandler for the `dump` debug command.
type DumpCommandHandler struct{}

// DumpNoTypeError is the TypeError the reference's dump handler ends the
// compile with for an argument that has no type, as node words it.
const DumpNoTypeError = "Cannot read properties of null (reading 'baseType')"

// TypeCheck ports DumpCommandHandler.ts typeCheck verbatim.
func (h *DumpCommandHandler) TypeCheck(ctx *semantics.TypeCheckingContext) {
	args := ctx.Arguments()
	if len(args) == 0 {
		// TS: context.expression.reportError(...). Mirrors NAI-205-D-NO-NODE-REPORT-ERROR.
		diagnostics.ReportErrorAt(ctx.Diagnostics, ctx.Expression(), dumpDiagInvalidSignature)
		ctx.SetType(typ.PrimitiveString)
		return
	}

	for i, arg := range args {
		ctx.CheckArgument(i, typ.MetaAny, false)

		// TS: `const type = arg.type; if (type instanceof TupleType) … else if
		// (type.baseType !== INTEGER && type.baseType !== STRING) …`.
		t := semantics.ExprType(arg)
		if t == nil {
			// An argument left without a type — a jump inside a proc is
			// reported ("Unable to jump to labels from within a proc.") and
			// given none — ends the reference's compile in the TypeError of
			// reading `.baseType` of null, in node's wording. RUN: fixture
			// vectors r-dump-40, r-val-pn-dbg-*.
			panic(DumpNoTypeError)
		}
		if _, ok := t.(*typ.TupleType); ok {
			diagnostics.ReportErrorAt(ctx.Diagnostics, arg, fmt.Sprintf(dumpDiagTupleType, t.Representation()))
		} else if base, ok := t.BaseType(); !ok || base != typ.BaseVarInteger && base != typ.BaseVarString {
			// The message has no placeholder for the representation it is
			// given, and util.format appends an argument it has no place for:
			// "Unable to debug expression with no return value. long" (RUN:
			// r-val-ln-long-03).
			diagnostics.ReportErrorAt(ctx.Diagnostics, arg, dumpDiagUnitType+" %s", t.Representation())
		}
	}

	ctx.SetType(typ.PrimitiveString)
}

// GenerateCode ports DumpCommandHandler.ts generateCode verbatim.
// Emits: LineInstruction + per-arg (PushConstantString("name=") + expr + toString) +
// separator + JoinString(parts).
// Mirrors TS L44-L70.
func (h *DumpCommandHandler) GenerateCode(ctx semantics.CodeGenContext) bool {
	cgc := ctx.(*codegen.CodeGeneratorContext)

	cgc.LineInstruction(cgc.Expression)

	parts := 0
	args := cgc.Arguments()

	for i, arg := range args {
		argString := dumpExprText(arg)

		// Emit the "expr=" prefix string.
		cgc.Instruction(codegen.PushConstantString, argString+"=", noSource)
		parts++

		// Evaluate the expression.
		cgc.VisitNode(arg)

		// Convert to string if needed. Mirrors TS L60-L62.
		h.typeToString(cgc, semantics.ExprType(arg))

		// Separator ", " for non-last args. Mirrors TS L63-L66.
		if i != len(args)-1 {
			cgc.Instruction(codegen.PushConstantString, ", ", noSource)
			parts++
		}
	}

	// Emit JoinString(parts). Mirrors TS L69.
	cgc.Instruction(codegen.JoinString, parts, noSource)

	return true
}

// typeToString emits the conversion command for the given type. Mirrors TS
// DumpCommandHandler.typeToString (L72-L88).
//
// For PrimitiveString: looks up and emits `escape`.
// For BaseVarInteger: looks up and emits `toString`.
// Other types panic (mirrors TS `throw new Error(...)`).
func (h *DumpCommandHandler) typeToString(cgc *codegen.CodeGeneratorContext, t typ.Type) {
	if t == nil {
		return
	}

	var convName string
	if t == typ.PrimitiveString {
		convName = "escape"
	} else if base, ok := t.BaseType(); ok && base == typ.BaseVarInteger {
		convName = "toString"
	} else {
		// Unsupported type: mirrors TS `throw new Error(...)`.
		// In production this is a pre-validated path; panic preserves the contract.
		panic(fmt.Sprintf("DumpCommandHandler.typeToString: unsupported type %v", t))
	}

	// Look up the conversion command in the root symbol table.
	// Mirrors TS: context.rootTable.find(SymbolType.serverScript(CommandTrigger), name).
	convSym := cgc.SymbolTable.Find(
		symbol.SymbolTypeServerScript(trigger.CommandTrigger),
		convName,
	)
	if convSym != nil {
		cgc.Instruction(codegen.Command, convSym, noSource)
	}
}

// dumpExprText is what dump calls an expression: ExpressionGenerator.ts.
//
// Its visit method calls the one for the node and does not return what that
// gives, so that everything inside of another expression is "undefined":
// `dump($i)` gives "$undefined=1". What it has no method for ends the
// compile. RUN: fixture vectors r-dump-decl-*.
func dumpExprText(expr ast.Expression) string {
	switch e := expr.(type) {
	case *ast.ArithmeticExpression:
		return dumpInner(e.Left) + " " + e.Operator.Text + " " + dumpInner(e.Right)
	case *ast.CalcExpression:
		return "calc" + dumpInner(e.Expression)
	case *ast.CommandCallExpression:
		name := "~undefined"
		if len(e.Arguments) == 0 {
			return name
		}
		for _, arg := range e.Arguments {
			dumpInner(arg)
		}
		return name + "()" // joining what is undefined gives nothing
	case *ast.LocalVariableExpression:
		return "$undefined"
	case *ast.GameVariableExpression:
		return "%undefined"
	case *ast.ConstantVariableExpression:
		return "^undefined"
	case *ast.CharacterLiteral:
		return "'" + e.Value + "'"
	case *ast.NullLiteral:
		return "null"
	case *ast.StringLiteral:
		return `"` + e.Value + `"`
	case *ast.IntegerLiteral:
		switch e.Radix {
		case ast.RadixHexadecimal:
			return "0x" + e.Value
		case ast.RadixBinary:
			return "0b" + e.Value
		}
		return e.Value
	case *ast.CoordLiteral:
		return strconv.Itoa(int(e.Value))
	case *ast.BooleanLiteral:
		return strconv.FormatBool(e.Value)
	case *ast.JoinedStringExpression:
		var text strings.Builder
		text.WriteString(`"`)
		for _, part := range e.Parts {
			if inner, ok := part.(*ast.ExpressionStringPart); ok {
				dumpInner(inner.Expression)
			}
			text.WriteString("undefined")
		}
		return text.String() + `"`
	case *ast.Identifier:
		return e.Text
	case *ast.ProcCallExpression:
		panic(dumpNotImplemented + "De")
	case *ast.ParenthesizedExpression:
		panic(dumpNotImplemented + "St")
	}
	panic(fmt.Sprintf(dumpNotImplemented+"%T", expr))
}

// dumpNotImplemented begins the text of AstVisitor.visitNode's Error; the
// name of the node's class follows, as it is in the released compiler.
const dumpNotImplemented = "Not implemented: "

// dumpInner is ExpressionGenerator.ts's visit.
func dumpInner(expr ast.Expression) string {
	dumpExprText(expr)
	return "undefined"
}
