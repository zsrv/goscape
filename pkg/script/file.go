package script

import (
	"errors"
	"path/filepath"
)

// SwitchTable maps a signed integer key to a signed jump offset.
type SwitchTable map[int32]int32

// ScriptFile is the decoded representation of one compiled RuneScript blob.
type ScriptFile struct {
	Name       string
	SourceFile string
	FileName   string // base name of SourceFile, for diagnostics
	LookupKey  uint32 // 0xFFFFFFFF means no trigger hook

	ParamTypes []byte

	Opcodes        []Opcode
	IntOperands    []int32
	StringOperands []string
	PCs            []uint32 // instruction indices in the line table
	Lines          []uint32 // source line at the corresponding PC

	InstructionCount uint32
	IntLocalCount    uint16
	StringLocalCount uint16
	IntArgCount      uint16
	StringArgCount   uint16

	SwitchTables []SwitchTable
}

// Errors Decode returns where ScriptFile.decode throws.
var (
	// ErrScriptMinimumLength is "Invalid script file (minimum length)".
	ErrScriptMinimumLength = errors.New("script: invalid script file (minimum length)")
	// ErrScriptTrailerPos is "Invalid script file (bad trailer pos)".
	ErrScriptTrailerPos = errors.New("script: invalid script file (bad trailer pos)")
	// ErrScriptOutOfBounds is the RangeError a DataView read past the end of
	// the blob raises in the reference.
	ErrScriptOutOfBounds = errors.New("script: invalid script file (read past the end)")
)

// scriptReader reads a script blob the way the reference's Packet does: a
// read that would pass the end of the buffer fails (DataView throws a
// RangeError there), and the failure sticks.
type scriptReader struct {
	data []byte
	pos  int
	fail bool
}

func (r *scriptReader) need(n int) bool {
	if r.fail || r.pos < 0 || r.pos+n > len(r.data) {
		r.fail = true
		return false
	}
	return true
}

func (r *scriptReader) g1() uint8 {
	if !r.need(1) {
		return 0
	}
	r.pos++
	return r.data[r.pos-1]
}

func (r *scriptReader) g2() uint16 {
	if !r.need(2) {
		return 0
	}
	r.pos += 2
	return uint16(r.data[r.pos-2])<<8 | uint16(r.data[r.pos-1])
}

func (r *scriptReader) g4() uint32 {
	if !r.need(4) {
		return 0
	}
	r.pos += 4
	return uint32(r.data[r.pos-4])<<24 | uint32(r.data[r.pos-3])<<16 | uint32(r.data[r.pos-2])<<8 | uint32(r.data[r.pos-1])
}

// gjstr is Packet.gjstr(0) (Packet.ts:267-275 @e1dea19f):
//
//	while ((b = view.getUint8(this.pos++)) !== terminator && this.pos < length) str += String.fromCharCode(b);
//
// A string that reaches the last byte of the buffer without a terminator
// ends there and LOSES that last byte (it is read, the position is then the
// length, and the loop ends before appending it); only a string that starts
// at or past the end fails.
func (r *scriptReader) gjstr() string {
	if !r.need(1) {
		return ""
	}
	start := r.pos
	for {
		b := r.data[r.pos]
		r.pos++
		if b == 0 || r.pos >= len(r.data) {
			return string(r.data[start : r.pos-1])
		}
	}
}

// Decode parses the raw bytes of one script blob. It is ScriptFile.decode
// (ScriptFile.ts:59-130 @e1dea19f), on well-formed and malformed input alike:
// it returns the script the reference returns, or an error where the
// reference throws, and never panics.
//
// The layout: a header at the start (name, source path, lookup key, parameter
// types, line table), the instructions, and a trailer located from the END —
// the last two bytes are the length of the switch tables, and the trailer
// (instruction count, four local/argument counts, then the tables) sits that
// many bytes plus 14 before the end. An operand is a NUL-terminated string
// for PUSH_CONSTANT_STRING, four bytes for isLargeOperand, else one.
//
// What the reference does with a blob that is not what the compiler meant —
// and what this therefore does too:
//
//   - The instruction count in the trailer is read and IGNORED ("we don't
//     need to preallocate anything in JS"). Instructions are read from the end
//     of the line table while the position is before the trailer, however
//     many that makes: the script has as many instructions as were read, not
//     as many as the trailer says. (InstructionCount keeps the trailer's
//     number; nothing sizes anything by it.)
//   - Nothing checks that the header and the instructions stay clear of the
//     trailer. A header that runs into the trailer is read from the trailer's
//     bytes; the last instruction may start before the trailer and take its
//     operand from it.
//   - A string operand with a zero byte in it ends there — the compiler writes
//     one byte per UTF-16 unit, so `mes("😀")` (d83d de00) is written `3d 00`
//     and its terminator — and the bytes after it are read as the next
//     opcode. The reference decodes the misaligned rest without complaint.
//   - Only three things fail: fewer than 16 bytes, a trailer position outside
//     the blob, and a read past the end of the blob.
//
// Held to the reference by TestDecodeMatchesScriptFileDecode: 2,284 blobs
// decoded by RUNNING ScriptFile.decode.
func Decode(data []byte) (*ScriptFile, error) {
	length := len(data)
	if length < 16 {
		return nil, ErrScriptMinimumLength
	}

	r := &scriptReader{data: data}

	// Last 2 bytes = u16 trailer byte length.
	r.pos = length - 2
	trailerLen := int(r.g2())
	trailerPos := length - trailerLen - 12 - 2
	if trailerPos < 0 || trailerPos >= length {
		return nil, ErrScriptTrailerPos
	}

	// Parse trailer.
	r.pos = trailerPos
	f := &ScriptFile{}
	f.InstructionCount = r.g4()
	f.IntLocalCount = r.g2()
	f.StringLocalCount = r.g2()
	f.IntArgCount = r.g2()
	f.StringArgCount = r.g2()

	switchCount := int(r.g1())
	if r.fail {
		return nil, ErrScriptOutOfBounds
	}
	f.SwitchTables = make([]SwitchTable, switchCount)
	for i := range switchCount {
		count := int(r.g2())
		// every entry is 8 bytes: a count the blob cannot hold fails on its
		// first missing entry, so the table is never sized past the blob
		table := make(SwitchTable, min(count, (length-r.pos)/8+1))
		for range count {
			key := int32(r.g4())
			offset := int32(r.g4())
			if r.fail {
				return nil, ErrScriptOutOfBounds
			}
			table[key] = offset
		}
		f.SwitchTables[i] = table
	}

	// Parse header at the start of the blob.
	r.pos = 0
	f.Name = r.gjstr()
	f.SourceFile = r.gjstr()
	f.FileName = filepath.Base(f.SourceFile)
	f.LookupKey = r.g4()

	paramCount := int(r.g1())
	if r.fail {
		return nil, ErrScriptOutOfBounds
	}
	f.ParamTypes = make([]byte, paramCount)
	for i := range paramCount {
		f.ParamTypes[i] = r.g1()
	}

	lineTableLen := int(r.g2())
	if r.fail || lineTableLen*8 > length-r.pos {
		// the line table's first missing entry is a read past the end
		return nil, ErrScriptOutOfBounds
	}
	f.PCs = make([]uint32, lineTableLen)
	f.Lines = make([]uint32, lineTableLen)
	for i := range lineTableLen {
		f.PCs[i] = r.g4()
		f.Lines[i] = r.g4()
	}

	// Instructions: from here while the position is before the trailer.
	f.Opcodes = []Opcode{}
	f.IntOperands = []int32{}
	f.StringOperands = []string{}
	for !r.fail && r.pos < trailerPos {
		op := Opcode(r.g2())
		var intOperand int32
		var stringOperand string
		if op == OpPushConstantString {
			stringOperand = r.gjstr()
		} else if isLargeOperand(op) {
			intOperand = int32(r.g4())
		} else {
			intOperand = int32(r.g1())
		}
		f.Opcodes = append(f.Opcodes, op)
		f.IntOperands = append(f.IntOperands, intOperand)
		f.StringOperands = append(f.StringOperands, stringOperand)
	}
	if r.fail {
		return nil, ErrScriptOutOfBounds
	}

	return f, nil
}

// LineNumber returns the source line for the instruction at pc, and 0 where
// the reference's lineNumber has no line to give (see LineNumberOK).
func (f *ScriptFile) LineNumber(pc int) int {
	line, _ := f.LineNumberOK(pc)
	return line
}

// LineNumberOK is ScriptFile.lineNumber (ScriptFile.ts:141-149 @e1dea19f):
//
//	for (let i = 0; i < this.info.pcs.length; i++) {
//	    if (this.info.pcs[i] > pc) return this.info.lines[i - 1];
//	}
//	return this.info.lines[this.info.lines.length - 1];
//
// The line of the entry before the first whose pc is above pc. ok is false
// where that expression is `undefined`: an empty table, or a first entry
// already above pc (lines[-1]) — which the compiler never writes (its first
// entry is pc 0) and a malformed script can. Both columns of the table are
// signed (g4s): an entry of 0xFFFFFFFF is pc -1, not a pc past every other,
// and a line of 0xFFFFFFFF is -1.
//
// Used by the script-error backtrace (Backtrace), which prints "undefined"
// for a missing line as the reference's template string does.
func (f *ScriptFile) LineNumberOK(pc int) (line int, ok bool) {
	for i, threshold := range f.PCs {
		if int(int32(threshold)) > pc {
			if i == 0 {
				return 0, false
			}
			return int(int32(f.Lines[i-1])), true
		}
	}
	if len(f.Lines) == 0 {
		return 0, false
	}
	return int(int32(f.Lines[len(f.Lines)-1])), true
}
