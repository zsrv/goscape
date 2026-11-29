// pkg/pack/compiler/runescript/binary_writer.go
package runescript

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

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
	// Deviation from Engine-TS, which records the literal path it was given.
	// A writer with no roots (every sink that builds its own
	// BinaryScriptWriter) keeps the TS behaviour.
	SourceRoots []string

	ctx *BinaryScriptWriterContext // set per Write() call

	// err is the first error met while writing the current script (see
	// resolveSwitchKey); Write returns it instead of emitting the script.
	err error
}

// UnsupportedSwitchKeyError is what the compiler this pin runs,
// RuneScriptKt 26, throws for a switch case key its binary writer has no
// encoding for — in practice a boolean, from `case true :` / `case false :`
// in a switch_boolean. Its BinaryScriptWriter.findCaseKeyValue
// (BinaryScriptWriter.kt:185) ends in `else -> error(key)`, so the jar dies
// with
//
//	Exception in thread "main" java.lang.IllegalStateException: true
//
// and exits 1 (run against the reference jar: the message is the key's text,
// "true" or "false", whichever case is written first). Error reproduces
// that message.
type UnsupportedSwitchKeyError struct {
	Key any
}

func (e *UnsupportedSwitchKeyError) Error() string {
	return fmt.Sprintf("java.lang.IllegalStateException: %v", e.Key)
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
// caller stops there, as the jar's exception stops its write loop.
func (b *BinaryScriptWriter) Write(script *codegen.RuneScript) (err error) {
	b.ctx = NewBinaryScriptWriterContext(script, b.generateLookupKey(script))
	b.ctx.SourceName = relativeSourceName(b.SourceRoots, script.SourceName)
	b.err = nil
	// The jar throws at the first instruction it cannot write. A switch key
	// without an encoding is recorded here (b.err) and the script written
	// on, so a later instruction that throws — a jump to a label without an
	// id — must not get ahead of it: RUN (tools/compilerdiff), a label with
	// `switch_boolean … case false :` and then `@l` for a label that has no
	// id ends in "java.lang.IllegalStateException: false".
	defer func() {
		if r := recover(); r != nil {
			if b.err == nil {
				panic(r)
			}
			err = fmt.Errorf("%s (%s): %w", script.FullName, b.ctx.SourceName, b.err)
		}
	}()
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

func (b *BinaryScriptWriter) WritePushConstantLong(int64) {
	// NAI-209-D-PUSHLONG-PANIC. The jar's server writer: `error("Not
	// supported.")`; RUN: `[proc,t]()(long) return(null);`.
	panic("java.lang.IllegalStateException: Not supported.")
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
			if thrown := typ.CodeGetterThrow(inner); thrown != "" {
				panic(thrown) // `enum(queue, string, ...)`: the jar's MetaType code getter throws
			}
			code, hasCode := inner.Code()
			if !hasCode || code == "" {
				// the jar: error(type). RUN: `enum(int, varp, ...)` ends it with
				// "java.lang.IllegalStateException: VarPlayerType(inner=...)"
				panic("java.lang.IllegalStateException: " + typ.KotlinString(inner))
			}
			id = typeCharCode(code)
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
	// A type without a base type (a game-variable wrapper, `varp $v`) has no
	// local opcode either — the jar's `when (symbol.type.baseType)` falls to
	// its `else -> error(symbol)`.
	if bt, ok := s.Type.BaseType(); ok {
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
	}
	// RUN: `[proc,t](long $l)(long) return($l);` ends the jar with
	// "java.lang.IllegalStateException: LocalVariableSymbol(name=l, type=LONG)"
	// — error(symbol), the symbol a Kotlin data class.
	panic(fmt.Sprintf("java.lang.IllegalStateException: LocalVariableSymbol(name=%s, type=%s)", strings.TrimPrefix(s.Name, "$"), typ.KotlinString(s.Type)))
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
	code, hasCode := arr.Inner().Code()
	if !hasCode || code == "" {
		// RUN: `def_varp $a(5);` — the jar's `error("Type has no char code: $type")`
		panic("java.lang.IllegalStateException: Type has no char code: " + typ.KotlinString(arr))
	}
	operand := int32(id<<16) | typeCharCode(code)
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

// resolveSwitchKey ports BinaryScriptWriter.findCaseKeyValue. Numeric keys
// flow through; symbol keys are mapped via IdProvider.
//
// A boolean key has no encoding in the compiler this pin runs (see
// UnsupportedSwitchKeyError). It is recorded as the script's error — the
// first one wins, as the first one is what the jar throws on — and Write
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
		// a boolean literal's key is the boolean, a character literal's its
		// one-character string: `error(key)` in the jar, the message the key's
		// text ("true", "a")
		if b.err == nil {
			b.err = &UnsupportedSwitchKeyError{Key: v}
		}
		return 0
	}
	panic(fmt.Sprintf("BinaryScriptWriter: unsupported switch key %T", key))
}

func (b *BinaryScriptWriter) WriteBranch(opcode codegen.Opcode, label *codegen.Label) {
	op, ok := branchOpcode(opcode)
	if !ok {
		// the jar's server writer: `else -> error(opcode)` (BinaryScriptWriter.kt:
		// 197). An Opcode is a plain object, so the message is its class and
		// identity hash, `…codegen.Opcode$ObjBranchEquals@4cfbaf4`; the hash
		// differs from run to run and is written `@*`, as typ.KotlinString
		// writes MetaType$Any's. RUN: `if ("a" = @l)` and `if ("a" ! @l)` in a
		// label script (testdata/vectors244 q-ln-cond-13, q-ln-objbr-*) — a
		// string against a `nothing` is the one comparison of strings the type
		// checker lets through.
		panic("java.lang.IllegalStateException: me.filby.neptune.runescript.compiler.codegen.Opcode$" + opcode.Name + "@*")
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
		panic(fmt.Sprintf("BinaryScriptWriter: unsupported discard base type %v", baseType))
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
		panic(fmt.Sprintf("BinaryScriptWriter: unsupported math opcode %s", opcode.Name))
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

// typeCharCode is the number a type's one-character code is written as: the
// character's code point, as the pinned compiler's `code.code` (Kotlin Char to
// Int; `charCodeAt(0)` in the later TypeScript compilers). Eight codes are
// outside ASCII — mapelement 'µ', hitmark '×', dbrow 'Ð', movespeed 'Ý',
// dbtable 'Ø', stringvector '¸', mesanim 'Á', verifyobj '®' (and long 'Ï') —
// and a Go string holds those as two UTF-8 bytes: goscape took code[0], the
// lead byte, and wrote 194 or 195 for every one of them. RUN (the jar,
// testdata/vectors244 t-<type>-arr): `def_dbrow $a(5);` defines array 0 with
// operand 208, `def_mesanim $a(5);` 193, `def_mapelement $a(5);` 181; goscape
// wrote 195, 195, 194.
func typeCharCode(code string) int32 {
	r, _ := utf8.DecodeRuneInString(code)
	return int32(r)
}
