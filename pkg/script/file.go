package script

import (
	"errors"
	"strings"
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

// The two ways ScriptFile.decode throws (ScriptFile.ts:60-121 @3c16994c):
// its own length and trailer checks, and the RangeError of a DataView read
// that leaves the script's bytes (Packet.ts g1/g2/g4s/gjstr).
var (
	ErrScriptMinLength = errors.New("script: invalid script file (minimum length)")
	ErrScriptTrailer   = errors.New("script: invalid script file (bad trailer pos)")
	ErrScriptRange     = errors.New("script: read outside the script's bytes")
)

// scriptReader reads a script blob the way the reference's Packet reads its
// DataView: a read that would leave the bytes fails (there: throws
// RangeError) and every read after it fails too.
type scriptReader struct {
	data []byte
	pos  int
	err  error
}

func (r *scriptReader) take(n int) []byte {
	if r.err != nil || r.pos < 0 || r.pos+n > len(r.data) {
		r.err = ErrScriptRange
		return nil
	}
	b := r.data[r.pos : r.pos+n]
	r.pos += n
	return b
}

func (r *scriptReader) g1() uint8 {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *scriptReader) g2() uint16 {
	if b := r.take(2); b != nil {
		return uint16(b[0])<<8 | uint16(b[1])
	}
	return 0
}

func (r *scriptReader) g4() uint32 {
	if b := r.take(4); b != nil {
		return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	}
	return 0
}

// gjstr0 is Packet.gjstr(0) (Packet.ts:267-276):
//
//	while ((b = view.getUint8(this.pos++)) !== terminator && this.pos < length) str += String.fromCharCode(b);
//
// The string ends at a 0 or at the LAST byte of the blob — which is consumed
// and not appended, whatever it is — and a read that starts at or past the
// end throws.
func (r *scriptReader) gjstr0() string {
	start := r.pos
	for {
		b := r.take(1)
		if b == nil {
			return ""
		}
		if b[0] == 0 || r.pos >= len(r.data) {
			return string(r.data[start : r.pos-1])
		}
	}
}

// Decode parses the raw bytes of one script blob, as ScriptFile.decode does
// (ScriptFile.ts:59-122 @3c16994c), and fails where it throws: on a blob
// under 16 bytes, on a trailer length that puts the trailer outside the blob,
// and on any read that leaves the blob. It never panics and allocates no
// more than the blob can hold.
//
// The layout: [name\0][source path\0][s32 lookup key][u8 n, n × u8 parameter
// type][u16 n, n × (s32 pc, s32 line)][instructions][trailer][u16 trailerLen],
// the trailer — at len - trailerLen - 14 — being [s32 instruction count][u16
// int locals][u16 string locals][u16 int args][u16 string args][u8 n, n ×
// switch table], a switch table [u16 n, n × (s32 key, s32 offset)]. An
// instruction is a u16 opcode and a NUL-terminated string
// (PUSH_CONSTANT_STRING), an s32 (isLargeOperand) or a u8.
//
// Nothing ties the pieces together, and the reference checks none of it:
//   - instructions are read while the position is before the trailer, however
//     many the trailer's count announces. Opcodes, IntOperands and
//     StringOperands have one entry per instruction READ (the reference's
//     arrays grow as it reads; InstructionCount is only what the trailer
//     says). The compiler itself writes a script that shows the difference: a
//     string with a character outside the BMP is written with a 0x00 in it
//     (`return("😀")` is `3d 00` and then the terminator), the string ends
//     early, the rest is read one byte out of step and the last operand takes
//     its bytes from the trailer — three instructions where the trailer says
//     four.
//   - the header, an operand or a string may run into or past the trailer;
//     only the end of the blob stops a read.
func Decode(data []byte) (*ScriptFile, error) {
	length := len(data)
	if length < 16 {
		return nil, ErrScriptMinLength
	}

	r := &scriptReader{data: data, pos: length - 2}
	trailerLen := int(r.g2())
	trailerPos := length - trailerLen - 12 - 2
	if trailerPos < 0 || trailerPos >= length {
		return nil, ErrScriptTrailer
	}

	r.pos = trailerPos
	f := &ScriptFile{}
	f.InstructionCount = r.g4()
	f.IntLocalCount = r.g2()
	f.StringLocalCount = r.g2()
	f.IntArgCount = r.g2()
	f.StringArgCount = r.g2()

	switchCount := int(r.g1())
	if r.err != nil {
		return nil, r.err
	}
	f.SwitchTables = make([]SwitchTable, switchCount)
	for i := range switchCount {
		count := int(r.g2())
		table := SwitchTable{}
		for range count {
			key := int32(r.g4())
			offset := int32(r.g4())
			if r.err != nil {
				return nil, r.err
			}
			table[key] = offset
		}
		f.SwitchTables[i] = table
	}

	r.pos = 0
	f.Name = r.gjstr0()
	f.SourceFile = r.gjstr0()
	f.FileName = posixBase(f.SourceFile)
	f.LookupKey = r.g4()

	paramCount := int(r.g1())
	if r.err != nil {
		return nil, r.err
	}
	f.ParamTypes = make([]byte, paramCount)
	for i := range paramCount {
		f.ParamTypes[i] = r.g1()
	}

	lineTableLen := int(r.g2())
	if r.err != nil || r.pos+8*lineTableLen > length {
		return nil, ErrScriptRange
	}
	f.PCs = make([]uint32, lineTableLen)
	f.Lines = make([]uint32, lineTableLen)
	for i := range lineTableLen {
		f.PCs[i] = r.g4()
		f.Lines[i] = r.g4()
	}

	// while (trailerPos > stream.pos)
	for trailerPos > r.pos {
		op := Opcode(r.g2())
		var intOperand int32
		var stringOperand string
		if op == OpPushConstantString {
			stringOperand = r.gjstr0()
		} else if isLargeOperand(op) {
			intOperand = int32(r.g4())
		} else {
			intOperand = int32(r.g1())
		}
		if r.err != nil {
			return nil, r.err
		}
		f.Opcodes = append(f.Opcodes, op)
		f.IntOperands = append(f.IntOperands, intOperand)
		f.StringOperands = append(f.StringOperands, stringOperand)
	}
	if r.err != nil {
		return nil, r.err
	}
	return f, nil
}

// posixBase is node's path.posix.basename (ScriptFile.ts fileName:
// `path.basename(this.info.sourceFilePath)`), which differs from
// filepath.Base where a script's path is empty or all slashes: "" and "/"
// give "", not "." and "/".
func posixBase(p string) string {
	end := len(p)
	for end > 0 && p[end-1] == '/' {
		end--
	}
	start := strings.LastIndexByte(p[:end], '/') + 1
	return p[start:end]
}

// LineNumber returns the source line for the instruction at pc, and 0 where
// the reference's lineNumber has no line to give (see LineNumberOK).
func (f *ScriptFile) LineNumber(pc int) int {
	line, _ := f.LineNumberOK(pc)
	return line
}

// LineNumberOK is ScriptFile.lineNumber (ScriptFile.ts:141-149 @3c16994c):
//
//	for (let i = 0; i < this.info.pcs.length; i++) {
//	    if (this.info.pcs[i] > pc) return this.info.lines[i - 1];
//	}
//	return this.info.lines[this.info.lines.length - 1];
//
// The line of the last table entry whose pc is not above pc. ok is false
// where that expression is `undefined`: an empty table, or a first entry
// already above pc (lines[-1]) — which the compiler never writes (its first
// entry is pc 0) and a malformed script can. The table's values are signed
// (g4s), so an entry of 0xFFFFFFFF is pc -1, not a pc past every other.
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
