// pkg/pack/compiler/runescript/binary_writer.go
package runescript

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	"github.com/zsrv/goscape/pkg/pack/compiler/codegen"
	"github.com/zsrv/goscape/pkg/pack/compiler/symbol"
	"github.com/zsrv/goscape/pkg/pack/compiler/trigger"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
	"github.com/zsrv/goscape/pkg/pack/compiler/writer"
)

// BinaryOutput is the abstract hook for the file-output sink. TS uses an
// abstract `outputScript(script, data)` method on BinaryScriptWriter; goscape
// hoists it to an interface field so concrete sinks (binary file, JagFile,
// etc.) can be injected without subclassing.
//
// NAI-209-D-BINARYOUTPUT-INTERFACE.
type BinaryOutput interface {
	OutputScript(script *codegen.RuneScript, data []byte)
}

// BinaryScriptWriter implements writer.OpcodeWriter and produces a binary
// script blob for each RuneScript handed to Write(). Mirrors TS
// BinaryScriptWriter.ts.
type BinaryScriptWriter struct {
	IdProvider writer.IdProvider
	Output     BinaryOutput

	// SourceRoots are the absolute directories the compiler walked for
	// scripts. Each script's recorded source name is made relative to the
	// first root containing it, so packing the same sources twice agrees
	// byte for byte no matter where the tree was checked out — otherwise a
	// clone into `mktemp -d` gives every build a different pack digest.
	//
	// DEVIATION from Engine-TS, which records the path as its compiler
	// walked it: the absolute scripts directory of the machine that packed
	// (`path.resolve("../content/scripts")` from the engine directory) and
	// the file below it. RUN over the whole 225 content: the reference
	// pack's script.dat and goscape's hold the same 8,032 scripts with the
	// same bytes but for this string — the reference's is goscape's with that
	// directory in front, 67 bytes a script on the machine it was packed on,
	// which is the whole difference in size of the two files (and, each
	// script's length being in script.idx, of every entry there). The first
	// script's path starts at byte 26 of script.dat. Engine-TS reads the
	// field for one thing, the file name in a script error
	// (ScriptFile.fileName, `path.basename`), which is the same either way.
	// TestReferenceContent_ScriptsButForTheSourcePath holds goscape to this.
	// A writer with no roots (every sink that builds its own
	// BinaryScriptWriter) keeps the TS behaviour.
	SourceRoots []string

	ctx *BinaryScriptWriterContext // set per Write() call

	// err is the first error met while writing the current script (see
	// resolveSwitchKey); Write returns it instead of emitting the script.
	err error
}

// UnsupportedSwitchKeyError is what the compiler this pin runs,
// @lostcityrs/runescript 0.9.4, throws for a switch case key its binary
// writer has no encoding for — in practice a boolean, from `case true :` /
// `case false :` in a switch_boolean. Its BinaryScriptWriter.findCaseKeyValue
// is
//
//	if (typeof key === 'number') return key;
//	return this.idProvider.get(key);
//
// and the id provider, which knows no symbol `true`, ends in
//
//	throw Error(`Unable to find id for '${key}'.`);
//
// so CompileServerScript throws out of its write loop: run under bun over the
// reference content plus one script with a boolean switch,
//
//	error: Unable to find id for 'true'.
//	    at get ... at writeSwitch ... at write ... at compile ... at run
//
// with the text of whichever case is written first. Error reproduces that
// message.
type UnsupportedSwitchKeyError struct {
	Key any
}

func (e *UnsupportedSwitchKeyError) Error() string {
	return fmt.Sprintf("Unable to find id for '%v'.", e.Key)
}

// Compile-time check that BinaryScriptWriter satisfies OpcodeWriter.
var _ writer.OpcodeWriter = (*BinaryScriptWriter)(nil)

// NewBinaryScriptWriter constructs a writer bound to idp + output.
func NewBinaryScriptWriter(idp writer.IdProvider, output BinaryOutput) *BinaryScriptWriter {
	return &BinaryScriptWriter{IdProvider: idp, Output: output}
}

// Write is the public entry-point: compute the lookup key, drive the
// dispatch through writer.WriteScript, then call Finish + emit via Output.
//
// It returns an error, and emits nothing for the script, when the script
// cannot be encoded: the one such case is an UnsupportedSwitchKeyError. The
// caller stops there, as the thrown Error stops the TS write loop.
func (b *BinaryScriptWriter) Write(script *codegen.RuneScript) error {
	b.ctx = NewBinaryScriptWriterContext(script, b.generateLookupKey(script))
	b.ctx.SourceName = relativeSourceName(b.SourceRoots, script.SourceName)
	b.err = nil
	writer.WriteScript(b, b.ctx.BaseContext, script)
	if b.err != nil {
		return fmt.Errorf("%s (%s): %w", script.FullName, b.ctx.SourceName, b.err)
	}
	data := b.ctx.Finish()
	if b.Output != nil {
		b.Output.OutputScript(script, data)
	}
	return nil
}

// relativeSourceName returns sourceName relative to the first root that
// contains it, in slash form so a pack built on Windows matches one built on
// Unix. sourceName is returned unchanged when no root contains it — including
// when roots is empty — rather than as a "../.." path escaping the root.
func relativeSourceName(roots []string, sourceName string) string {
	for _, root := range roots {
		rel, err := filepath.Rel(root, sourceName)
		if err != nil {
			continue
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		return filepath.ToSlash(rel)
	}
	return sourceName
}

// =============================================================================
// OpcodeWriter implementation
// =============================================================================

func (b *BinaryScriptWriter) EnterBlock(*codegen.Block) {} // TS L87-89 NO-OP

func (b *BinaryScriptWriter) WritePushConstantInt(value int32) {
	b.ctx.Instruction(writer.OpPushConstantInt, value)
}

func (b *BinaryScriptWriter) WritePushConstantString(value string) {
	b.ctx.InstructionString(writer.OpPushConstantString, value)
}

// WritePushConstantLong is the reference's
// `throw new Error('Not supported.')` (BinaryScriptWriter.ts:100 at
// runescript 0.9.4), text included: the server writer has no long constant.
// NAI-209-D-PUSHLONG-PANIC.
func (b *BinaryScriptWriter) WritePushConstantLong(int64) {
	panic("Not supported.")
}

// WritePushConstantSymbol handles three arms (TS L103-120):
//   - LocalVariableSymbol → variable id
//   - BasicSymbol whose Type is MetaType.Type → take the inner type's char code
//   - any other → IdProvider.Get
func (b *BinaryScriptWriter) WritePushConstantSymbol(sym symbol.Symbol) {
	var id int32
	switch s := sym.(type) {
	case *symbol.LocalVariableSymbol:
		id = int32(writer.GetVariableId(b.ctx.Script.Locals, s))
	case *symbol.BasicSymbol:
		if inner, ok := typ.IsMetaWrapping(s.Type); ok {
			// BinaryScriptWriter.ts:108-114 at 0.9.4: `type.inner.code.charCodeAt(0)`,
			// else the throw below — its text is the reference's, typo and
			// "[object Object]" (a type without a code prints as that) included.
			code, hasCode := typ.JSCharCode(inner)
			if !hasCode {
				panic("Type has chno code: [object Object].")
			}
			id = int32(code)
		} else {
			id = int32(b.IdProvider.Get(sym))
		}
	default:
		id = int32(b.IdProvider.Get(sym))
	}
	b.ctx.Instruction(writer.OpPushConstantInt, id)
}

func (b *BinaryScriptWriter) WritePushLocalVar(s *symbol.LocalVariableSymbol) {
	id := int32(writer.GetVariableId(b.ctx.Script.Locals, s))
	op := localVarOpcode(s, true)
	b.ctx.Instruction(op, id)
}

func (b *BinaryScriptWriter) WritePopLocalVar(s *symbol.LocalVariableSymbol) {
	id := int32(writer.GetVariableId(b.ctx.Script.Locals, s))
	op := localVarOpcode(s, false)
	b.ctx.Instruction(op, id)
}

func localVarOpcode(s *symbol.LocalVariableSymbol, push bool) *writer.ServerScriptOpcode {
	if _, isArr := s.Type.(*typ.ArrayType); isArr {
		if push {
			return writer.OpPushArrayInt
		}
		return writer.OpPopArrayInt
	}
	bt, _ := s.Type.BaseType()
	switch bt {
	case typ.BaseVarString:
		if push {
			return writer.OpPushStringLocal
		}
		return writer.OpPopStringLocal
	case typ.BaseVarInteger:
		if push {
			return writer.OpPushIntLocal
		}
		return writer.OpPopIntLocal
	}
	// BinaryScriptWriter.ts:133 / :150 at 0.9.4:
	// `throw new Error(`Unsupported local variable type: ${symbol.type}.`)`.
	// Only a long local gets here, and a type object prints as
	// "[object Object]" there; the text is the reference's as RUN.
	panic("Unsupported local variable type: [object Object].")
}

func (b *BinaryScriptWriter) WritePushVar(s *symbol.BasicSymbol, dot bool) {
	id := b.IdProvider.Get(s)
	op := varOpcode(s, true)
	operand := int32(id)
	if dot {
		operand += 1 << 16
	}
	b.ctx.Instruction(op, operand)
}

func (b *BinaryScriptWriter) WritePopVar(s *symbol.BasicSymbol, dot bool) {
	id := b.IdProvider.Get(s)
	op := varOpcode(s, false)
	operand := int32(id)
	if dot {
		operand += 1 << 16
	}
	b.ctx.Instruction(op, operand)
}

func varOpcode(s *symbol.BasicSymbol, push bool) *writer.ServerScriptOpcode {
	switch s.Type.(type) {
	case *typ.VarPlayerType:
		if push {
			return writer.OpPushVarp
		}
		return writer.OpPopVarp
	case *typ.VarBitType:
		if push {
			return writer.OpPushVarbit
		}
		return writer.OpPopVarbit
	case *typ.VarNpcType:
		if push {
			return writer.OpPushVarn
		}
		return writer.OpPopVarn
	case *typ.VarSharedType:
		if push {
			return writer.OpPushVars
		}
		return writer.OpPopVars
	}
	panic(fmt.Sprintf("BinaryScriptWriter: unsupported variable type %v", s.Type))
}

func (b *BinaryScriptWriter) WriteDefineArray(s *symbol.LocalVariableSymbol) {
	id := writer.GetVariableId(b.ctx.Script.Locals, s)
	arr, ok := s.Type.(*typ.ArrayType)
	if !ok {
		panic(fmt.Sprintf("BinaryScriptWriter: WriteDefineArray on non-ArrayType %v", s.Type))
	}
	// BinaryScriptWriter.ts:207-214 at 0.9.4: `arrayType.inner.code.charCodeAt(0)`.
	code, hasCode := typ.JSCharCode(arr.Inner())
	if !hasCode {
		panic("Type has no char code: [object Object].")
	}
	operand := int32((id << 16) | code)
	b.ctx.Instruction(writer.OpDefineArray, operand)
}

func (b *BinaryScriptWriter) WriteSwitch(table *codegen.SwitchTable) {
	b.ctx.Switch(table.ID, func() int {
		total := 0
		for _, c := range table.Cases() {
			jumpLocation, ok := b.ctx.JumpTable[c.Label]
			if !ok {
				panic(fmt.Sprintf("BinaryScriptWriter: label %q not in jump table", c.Label.Name))
			}
			relativeJump := int32(jumpLocation - b.ctx.CurIndex - 1)
			for _, key := range c.Keys {
				b.ctx.SwitchCase(b.resolveSwitchKey(key), relativeJump)
				total++
			}
		}
		return total
	})
}

// SwitchKeyOutOfRangeError is what the compiler this pin runs,
// @lostcityrs/runescript 0.9.4, throws for a switch case key outside the int
// range (`case 4294967297 :`, `case 0xffffffff :`). An integer literal is a
// JavaScript number there and is never range-checked; as an instruction
// operand it is wrapped to 32 bits, but the switch table is written with a
// range-checked write, which throws out of CompileServerScript's write loop.
// RUN under bun over a one-script tree:
//
//	The value of "value" is out of range. It must be >= -2147483648 and <= 2147483647. Received 4294967297
//
// The key is printed as JavaScript prints a number: `Received 1e+21` for
// `case 1000000000000000000000 :`, `Received 1.2345678901234568e+29` for a
// thirty-digit key (both RUN).
type SwitchKeyOutOfRangeError struct{ Key float64 }

func (e *SwitchKeyOutOfRangeError) Error() string {
	return `The value of "value" is out of range. It must be >= -2147483648 and <= 2147483647. Received ` + ast.JSNumberString(e.Key)
}

// resolveSwitchKey ports BinaryScriptWriter.findCaseKeyValue. Numeric keys
// flow through; symbol keys are mapped via IdProvider.
//
// A boolean key has no encoding in the compiler this pin runs (see
// UnsupportedSwitchKeyError). It is recorded as the script's error — the
// first one wins, as the first one is what TS throws on — and Write
// reports it; the 0 returned here is never emitted. It used to fall through
// to the panic below, which took the packer down instead of failing the
// build.
func (b *BinaryScriptWriter) resolveSwitchKey(key any) int32 {
	switch v := key.(type) {
	case int:
		return int32(v)
	case int32:
		return v
	case symbol.Symbol:
		return int32(b.IdProvider.Get(v))
	case bool, string:
		// a boolean literal's key is the boolean, a character literal's
		// its one-character string: neither is a number, so both go to the
		// id provider, which has no such symbol (RUN: `case 'a' :` in a
		// switch_char is "Unable to find id for 'a'.")
		if b.err == nil {
			b.err = &UnsupportedSwitchKeyError{Key: v}
		}
		return 0
	case float64:
		if b.err == nil {
			b.err = &SwitchKeyOutOfRangeError{Key: v}
		}
		return 0
	}
	panic(fmt.Sprintf("BinaryScriptWriter: unsupported switch key %T", key))
}

func (b *BinaryScriptWriter) WriteBranch(opcode codegen.Opcode, label *codegen.Label) {
	op, ok := branchOpcode(opcode)
	if !ok {
		// BinaryScriptWriter.ts:277 at runescript 0.9.4, `${opcode}` of an object
		// included. The server writer has no opcode for the obj and long
		// branches; a comparison of strings reaches here when one side is a
		// jump (`if ("a" = @l)`), which the type checker lets pass (RUN).
		panic("Unsupported opcode: [object Object].")
	}
	jumpLocation, ok := b.ctx.JumpTable[label]
	if !ok {
		panic(fmt.Sprintf("BinaryScriptWriter: label %q not in jump table", label.Name))
	}
	operand := int32(jumpLocation - b.ctx.CurIndex - 1)
	b.ctx.Instruction(op, operand)
}

// branchOpcode maps a codegen.Opcode to the matching ServerScriptOpcode.
// Returns (nil, false) for non-branch inputs. Mirrors TS L251-278.
//
// NAI-209-D-LONGBRANCH-OBJBRANCH-PANIC: LongBranch*/ObjBranch* opcodes are
// emitted by codegen but have no ServerScriptOpcode mapping (TS throws the
// same `Unsupported opcode` error). Reaching this case at runtime indicates
// a script using long or obj comparison expressions, which the current
// binary format does not encode.
func branchOpcode(opcode codegen.Opcode) (*writer.ServerScriptOpcode, bool) {
	switch opcode {
	case codegen.Branch:
		return writer.OpBranch, true
	case codegen.BranchNot:
		return writer.OpBranchNot, true
	case codegen.BranchEquals:
		return writer.OpBranchEquals, true
	case codegen.BranchLessThan:
		return writer.OpBranchLessThan, true
	case codegen.BranchGreaterThan:
		return writer.OpBranchGreaterThan, true
	case codegen.BranchLessThanOrEquals:
		return writer.OpBranchLessThanOrEquals, true
	case codegen.BranchGreaterThanOrEquals:
		return writer.OpBranchGreaterThanOrEquals, true
	}
	return nil, false
}

func (b *BinaryScriptWriter) WriteJoinString(count int) {
	b.ctx.Instruction(writer.OpJoinString, int32(count))
}

func (b *BinaryScriptWriter) WriteDiscard(baseType typ.BaseVarType) {
	switch baseType {
	case typ.BaseVarInteger:
		b.ctx.Instruction(writer.OpPopIntDiscard, 0)
	case typ.BaseVarString:
		b.ctx.Instruction(writer.OpPopStringDiscard, 0)
	default:
		// BinaryScriptWriter.ts:303 at runescript 0.9.4
		panic("Unsupported base type: " + typ.JSBaseType(baseType, true) + ".")
	}
}

func (b *BinaryScriptWriter) WriteGosub(sym symbol.Symbol) {
	id := int32(b.IdProvider.Get(sym))
	b.ctx.Instruction(writer.OpGosubWithParams, id)
}

func (b *BinaryScriptWriter) WriteJump(sym symbol.Symbol) {
	id := int32(b.IdProvider.Get(sym))
	b.ctx.Instruction(writer.OpJumpWithParams, id)
}

// WriteCommand mirrors TS L319-326: emit InstructionRaw with the command's
// IdProvider id as the opcode and 1/0 secondary flag based on the leading dot.
func (b *BinaryScriptWriter) WriteCommand(sym symbol.Symbol) {
	op := b.IdProvider.Get(sym)
	if op == -1 {
		panic(fmt.Sprintf("BinaryScriptWriter: missing opcode id for command %q", sym.SymbolName()))
	}
	secondary := 0
	if strings.HasPrefix(sym.SymbolName(), ".") {
		secondary = 1
	}
	b.ctx.InstructionRaw(op, secondary)
}

func (b *BinaryScriptWriter) WriteReturn() {
	b.ctx.Instruction(writer.OpReturn, 0)
}

func (b *BinaryScriptWriter) WriteMath(opcode codegen.Opcode) {
	op := mathOpcode(opcode)
	if op == nil {
		// BinaryScriptWriter.ts:355 at runescript 0.9.4: `${opcode}` of an object
		panic("Unsupported math opcode: [object Object]")
	}
	b.ctx.Instruction(op, 0)
}

// mathOpcode maps a codegen.Opcode to the matching ServerScriptOpcode.
// Returns nil for unknown inputs. Mirrors TS L335-358.
//
// NAI-209-D-LONGMATH-PANIC: LongAdd/LongSub/LongMultiply/LongDivide/LongModulo/
// LongOr/LongAnd are emitted by codegen but have no ServerScriptOpcode mapping
// (TS throws the same `Unsupported math opcode` error). Reaching this case at
// runtime indicates a script using long arithmetic, which the current binary
// format does not encode.
func mathOpcode(opcode codegen.Opcode) *writer.ServerScriptOpcode {
	switch opcode {
	case codegen.Add:
		return writer.OpAdd
	case codegen.Sub:
		return writer.OpSub
	case codegen.Multiply:
		return writer.OpMultiply
	case codegen.Divide:
		return writer.OpDivide
	case codegen.Modulo:
		return writer.OpModulo
	case codegen.Or:
		return writer.OpOr
	case codegen.And:
		return writer.OpAnd
	}
	return nil
}

// generateLookupKey ports TS BinaryScriptWriter.generateLookupKey (L58-85).
//
// Three arms:
//   - SubjectMode.Name           → -1
//   - SubjectMode.Type + subject → trigger.ID + (typeMarker<<8) + (subjectId<<10)
//     (TS uses `|`; `+` is equivalent here since the bit ranges are disjoint)
//   - otherwise (Mode.None)      → trigger.ID
//
// subjectId comes from strconv.Atoi(subject.SymbolName()) for MAPZONE/COORD
// primitives, or from IdProvider.Get for any other type.
//
// NAI-209-D-MAPZONE-COORD-PARSE-PANIC: invalid Atoi panics (TS would silently
// produce NaN-corrupted output).
//
// Per-subject category check (TS L80):
//
//	typeMarker = (subjectType === ScriptVarType.CATEGORY) ? 1 : 2.
//
// goscape reads the subject symbol's runtime Type field rather than the
// trigger's TypeMode flag.
func (b *BinaryScriptWriter) generateLookupKey(script *codegen.RuneScript) int32 {
	if trigger.IsNameMode(script.Trigger.SubjectMode) {
		return -1
	}
	key := int32(script.Trigger.ID)
	if _, ok := trigger.IsTypeMode(script.Trigger.SubjectMode); !ok || script.SubjectReference == nil {
		return key
	}
	subject, ok := script.SubjectReference.(symbol.Symbol)
	if !ok {
		panic(fmt.Sprintf("BinaryScriptWriter: SubjectReference %T is not a symbol.Symbol", script.SubjectReference))
	}
	subjectId := b.resolveSubjectId(subject)
	var typeMarker int32 = 2
	if bs, ok := subject.(*symbol.BasicSymbol); ok && bs.Type == typ.PrimitiveCategory {
		typeMarker = 1
	}
	key += (typeMarker << 8) + (subjectId << 10)
	return key
}

func (b *BinaryScriptWriter) resolveSubjectId(subject symbol.Symbol) int32 {
	if bs, ok := subject.(*symbol.BasicSymbol); ok {
		switch bs.Type {
		case typ.PrimitiveMapzone, typ.PrimitiveCoord:
			n, err := strconv.Atoi(subject.SymbolName())
			if err != nil {
				panic(fmt.Sprintf("BinaryScriptWriter: invalid MAPZONE/COORD subject %q: %v",
					subject.SymbolName(), err))
			}
			return int32(n)
		}
	}
	return int32(b.IdProvider.Get(subject))
}
