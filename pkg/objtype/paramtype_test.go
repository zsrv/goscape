package objtype

import (
	"testing"

	"github.com/zsrv/goscape/pkg/io/packet"
)

func newParamPacket(b0, b1, b2, b3 uint8) *packet.Packet {
	pkt := packet.NewPacket(nil)
	pkt.P1(b0)
	pkt.P1(b1)
	pkt.P1(b2)
	pkt.P1(b3)
	return pkt
}

func TestParamType_DecodeNegativeDefault(t *testing.T) {
	pt := NewParamType(0)
	pkt := newParamPacket(0xFF, 0xFF, 0xFF, 0xFF)
	if err := pt.Decode(2, pkt); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got, want := pt.DefaultInt, int32(-1); got != want {
		t.Errorf("DefaultInt: got %d, want %d", got, want)
	}
	if got, want := int(pt.DefaultInt), -1; got != want {
		t.Errorf("int(DefaultInt): got %d, want %d", got, want)
	}
}

func TestParamType_DecodePositiveDefault(t *testing.T) {
	pt := NewParamType(0)
	pkt := newParamPacket(0x00, 0x00, 0x00, 0x64)
	if err := pt.Decode(2, pkt); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got, want := pt.DefaultInt, int32(100); got != want {
		t.Errorf("DefaultInt: got %d, want %d", got, want)
	}
}

func TestParamType_DecodeMaxInt32(t *testing.T) {
	pt := NewParamType(0)
	pkt := newParamPacket(0x7F, 0xFF, 0xFF, 0xFF)
	if err := pt.Decode(2, pkt); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got, want := pt.DefaultInt, int32(2147483647); got != want {
		t.Errorf("DefaultInt: got %d, want %d", got, want)
	}
}

// TestNewParamType_DefaultAutoDisableTrue pins TS parity:
// src/cache/config/ParamType.ts:64 declares `autodisable = true` as the
// default. Goscape NewParamType previously omitted the field,
// silently producing AutoDisable=false (Go zero). NAI-194 fix.
func TestNewParamType_DefaultAutoDisableTrue(t *testing.T) {
	pt := NewParamType(0)
	if !pt.AutoDisable {
		t.Fatalf("AutoDisable default = false, want true (TS ParamType.ts:64)")
	}
}

// TestParamTypeGetType_Midi pins TS ParamType.getType case
// ScriptVarType.MIDI -> 'midi' (ParamType.ts:120-121 @2e3bcf43, added
// at the 254 pin).
func TestParamTypeGetType_Midi(t *testing.T) {
	pt := NewParamType(0)
	pt.Type = ScriptVarTypeMidi
	if got := pt.GetType(); got != "midi" {
		t.Errorf("GetType(MIDI=77): got %q, want \"midi\" (TS ParamType.ts:120-121 @2e3bcf43)", got)
	}
}

// TestNewParamType_DefaultTypeInt pins TS ParamType.ts:61 `type =
// ScriptVarType.INT`: a param config with no type opcode — what the packer
// writes for a pack/param.pack line no .param file defines — is an int
// param. Left at Go's zero it was no ScriptVarType at all ("unknown").
func TestNewParamType_DefaultTypeInt(t *testing.T) {
	pt := NewParamType(0)
	if pt.Type != ScriptVarTypeInt || pt.GetType() != "int" {
		t.Fatalf("Type default = %d (%s), want %d (int)", pt.Type, pt.GetType(), ScriptVarTypeInt)
	}
}

// TestParamType_DefaultString pins the two cases a string param without a
// value has: no default stated is "null", an empty default is empty.
func TestParamType_DefaultString(t *testing.T) {
	for name, tc := range map[string]struct {
		dat  []byte
		want string
	}{
		"none":  {[]byte{0}, "null"},
		"empty": {[]byte{5, '\n', 0}, ""},
		"set":   {[]byte{5, 'h', 'i', '\n', 0}, "hi"},
	} {
		t.Run(name, func(t *testing.T) {
			pt := NewParamType(0)
			if err := DecodeType(packet.NewPacket(tc.dat), pt); err != nil {
				t.Fatal(err)
			}
			if pt.DefaultString != tc.want {
				t.Errorf("DefaultString: got %q, want %q", pt.DefaultString, tc.want)
			}
		})
	}
}
