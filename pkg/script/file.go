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

// errScriptRange is the reference's RangeError: a read outside the blob.
var errScriptRange = errors.New("script: read outside the script (RangeError: Offset is outside the bounds of the DataView)")

// scriptReader reads a script blob the way the reference's Packet does on its
// DataView (io/Packet.ts): every read outside the data throws.
type scriptReader struct {
	data []byte
	pos  int
}

func (r *scriptReader) need(n int) {
	if r.pos < 0 || r.pos+n > len(r.data) {
		panic(errScriptRange)
	}
}

func (r *scriptReader) g1() int {
	r.need(1)
	r.pos++
	return int(r.data[r.pos-1])
}

func (r *scriptReader) g2() int {
	r.need(2)
	r.pos += 2
	return int(r.data[r.pos-2])<<8 | int(r.data[r.pos-1])
}

func (r *scriptReader) g4() uint32 {
	r.need(4)
	r.pos += 4
	return uint32(r.data[r.pos-4])<<24 | uint32(r.data[r.pos-3])<<16 | uint32(r.data[r.pos-2])<<8 | uint32(r.data[r.pos-1])
}

// gjstr is Packet.gjstr(0) (Packet.ts:267-275):
//
//	while ((b = view.getUint8(this.pos++)) !== terminator && this.pos < length) str += String.fromCharCode(b);
//
// A string that runs to the last byte of the data without a terminator loses
// that byte and does not throw; one that starts past the end throws.
func (r *scriptReader) gjstr() string {
	start := r.pos
	for {
		r.need(1)
		b := r.data[r.pos]
		r.pos++
		if b == 0 || r.pos >= len(r.data) {
			return string(r.data[start : r.pos-1])
		}
	}
}

// Decode parses the raw bytes of one script blob. It is ScriptFile.decode
// (Engine-TS src/engine/script/ScriptFile.ts:57-126 @1d25566c), statement
// for statement, and returns an error exactly where that throws:
//
//   - fewer than 16 bytes: 'Invalid script file (minimum length)';
//   - a trailer that does not start inside the data: 'Invalid script file
//     (bad trailer pos)';
//   - any read outside the data — a DataView RangeError.
//
// Nothing else is checked there, and nothing else is checked here. In
// particular the trailer's instruction count is read and NOT used: the
// instructions are whatever the bytes between the header and the trailer
// decode to, one after the other, until the position reaches the trailer —
// the last one may run into the trailer's bytes.
//
// goscape sized its instruction arrays from that count. A script whose bytes
// decode to a different number of instructions — the compiler writes one for
// a string constant with a character outside the BMP, `mes("\U0001F600")`:
// the string is written as `3d 00`, its terminator arrives early and
// the rest of the stream is read one byte out of step — was a slice index
// out of range (a panic, at server start) when they were more, and came out
// with zero-filled instructions at its end (PUSH_CONSTANT_INT 0, which the
// reference does not have) when they were fewer; a count of some billions was
// an allocation of that size. A truncated blob panicked in pkg/io/packet.
//
// Differential-fuzzed against the reference decoder RUN under node:
// testdata/ts274_scriptdecode.txt.gz.
func Decode(data []byte) (f *ScriptFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if r != errScriptRange {
				panic(r)
			}
			f, err = nil, errScriptRange
		}
	}()

	length := len(data)
	if length < 16 {
		return nil, errors.New("script: invalid script file (minimum length)")
	}
	r := &scriptReader{data: data}

	r.pos = length - 2
	trailerLen := r.g2()
	trailerPos := length - trailerLen - 12 - 2
	if trailerPos < 0 || trailerPos >= length {
		return nil, errors.New("script: invalid script file (bad trailer pos)")
	}

	r.pos = trailerPos
	f = &ScriptFile{}
	f.InstructionCount = r.g4()
	f.IntLocalCount = uint16(r.g2())
	f.StringLocalCount = uint16(r.g2())
	f.IntArgCount = uint16(r.g2())
	f.StringArgCount = uint16(r.g2())

	switches := r.g1()
	f.SwitchTables = make([]SwitchTable, 0, switches)
	for range switches {
		count := r.g2()
		table := SwitchTable{}
		for range count {
			key := int32(r.g4())
			offset := int32(r.g4())
			table[key] = offset
		}
		f.SwitchTables = append(f.SwitchTables, table)
	}

	r.pos = 0
	f.Name = r.gjstr()
	f.SourceFile = r.gjstr()
	f.FileName = filepath.Base(f.SourceFile)
	f.LookupKey = r.g4()

	f.ParamTypes = []byte{}
	for range r.g1() {
		f.ParamTypes = append(f.ParamTypes, byte(r.g1()))
	}

	f.PCs, f.Lines = []uint32{}, []uint32{}
	for range r.g2() {
		f.PCs = append(f.PCs, r.g4())
		f.Lines = append(f.Lines, r.g4())
	}

	f.Opcodes, f.IntOperands, f.StringOperands = []Opcode{}, []int32{}, []string{}
	for trailerPos > r.pos {
		op := Opcode(r.g2())
		var intOperand int32
		var stringOperand string
		switch {
		case op == OpPushConstantString:
			stringOperand = r.gjstr()
		case isLargeOperand(op):
			intOperand = int32(r.g4())
		default:
			intOperand = int32(r.g1())
		}
		f.Opcodes = append(f.Opcodes, op)
		f.IntOperands = append(f.IntOperands, intOperand)
		f.StringOperands = append(f.StringOperands, stringOperand)
	}

	// A file cut short or put together wrongly (ScriptFile.ts:132-134
	// @fba2f4a3).
	if uint64(len(f.Opcodes)) != uint64(f.InstructionCount) {
		return nil, errors.New("script: invalid script file (instruction count)")
	}

	return f, nil
}

// LineNumber returns the source line for the instruction at pc, and 0 where
// the reference's lineNumber has no line to give (see LineNumberOK).
func (f *ScriptFile) LineNumber(pc int) int {
	line, _ := f.LineNumberOK(pc)
	return line
}

// LineNumberOK is ScriptFile.lineNumber (ScriptFile.ts:141-149 @1d25566c):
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
