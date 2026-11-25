package objtype

import (
	"testing"

	packet2 "github.com/zsrv/goscape/pkg/io/packet"
)

// TestObjTypeDecodeCostIsSigned: config code 12 is read with g4s in TS
// (ObjType.ts:206 @3c16994c), so a cost with the top bit set is negative.
// The want values are what Engine-TS's Packet.g4s returns for the same four
// bytes under bun. goscape read them unsigned (4294967295 for ff ff ff ff).
func TestObjTypeDecodeCostIsSigned(t *testing.T) {
	tests := []struct {
		raw  uint32
		want int
	}{
		{0x00000001, 1},
		{0x7fffffff, 2147483647},
		{0x80000000, -2147483648},
		{0xffffffff, -1},
		{0xfffffc18, -1000},
	}
	for _, tt := range tests {
		pkt := packet2.NewPacket(nil)
		pkt.P1(12)
		pkt.P4(tt.raw)
		pkt.P1(0) // terminator

		ot := NewObjType(0)
		if err := DecodeType(pkt, ot); err != nil {
			t.Fatalf("DecodeType(%#x): %v", tt.raw, err)
		}
		if ot.Cost != tt.want {
			t.Errorf("cost bytes %#08x: Cost = %d, TS has %d", tt.raw, ot.Cost, tt.want)
		}
	}
}
