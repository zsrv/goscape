package script

import (
	"bufio"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Decode against ScriptFile.decode on scripts that are not well formed.
//
// testdata/ts244_decode_vectors.txt holds one script blob per line and what
// Engine-TS's ScriptFile.decode (9aadcec4, RUN under bun by
// testdata/ts244gen/decode.mts) made of it: every field of the decoded
// script, or which of its three failures it threw. The blobs are synthetic
// scripts — every shape of header, line table, instruction and switch table —
// and their mutations: every truncation, every single-bit flip of the smaller
// ones and of every trailer, random byte and length damage, and random bytes. decodeCorpus below
// generates them (deterministically) and TestDecode_ReferenceVectors checks
// that the file still holds exactly those blobs, so the corpus cannot drift
// from its generator.
//
// To regenerate after changing decodeCorpus:
//
//	GOSCAPE_DECODE_CORPUS_OUT=/tmp/in.txt go test ./pkg/script/ -run TestDecode_ReferenceVectors
//	(in an Engine-TS checkout at the pin, with testdata/ts244gen copied to gen/)
//	bun run gen/decode.mts /tmp/in.txt pkg/script/testdata/ts244_decode_vectors.txt

//go:embed testdata/ts244_decode_vectors.txt
var decodeVectors string

// corpusScript is a script blob in pieces, so a seed can be built with any
// header, line table, instruction stream and trailer.
type corpusScript struct {
	name, source string
	key          uint32
	params       []byte
	lines        [][2]uint32
	code         []byte // the instruction stream, raw
	count        uint32 // the trailer's instruction count
	locals       [4]uint16
	switches     [][][2]int32
}

func (c corpusScript) blob() []byte {
	b := append([]byte(c.name), 0)
	b = append(b, c.source...)
	b = append(b, 0)
	b = binary.BigEndian.AppendUint32(b, c.key)
	b = append(b, byte(len(c.params)))
	b = append(b, c.params...)
	b = binary.BigEndian.AppendUint16(b, uint16(len(c.lines)))
	for _, l := range c.lines {
		b = binary.BigEndian.AppendUint32(b, l[0])
		b = binary.BigEndian.AppendUint32(b, l[1])
	}
	b = append(b, c.code...)
	b = binary.BigEndian.AppendUint32(b, c.count)
	for _, v := range c.locals {
		b = binary.BigEndian.AppendUint16(b, v)
	}
	sw := []byte{byte(len(c.switches))}
	for _, table := range c.switches {
		sw = binary.BigEndian.AppendUint16(sw, uint16(len(table)))
		for _, kv := range table {
			sw = binary.BigEndian.AppendUint32(sw, uint32(kv[0]))
			sw = binary.BigEndian.AppendUint32(sw, uint32(kv[1]))
		}
	}
	b = append(b, sw...)
	return binary.BigEndian.AppendUint16(b, uint16(len(sw)))
}

// code assembles instructions: an opcode followed by an int operand (encoded
// by the opcode's width) or a string.
func code(parts ...any) []byte {
	var b []byte
	for i := 0; i < len(parts); i += 2 {
		op := Opcode(parts[i].(int))
		b = binary.BigEndian.AppendUint16(b, uint16(op))
		switch v := parts[i+1].(type) {
		case string:
			b = append(append(b, v...), 0)
		case int:
			if isLargeOperand(op) {
				b = binary.BigEndian.AppendUint32(b, uint32(v))
			} else {
				b = append(b, byte(v))
			}
		}
	}
	return b
}

func decodeSeeds() [][]byte {
	const (
		pushInt = int(OpPushConstantInt)
		pushStr = int(OpPushConstantString)
		ret     = int(OpReturn)
		mes     = 2066
	)
	seeds := []corpusScript{
		// the smallest script the compiler writes
		{name: "[proc,a]", source: "a.rs2", key: 0xFFFFFFFF, lines: [][2]uint32{{0, 1}}, code: code(ret, 0), count: 1},
		// arguments, locals, parameter types, several lines
		{name: "[proc,sum]", source: "scripts/x/sum.rs2", key: 0xFFFFFFFF, params: []byte{105, 105, 115},
			lines: [][2]uint32{{0, 3}, {2, 4}, {5, 7}},
			code:  code(pushInt, 7, pushInt, -1, int(OpAdd), 0, pushStr, "total", mes, 0, ret, 0), count: 6, locals: [4]uint16{3, 1, 2, 1}},
		// a trigger with a lookup key and a switch
		{name: "[opnpc1,hans]", source: "scripts/areas/lumbridge/hans.rs2", key: 0x00012A0B,
			lines: [][2]uint32{{0, 10}, {4, 12}},
			code:  code(pushInt, 2, int(OpSwitch), 0, pushStr, "one", mes, 0, int(OpJump), 2, pushStr, "two", mes, 0, ret, 0), count: 8,
			switches: [][][2]int32{{{1, 0}, {2, 3}, {-5, 3}}}},
		// two switch tables, one empty, a duplicated key
		{name: "[label,s]", source: "s.rs2", key: 0xFFFFFFFF, lines: [][2]uint32{{0, 1}},
			code: code(pushInt, 0, int(OpSwitch), 1, ret, 0), count: 3,
			switches: [][][2]int32{{}, {{7, 1}, {7, 2}, {0x7FFFFFFF, -1}, {-0x80000000, 0}}}},
		// no instructions at all, no line table
		{name: "[proc,empty]", source: "", key: 0xFFFFFFFF},
		// empty name and path
		{name: "", source: "", key: 0, lines: [][2]uint32{{0, 1}}, code: code(ret, 0), count: 1},
		// strings: empty, high bytes, a slash-only and a nested path
		{name: "[proc,str]", source: "/", key: 0xFFFFFFFF, lines: [][2]uint32{{0, 2}},
			code: code(pushStr, "", pushStr, "caf\xe9 \xff", pushStr, "a/b", int(OpJoinString), 3, ret, 0), count: 5},
		{name: "[proc,path]", source: "a/b//c.rs2//", key: 0xFFFFFFFF, lines: [][2]uint32{{0, 2}}, code: code(ret, 0), count: 1},
		// what the compiler writes for return("😀"): the string's second byte
		// is a 0x00, so the stream is read one byte out of step from there
		{name: "[proc,t]", source: "t.rs2", key: 0xFFFFFFFF, lines: [][2]uint32{{0, 2}},
			code: append(code(pushStr, "=\x00"), code(ret, 0, pushStr, "", ret, 0)...), count: 4, locals: [4]uint16{1, 0, 1, 0}},
		// and for mes("😀")
		{name: "[proc,t]", source: "t.rs2", key: 0xFFFFFFFF, lines: [][2]uint32{{0, 2}},
			code: append(code(pushStr, "=\x00"), code(mes, 0, ret, 0)...), count: 3, locals: [4]uint16{1, 0, 1, 0}},
		// a line table that is not ascending, with negative entries
		{name: "[proc,lines]", source: "l.rs2", key: 0xFFFFFFFF,
			lines: [][2]uint32{{5, 9}, {0xFFFFFFFF, 3}, {2, 0xFFFFFFFE}, {1, 4}}, code: code(pushInt, 1, ret, 0), count: 2},
		// the trailer's count disagrees with the stream, both ways
		{name: "[proc,few]", source: "f.rs2", key: 0xFFFFFFFF, lines: [][2]uint32{{0, 1}}, code: code(pushInt, 1, ret, 0), count: 0},
		{name: "[proc,many]", source: "m.rs2", key: 0xFFFFFFFF, lines: [][2]uint32{{0, 1}}, code: code(pushInt, 1, ret, 0), count: 0xFFFFFFFF},
		// every operand width: the small core opcodes, a core opcode past the
		// table, a command opcode, the largest opcode
		{name: "[proc,ops]", source: "o.rs2", key: 0xFFFFFFFF, lines: [][2]uint32{{0, 1}},
			code: code(int(OpPopIntDiscard), 0, int(OpPopStringDiscard), 0, int(OpGosub), 1, int(OpJump), 1,
				int(OpPushVarp), 0x10005, 99, 0x01020304, 100, 0x7FFFFFFF, 101, 200, 4000, 1, 65535, 255, ret, 0), count: 10},
	}
	out := make([][]byte, len(seeds))
	for i, s := range seeds {
		out[i] = s.blob()
	}
	return out
}

// decodeCorpus is every blob of the vector file, in order.
func decodeCorpus() [][]byte {
	rng := rand.New(rand.NewPCG(244, 9))
	seeds := decodeSeeds()
	var out [][]byte
	add := func(b []byte) { out = append(out, slices.Clone(b)) }
	for _, s := range seeds {
		add(s)
	}
	for _, s := range seeds {
		// cut short at the end: every length
		for n := range len(s) {
			add(s[:n])
		}
		// cut short at the front (the trailer intact, the header gone)
		for n := 1; n < len(s); n += 1 + len(s)/24 {
			add(s[n:])
		}
		// a piece taken out of the middle
		for range 12 {
			at := rng.IntN(len(s))
			n := 1 + rng.IntN(min(8, len(s)-at))
			add(append(slices.Clone(s[:at]), s[at+n:]...))
		}
	}
	for i, s := range seeds {
		// one bit flipped: every bit of the smaller seeds and of every seed's
		// last 18 bytes (the trailer), a sample elsewhere
		for bit := range len(s) * 8 {
			if len(s) <= 40 || bit/8 >= len(s)-18 || rng.IntN(10) == 0 || (i == 8 && bit/8 >= len(s)-40) {
				m := slices.Clone(s)
				m[bit/8] ^= 1 << (bit % 8)
				add(m)
			}
		}
		// one to four bytes replaced
		for range 40 {
			m := slices.Clone(s)
			for range 1 + rng.IntN(4) {
				m[rng.IntN(len(m))] = byte(rng.IntN(256))
			}
			add(m)
		}
		// bytes of interest written over the counts: the trailer length, the
		// switch count, the first bytes after the two names
		for _, v := range []byte{0, 1, 2, 3, 0x7F, 0x80, 0xFE, 0xFF} {
			for _, at := range []int{len(s) - 1, len(s) - 2, len(s) - 3, len(s) - 15, len(s) - 16} {
				m := slices.Clone(s)
				m[at] = v
				add(m)
			}
		}
		// zero bytes appended, and random ones
		for _, n := range []int{1, 2, 13, 14, 15, 16, 64} {
			add(append(slices.Clone(s), make([]byte, n)...))
			m := slices.Clone(s)
			for range n {
				m = append(m, byte(rng.IntN(256)))
			}
			add(m)
		}
	}
	// all zeros, all ones, all one value
	for _, n := range []int{0, 1, 15, 16, 17, 20, 22, 28, 32, 64, 300} {
		add(make([]byte, n))
		add(slices.Repeat([]byte{0xFF}, n))
		add(slices.Repeat([]byte{'a'}, n))
	}
	// random bytes; and random bytes with a trailer length that fits
	for range 200 {
		m := make([]byte, rng.IntN(96))
		for i := range m {
			m[i] = byte(rng.IntN(256))
		}
		add(m)
	}
	for range 400 {
		m := make([]byte, 16+rng.IntN(64))
		for i := range m {
			m[i] = byte(rng.IntN(256))
			if rng.IntN(5) == 0 {
				m[i] = byte(rng.IntN(4))
			}
		}
		binary.BigEndian.PutUint16(m[len(m)-2:], uint16(rng.IntN(len(m)-13)))
		add(m)
	}
	return out
}

// decodeVerdict is the vector file's rendering of a decode: "throw <which>",
// or every field of the script. decode.mts writes the same from the
// reference's result.
func decodeVerdict(f *ScriptFile, err error) string {
	switch {
	case errors.Is(err, ErrScriptMinLength):
		return "throw min"
	case errors.Is(err, ErrScriptTrailer):
		return "throw trailer"
	case errors.Is(err, ErrScriptRange):
		return "throw range"
	case err != nil:
		return "throw ? " + err.Error()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "ok n=%x s=%x f=%x k=%d p=", f.Name, f.SourceFile, f.FileName, int32(f.LookupKey))
	for i, p := range f.ParamTypes {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(int(p)))
	}
	b.WriteString(" l=")
	for i := range f.PCs {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%d:%d", int32(f.PCs[i]), int32(f.Lines[i]))
	}
	fmt.Fprintf(&b, " c=%d,%d,%d,%d w=", f.IntLocalCount, f.StringLocalCount, f.IntArgCount, f.StringArgCount)
	for i, table := range f.SwitchTables {
		if i > 0 {
			b.WriteByte(';')
		}
		keys := make([]int32, 0, len(table))
		for k := range table {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if len(keys) == 0 {
			b.WriteByte('-')
		}
		for j, k := range keys {
			if j > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "%d:%d", k, table[k])
		}
	}
	b.WriteString(" i=")
	for i, op := range f.Opcodes {
		if i > 0 {
			b.WriteByte(',')
		}
		if op == OpPushConstantString {
			fmt.Fprintf(&b, "%d:s%x", op, f.StringOperands[i])
		} else {
			fmt.Fprintf(&b, "%d:%d", op, f.IntOperands[i])
		}
	}
	b.WriteString(" ln=")
	for i, pc := range []int{-1, 0, 1, 3, len(f.Opcodes)} {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(lineText(f, pc))
	}
	return b.String()
}

func TestDecode_ReferenceVectors(t *testing.T) {
	corpus := decodeCorpus()
	if out := os.Getenv("GOSCAPE_DECODE_CORPUS_OUT"); out != "" {
		w, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		bw := bufio.NewWriter(w)
		for _, blob := range corpus {
			fmt.Fprintln(bw, hex.EncodeToString(blob))
		}
		if err := errors.Join(bw.Flush(), w.Close()); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %d blobs to %s", len(corpus), out)
		return
	}

	row, counts := 0, map[string]int{}
	for line := range strings.Lines(decodeVectors) {
		line = strings.TrimRight(line, "\n")
		if line == "" || line[0] == '#' {
			continue
		}
		blobHex, want, _ := strings.Cut(line, "\t")
		if row >= len(corpus) || blobHex != hex.EncodeToString(corpus[row]) {
			t.Fatalf("vector %d is not blob %d of decodeCorpus: regenerate the file (see the top of this file)", row, row)
		}
		got := decodeVerdict(Decode(corpus[row]))
		if got != want {
			t.Errorf("blob %d (%s):\n got  %s\n want %s", row, blobHex, got, want)
		}
		if verdict, _, _ := strings.Cut(want, " n="); strings.HasPrefix(want, "ok ") {
			counts["ok"]++
		} else {
			counts[verdict]++
		}
		row++
	}
	if row != len(corpus) {
		t.Fatalf("%d vectors for %d blobs: regenerate the file", row, len(corpus))
	}
	t.Logf("%d blobs: %v", row, counts)
}

// FuzzDecode: no input makes Decode panic, and what it decodes it can also
// describe — every operand array as long as the opcodes.
func FuzzDecode(f *testing.F) {
	for i, blob := range decodeCorpus() {
		if i%40 == 0 {
			f.Add(blob)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := Decode(data)
		if err != nil {
			if s != nil {
				t.Fatal("a failed decode returned a script")
			}
			return
		}
		if len(s.IntOperands) != len(s.Opcodes) || len(s.StringOperands) != len(s.Opcodes) || len(s.PCs) != len(s.Lines) {
			t.Fatalf("operand arrays out of step: %d opcodes, %d ints, %d strings", len(s.Opcodes), len(s.IntOperands), len(s.StringOperands))
		}
		if len(s.Opcodes) > len(data)/3 {
			t.Fatalf("%d instructions from %d bytes", len(s.Opcodes), len(data))
		}
		_ = decodeVerdict(s, nil)
	})
}
