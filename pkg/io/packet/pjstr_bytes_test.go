package packet

import (
	"bytes"
	"testing"
)

// The expected bytes in this file were produced by Engine-TS's own Packet
// (io/Packet.ts @1d25566c) under bun: pjstr of the string for the text
// cases, gjstr followed by pjstr for the wire cases.

// TestPJStr_BytesOffTheWireGoBackUnchanged: a string read with GJStr holds
// the bytes as they were. TS reads each byte as the character with that
// code and writes the same byte back, so the round trip is the identity.
// goscape used to decode these strings as UTF-8, and wrote fd (the low
// byte of U+FFFD) for every byte at or above 0x80 that did not decode.
func TestPJStr_BytesOffTheWireGoBackUnchanged(t *testing.T) {
	tests := []struct {
		name string
		wire []byte // what the string was read from, without its terminator
	}{
		{"ASCII", []byte{0x68, 0x69}},
		{"pound sign", []byte{0xa3, 0x31}},
		{"e-acute as one byte", []byte{0x63, 0x61, 0x66, 0xe9}},
		{"a UTF-8 pair followed by a lone high byte", []byte{0xc3, 0xa9, 0xa3}},
		{"continuation and 0xff bytes", []byte{0x80, 0xff, 0x41}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := NewPacket(append(append([]byte{}, tt.wire...), 10, 0))
			str := in.GJStrLF()

			out := NewPacket(nil)
			out.PJStrLF(str)
			want := append(append([]byte{}, tt.wire...), 10)
			if got := out.Bytes(); !bytes.Equal(got, want) {
				t.Errorf("GJStr then PJStr of % x: got % x, TS writes % x", tt.wire, got, want)
			}
		})
	}
}

// TestPJStr_Text: a Go string that is text is written one byte per UTF-16
// code unit, as TS writes the same text.
func TestPJStr_Text(t *testing.T) {
	tests := []struct {
		str  string
		want []byte
	}{
		{"hi", []byte{0x68, 0x69, 0x0a}},
		{"café", []byte{0x63, 0x61, 0x66, 0xe9, 0x0a}},
		{"£100", []byte{0xa3, 0x31, 0x30, 0x30, 0x0a}},
		{"か", []byte{0x4b, 0x0a}},
		{"\U0001F600", []byte{0x3d, 0x00, 0x0a}},
		{"a b", []byte{0x61, 0xa0, 0x62, 0x0a}},
	}
	for _, tt := range tests {
		out := NewPacket(nil)
		out.PJStrLF(tt.str)
		if got := out.Bytes(); !bytes.Equal(got, tt.want) {
			t.Errorf("PJStr(%q): got % x, TS writes % x", tt.str, got, tt.want)
		}
	}
}

// TestPJStr_ValidUTF8BytesAreReadAsText records the one place the two
// readings collide. Bytes off the wire that happen to form valid multi-byte
// UTF-8 are indistinguishable from text, and are written as text: TS, which
// read them as separate characters, writes them back unchanged (c3 a9 and
// e3 81 8b). Getting this right needs the string's origin, which a Go
// string does not carry.
func TestPJStr_ValidUTF8BytesAreReadAsText(t *testing.T) {
	tests := []struct {
		wire   []byte
		got    []byte // what goscape writes
		tsWant []byte // what TS writes
	}{
		{[]byte{0xc3, 0xa9}, []byte{0xe9, 0x0a}, []byte{0xc3, 0xa9, 0x0a}},
		{[]byte{0xe3, 0x81, 0x8b}, []byte{0x4b, 0x0a}, []byte{0xe3, 0x81, 0x8b, 0x0a}},
	}
	for _, tt := range tests {
		in := NewPacket(append(append([]byte{}, tt.wire...), 10, 0))
		out := NewPacket(nil)
		out.PJStrLF(in.GJStrLF())
		if got := out.Bytes(); !bytes.Equal(got, tt.got) {
			t.Errorf("GJStr then PJStr of % x: got % x, want % x (TS writes % x)", tt.wire, got, tt.got, tt.tsWant)
		}
	}
}
