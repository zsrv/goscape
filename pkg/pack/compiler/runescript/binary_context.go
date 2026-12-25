// pkg/pack/compiler/runescript/binary_context.go
package runescript

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"unicode"
	"unicode/utf16"

	"github.com/zsrv/goscape/pkg/pack/compiler/codegen"
	"github.com/zsrv/goscape/pkg/pack/compiler/symbol"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
	"github.com/zsrv/goscape/pkg/pack/compiler/writer"
)

// binaryCtxInitialCapacity matches TS BinaryScriptWriterContext.INITIAL_CAPACITY
// (the average OSRS script size rounded to the next power of two).
const binaryCtxInitialCapacity = 512

// BinaryScriptWriterContext is the concrete writer context for the binary
// on-disk script format. Embeds *writer.BaseContext for CurIndex + line/jump
// tables. Mirrors TS BinaryScriptWriterContext.ts.
//
// Internally uses plain []byte slices with direct binary.BigEndian writes
// rather than the append-only ByteWriter from bytepacket.go, because the
// switch-buffer backpatching (`writeUInt16BE(total, sizePos)`) requires
// random-access writes. ByteWriter is reserved for the append-only file
// sinks (JagFileScriptWriter / Js5PackScriptWriter).
type BinaryScriptWriterContext struct {
	*writer.BaseContext

	// SourceName is written into the header in place of script.SourceName.
	// BinaryScriptWriter sets it to the source-root-relative path so the blob
	// does not record where the content tree happened to be checked out.
	// Empty falls back to the script's own name.
	SourceName string

	LookupKey         int32
	instructionBuffer []byte
	switchBuffer      []byte
	instructionCount  int
	instructionOffset int
	switchOffset      int
}

// NewBinaryScriptWriterContext allocates instruction + switch buffers at the
// initial capacity. lookupKey is computed by the caller (binary_writer.go)
// before construction.
func NewBinaryScriptWriterContext(script *codegen.RuneScript, lookupKey int32) *BinaryScriptWriterContext {
	return &BinaryScriptWriterContext{
		BaseContext:       writer.NewBaseContext(script),
		LookupKey:         lookupKey,
		instructionBuffer: make([]byte, binaryCtxInitialCapacity),
		switchBuffer:      make([]byte, binaryCtxInitialCapacity),
	}
}

func (c *BinaryScriptWriterContext) ensureInstruction(extra int) {
	for c.instructionOffset+extra > len(c.instructionBuffer) {
		c.instructionBuffer = append(c.instructionBuffer, make([]byte, len(c.instructionBuffer))...)
	}
}

func (c *BinaryScriptWriterContext) ensureSwitch(extra int) {
	for c.switchOffset+extra > len(c.switchBuffer) {
		c.switchBuffer = append(c.switchBuffer, make([]byte, len(c.switchBuffer))...)
	}
}

// Instruction emits opcode.ID (2 BE bytes) + operand (4 BE bytes if
// opcode.LargeOperand, else 1 byte). Mirrors TS L63-78.
func (c *BinaryScriptWriterContext) Instruction(op *writer.ServerScriptOpcode, operand int32) {
	c.instructionCount++
	size := 4
	if op.LargeOperand {
		size = 6
	}
	c.ensureInstruction(size)
	binary.BigEndian.PutUint16(c.instructionBuffer[c.instructionOffset:], op.ID)
	c.instructionOffset += 2
	if op.LargeOperand {
		binary.BigEndian.PutUint32(c.instructionBuffer[c.instructionOffset:], uint32(operand))
		c.instructionOffset += 4
	} else {
		c.instructionBuffer[c.instructionOffset] = byte(operand & 0xff)
		c.instructionOffset++
	}
}

// InstructionRaw emits a 2-BE-byte opcode + 1-byte operand (no
// LargeOperand-aware sizing). Used by WriteCommand which carries the
// numeric command-id directly. Mirrors TS L80-89.
func (c *BinaryScriptWriterContext) InstructionRaw(opcode, operand int) {
	c.instructionCount++
	c.ensureInstruction(3)
	binary.BigEndian.PutUint16(c.instructionBuffer[c.instructionOffset:], uint16(opcode))
	c.instructionOffset += 2
	c.instructionBuffer[c.instructionOffset] = byte(operand & 0xff)
	c.instructionOffset++
}

// InstructionString emits a 2-BE-byte opcode followed by the operand string,
// each byte being `charCodeAt(i) & 0xff` (TS), terminated by 0x00.
// Mirrors TS L91-101. Iterates by rune so BMP characters above U+00FF
// (notably U+2019 in Content) truncate to one byte the way JS strings do
// (UTF-16 code unit & 0xff); ranging over the UTF-8 byte slice would
// instead emit each UTF-8 continuation byte.
func (c *BinaryScriptWriterContext) InstructionString(op *writer.ServerScriptOpcode, operand string) {
	c.instructionCount++
	c.ensureInstruction(2 + len(operand) + 1)
	binary.BigEndian.PutUint16(c.instructionBuffer[c.instructionOffset:], op.ID)
	c.instructionOffset += 2
	// one byte per UTF-16 unit (see appendNULString); len(operand) bytes of
	// UTF-8 are never fewer than that
	for _, r := range operand {
		for _, unit := range utf16Units(r) {
			c.instructionBuffer[c.instructionOffset] = byte(unit)
			c.instructionOffset++
		}
	}
	c.instructionBuffer[c.instructionOffset] = 0
	c.instructionOffset++
}

// utf16Units is the one or two UTF-16 code units JavaScript holds r as.
func utf16Units(r rune) []uint16 {
	if r1, r2 := utf16.EncodeRune(r); r1 != unicode.ReplacementChar {
		return []uint16{uint16(r1), uint16(r2)}
	}
	return []uint16{uint16(r)}
}

// Switch emits OpSwitch (with the switch table ID as operand) into the
// instruction stream, then sets up a placeholder for the total key count in
// the switch buffer, invokes block (which writes SwitchCase entries), and
// finally back-patches the placeholder. Mirrors TS L103-112.
func (c *BinaryScriptWriterContext) Switch(id int, block func() int) {
	c.Instruction(writer.OpSwitch, int32(id))
	sizePos := c.switchOffset
	c.ensureSwitch(2)
	c.switchOffset += 2 // placeholder
	total := block()
	binary.BigEndian.PutUint16(c.switchBuffer[sizePos:], uint16(total))
}

// SwitchCase emits one (key int32 BE, jump int32 BE) pair. Mirrors TS L114-121.
func (c *BinaryScriptWriterContext) SwitchCase(key, jump int32) {
	c.ensureSwitch(8)
	binary.BigEndian.PutUint32(c.switchBuffer[c.switchOffset:], uint32(key))
	c.switchOffset += 4
	binary.BigEndian.PutUint32(c.switchBuffer[c.switchOffset:], uint32(jump))
	c.switchOffset += 4
}

// Finish assembles the final binary blob in TS BinaryScriptWriterContext.finish
// header layout (L123-179). Returns a freshly allocated []byte.
//
// NAI-209-D-DEBUGPROC-TRIGGER-STRING-CHECK: the DEBUGPROC trigger singleton
// is not yet ported to goscape; comparison uses `Trigger.Identifier ==
// "debugproc"` for parity.
func (c *BinaryScriptWriterContext) Finish() []byte {
	script := c.Script
	var buf []byte

	buf = appendNULString(buf, script.FullName)
	buf = appendNULString(buf, cmp.Or(c.SourceName, script.SourceName))
	buf = binary.BigEndian.AppendUint32(buf, uint32(c.LookupKey))

	if script.Trigger != nil && script.Trigger.Identifier == "debugproc" {
		params := paramCodes(script)
		buf = append(buf, byte(len(params)))
		for _, code := range params {
			buf = append(buf, byte(int8(code)))
		}
	} else {
		buf = append(buf, 0)
	}

	buf = binary.BigEndian.AppendUint16(buf, uint16(len(c.LineNumberPCs)))
	for _, pc := range c.LineNumberPCs {
		line := c.LineNumberTable[pc]
		buf = binary.BigEndian.AppendUint32(buf, uint32(int32(pc)))
		buf = binary.BigEndian.AppendUint32(buf, uint32(int32(line)))
	}

	buf = append(buf, c.instructionBuffer[:c.instructionOffset]...)
	buf = binary.BigEndian.AppendUint32(buf, uint32(int32(c.instructionCount)))

	locals := script.Locals
	buf = binary.BigEndian.AppendUint16(buf, uint16(writer.GetLocalCount(locals, typ.BaseVarInteger)))
	buf = binary.BigEndian.AppendUint16(buf, uint16(writer.GetLocalCount(locals, typ.BaseVarString)))
	buf = binary.BigEndian.AppendUint16(buf, uint16(writer.GetParameterCount(locals, typ.BaseVarInteger)))
	buf = binary.BigEndian.AppendUint16(buf, uint16(writer.GetParameterCount(locals, typ.BaseVarString)))

	buf = append(buf, byte(len(script.SwitchTables)))
	buf = append(buf, c.switchBuffer[:c.switchOffset]...)
	buf = binary.BigEndian.AppendUint16(buf, uint16(c.switchOffset+1))

	return buf
}

// paramCodes returns the per-parameter char-code list for a DEBUGPROC's
// Parameters field. Mirrors TS BinaryScriptWriterContext.finish L136-141
// (TupleType.toList + code?.charCodeAt(0) ?? -1); a meta or array type's
// code getter throws (typ.JSCode).
func paramCodes(script *codegen.RuneScript) []int {
	ss, ok := script.Symbol.(*symbol.ServerScriptSymbol)
	if !ok || ss.Parameters == nil {
		return nil
	}
	params := typ.TupleToList(ss.Parameters)
	out := make([]int, len(params))
	for i, p := range params {
		code, ok := typ.JSCharCode(p)
		if !ok {
			code = -1
		}
		// `buf.writeInt8(code, offset++)` (BinaryScriptWriterContext.finish in
		// the bundled runescript 0.9.7) is range-checked: a parameter of a type whose code is
		// outside ASCII — long, dbrow, dbtable, mesanim, … — throws out of
		// the compile. RUN under node: `[debugproc,d](dbrow $v)` ends in
		// exactly this message.
		if code > 127 {
			panic(fmt.Sprintf(`The value of "value" is out of range. It must be >= -128 and <= 127. Received %d`, code))
		}
		out[i] = code
	}
	return out
}

// appendNULString appends the low 8 bits of each UTF-16 code unit of s plus
// a trailing 0x00, as the reference's writeString does
// (BinaryScriptWriterContext.writeString in the bundled runescript 0.9.7:
// `buf.writeUInt8(text.charCodeAt(i) & 0xff, offset++)` for i below
// text.length). A character above U+00FF loses its high byte ('€' U+20AC is
// 0xAC), and one outside the BMP is two units, so two bytes: "😀" (U+1F600,
// the surrogates D83D DE00) is 0x3D 0x00 — a '=' and a terminator in the
// middle of the string, which leaves the rest of the script unreadable. The
// reference writes exactly that (RUN: `mes("😀");` decodes as the string "="
// followed by garbage), and so does goscape now; it used to write the one
// byte 0x00 for the pair.
func appendNULString(buf []byte, s string) []byte {
	for _, r := range s {
		for _, unit := range utf16Units(r) {
			buf = append(buf, byte(unit))
		}
	}
	return append(buf, 0)
}

// InstructionBytesForTest returns a copy of the instruction buffer's used
// prefix. Test-only inspector; consumers in production code use Finish().
// Naming follows the `*ForTest` convention from
// pkg/gamemap.(*GameMap).SetLandBytesForTest (NAI-151).
func (c *BinaryScriptWriterContext) InstructionBytesForTest() []byte {
	out := make([]byte, c.instructionOffset)
	copy(out, c.instructionBuffer)
	return out
}

// SwitchBytesForTest returns a copy of the switch buffer's used prefix.
func (c *BinaryScriptWriterContext) SwitchBytesForTest() []byte {
	out := make([]byte, c.switchOffset)
	copy(out, c.switchBuffer)
	return out
}
