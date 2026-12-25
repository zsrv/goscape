package objtype

import (
	"fmt"
	"path/filepath"
	"testing"

	packet2 "github.com/zsrv/goscape/pkg/io/packet"
)

// TestNpcTypeDecodeRegenRate214 pins the opcode-214 (regenrate) decoder case,
// mirroring TS NpcType.ts:223-224 (`this.regenrate = dat.g2()`). The packer
// emits P1(214)+P2(value) for any `regenrate=` line (pkg/pack/npc.go:525), so a
// missing case here aborts the whole NPC config load with "unrecognized npc
// config code 214" — a latent CRITICAL until any Content .npc sets regenrate.
func TestNpcTypeDecodeRegenRate214(t *testing.T) {
	typ := NewNpcType(0)
	if typ.RegenRate != 100 {
		t.Fatalf("default RegenRate: got %d, want 100", typ.RegenRate)
	}
	if err := typ.Decode(214, packet2.NewPacket([]byte{0x12, 0x34})); err != nil {
		t.Fatalf("Decode(214): %v", err)
	}
	if typ.RegenRate != 0x1234 {
		t.Errorf("RegenRate after opcode 214: got %d, want %d", typ.RegenRate, 0x1234)
	}
}

// TestNpcTypeDecodeOpCodes30To39NoPanic pins L31: NpcType funnels all of
// codes 30-39 into one `op` array (TS NpcType.ts:141-146, `code >= 30 && < 40`,
// a 5-slot array JS grows on demand). The packer only emits op1-5 → codes
// 30-34, but a foreign cache with codes 35-39 must grow the slice rather than
// panic on the fixed 5-slot index. "hidden" is stored verbatim (no coercion).
func TestNpcTypeDecodeOpCodes30To39NoPanic(t *testing.T) {
	typ := NewNpcType(0)
	// code 30 → op[0]; code 31 → op[1] "hidden"; code 39 → op[9].
	if err := typ.Decode(30, packet2.NewPacket([]byte("Talk-to\n"))); err != nil {
		t.Fatalf("Decode(30): %v", err)
	}
	if err := typ.Decode(31, packet2.NewPacket([]byte("hidden\n"))); err != nil {
		t.Fatalf("Decode(31): %v", err)
	}
	if err := typ.Decode(39, packet2.NewPacket([]byte("Examine\n"))); err != nil {
		t.Fatalf("Decode(39): %v (op slice should grow, not panic)", err)
	}
	if got := typ.Op[0]; got != "Talk-to" {
		t.Errorf("Op[0]: got %q, want \"Talk-to\"", got)
	}
	if got := typ.Op[1]; got != "hidden" {
		t.Errorf("Op[1] (verbatim, not coerced): got %q, want \"hidden\"", got)
	}
	if len(typ.Op) < 10 {
		t.Fatalf("len(Op): got %d, want >= 10 (grown for code 39)", len(typ.Op))
	}
	if got := typ.Op[9]; got != "Examine" {
		t.Errorf("Op[9]: got %q, want \"Examine\"", got)
	}
}

func TestLoadNPCTypesFromPack(t *testing.T) {
	cacheDir := filepath.Join("..", "..", "data", "pack")
	configs, err := LoadNPCTypes(cacheDir)
	if err != nil {
		t.Skipf("no cache data: %v", err)
	}
	if len(configs.Configs) == 0 {
		t.Fatal("expected at least one NpcType, got 0")
	}
}

func TestNPCModeQueueConstants(t *testing.T) {
	// QUEUE1..QUEUE20 mirror TS NpcMode.ts:76-95 (values 47..66).
	// Used by consumeHuntTarget (NAI-10) to detect the direct-dispatch
	// branch via arithmetic: trigger = TriggerAiQueue1 + (mode - QUEUE1).
	if NPCModeQueue1 != 47 {
		t.Errorf("NPCModeQueue1: got %d, want 47", NPCModeQueue1)
	}
	if NPCModeQueue20 != 66 {
		t.Errorf("NPCModeQueue20: got %d, want 66", NPCModeQueue20)
	}
	if NPCModeQueue20-NPCModeQueue1 != 19 {
		t.Errorf("range: got %d, want 19 (20 consecutive values)",
			NPCModeQueue20-NPCModeQueue1)
	}
}

func TestNPCModeFullEnum(t *testing.T) {
	// Mirrors Engine-TS/src/engine/entity/NpcMode.ts:1-96.
	tests := []struct {
		name string
		got  int
		want int
	}{
		{"NPCModeNull", NPCModeNull, -1},
		{"NPCModeNone", NPCModeNone, 0},
		{"NPCModeWander", NPCModeWander, 1},
		{"NPCModePatrol", NPCModePatrol, 2},
		{"NPCModePlayerEscape", NPCModePlayerEscape, 3},
		{"NPCModePlayerFollow", NPCModePlayerFollow, 4},
		{"NPCModePlayerFace", NPCModePlayerFace, 5},
		{"NPCModePlayerFaceClose", NPCModePlayerFaceClose, 6},
		{"NPCModeOpPlayer1", NPCModeOpPlayer1, 7},
		{"NPCModeOpPlayer5", NPCModeOpPlayer5, 11},
		{"NPCModeApPlayer1", NPCModeApPlayer1, 12},
		{"NPCModeApPlayer5", NPCModeApPlayer5, 16},
		{"NPCModeOpLoc1", NPCModeOpLoc1, 17},
		{"NPCModeOpLoc5", NPCModeOpLoc5, 21},
		{"NPCModeApLoc1", NPCModeApLoc1, 22},
		{"NPCModeApLoc5", NPCModeApLoc5, 26},
		{"NPCModeOpObj1", NPCModeOpObj1, 27},
		{"NPCModeOpObj5", NPCModeOpObj5, 31},
		{"NPCModeApObj1", NPCModeApObj1, 32},
		{"NPCModeApObj5", NPCModeApObj5, 36},
		{"NPCModeOpNpc1", NPCModeOpNpc1, 37},
		{"NPCModeOpNpc5", NPCModeOpNpc5, 41},
		{"NPCModeApNpc1", NPCModeApNpc1, 42},
		{"NPCModeApNpc5", NPCModeApNpc5, 46},
		{"NPCModeQueue1", NPCModeQueue1, 47},
		{"NPCModeQueue20", NPCModeQueue20, 66},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				// t.Run already prefixes failures with tc.name.
				t.Errorf("got %d, want %d", tc.got, tc.want)
			}
		})
	}
}

func TestNPCTypeConfigs_ByName_HitViaConfigNames(t *testing.T) {
	nc := &NPCTypeConfigs{
		Configs:     []*NpcType{{ID: 0, DebugName: "first"}, {ID: 1, DebugName: "second"}},
		ConfigNames: map[string]int{"first": 0, "second": 1},
	}
	got := nc.ByName("second")
	if got == nil {
		t.Fatalf("ByName(second) = nil, want non-nil")
	}
	if got.ID != 1 || got.DebugName != "second" {
		t.Errorf("ByName(second) = {ID:%d, DebugName:%q}, want {ID:1, DebugName:\"second\"}", got.ID, got.DebugName)
	}
}

func TestNPCTypeConfigs_ByName_MissReturnsNil(t *testing.T) {
	nc := &NPCTypeConfigs{
		Configs:     []*NpcType{{ID: 0, DebugName: "only"}},
		ConfigNames: map[string]int{"only": 0},
	}
	if got := nc.ByName("absent"); got != nil {
		t.Errorf("ByName(absent) = %+v, want nil", got)
	}
}

func TestNPCTypeConfigs_ByName_NilReceiverReturnsNil(t *testing.T) {
	var nc *NPCTypeConfigs
	if got := nc.ByName("anything"); got != nil {
		t.Errorf("nil-receiver ByName = %+v, want nil", got)
	}
}

func TestNPCTypeConfigs_ByName_StaleIndexFallsThroughToLinearScan(t *testing.T) {
	nc := &NPCTypeConfigs{
		Configs:     []*NpcType{{ID: 0, DebugName: "other"}, {ID: 1, DebugName: "fresh"}},
		ConfigNames: map[string]int{"fresh": 5},
	}
	got := nc.ByName("fresh")
	if got == nil {
		t.Fatalf("stale-index ByName(fresh) = nil; want fallback hit at id=1")
	}
	if got.ID != 1 {
		t.Errorf("stale-index ByName(fresh).ID = %d, want 1", got.ID)
	}
}

func TestNPCTypeConfigs_ByName_LinearScanWhenConfigNamesEmpty(t *testing.T) {
	nc := &NPCTypeConfigs{
		Configs:     []*NpcType{{ID: 0, DebugName: "scan_me"}},
		ConfigNames: nil,
	}
	got := nc.ByName("scan_me")
	if got == nil || got.ID != 0 {
		t.Errorf("ByName(scan_me) with nil ConfigNames = %+v, want non-nil id=0", got)
	}
}

// TestNpcTypePostDecodeMaxRange pins the maxrange default introduced by
// Engine-TS 8139461a (TS NpcType.ts:118-126 @1d25566c). maxrange now defaults
// to -1 in the struct and is resolved by postDecode: unset means
// wanderrange + 2, and a maxrange below wanderrange is clamped up to it.
func TestNpcTypePostDecodeMaxRange(t *testing.T) {
	tests := []struct {
		name        string
		wanderRange int
		maxRange    int
		want        int
	}{
		{"unset derives wanderrange+2", 5, -1, 7},
		{"unset with larger wanderrange", 9, -1, 11},
		{"unset with zero wanderrange", 0, -1, 2},
		{"explicit below wanderrange clamps up", 5, 3, 5},
		{"explicit equal to wanderrange", 5, 5, 5},
		{"explicit above wanderrange untouched", 5, 8, 8},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			nt := NewNpcType(0)
			nt.WanderRange = tc.wanderRange
			nt.MaxRange = tc.maxRange
			nt.PostDecode()
			if nt.MaxRange != tc.want {
				t.Errorf("MaxRange: got %d, want %d (wanderrange=%d, maxrange in=%d)",
					nt.MaxRange, tc.want, tc.wanderRange, tc.maxRange)
			}
		})
	}
}

// TestNpcTypeDefaultMaxRangeIsUnset pins that the struct default is the -1
// sentinel, not the old flat 7 (TS NpcType.ts:102 @1d25566c).
func TestNpcTypeDefaultMaxRangeIsUnset(t *testing.T) {
	nt := NewNpcType(0)
	if nt.MaxRange != -1 {
		t.Errorf("MaxRange default: got %d, want -1 (unset sentinel)", nt.MaxRange)
	}
	if nt.WanderRange != 5 {
		t.Errorf("WanderRange default: got %d, want 5", nt.WanderRange)
	}
}

// TestNpcTypeDecodeWanderMaxRangeOpcodes pins the server opcode move from
// 200/201 to 26/27 (TS NpcType.ts:153-156 @1d25566c).
func TestNpcTypeDecodeWanderMaxRangeOpcodes(t *testing.T) {
	pkt := packet2.NewPacket(nil)
	pkt.P1(26)
	pkt.P2(9) // wanderrange
	pkt.P1(27)
	pkt.P2(14) // maxrange
	pkt.P1(0)

	nt := NewNpcType(0)
	if err := DecodeType(packet2.NewPacket(pkt.Bytes()), nt); err != nil {
		t.Fatalf("DecodeType: %v", err)
	}
	if nt.WanderRange != 9 {
		t.Errorf("WanderRange: got %d, want 9", nt.WanderRange)
	}
	if nt.MaxRange != 14 {
		t.Errorf("MaxRange: got %d, want 14", nt.MaxRange)
	}
}

// TestNpcTypeDecodeRetiredOpcodes pins that opcodes this revision does not
// have are not accepted: 99 to 103 (of later revisions) and the old
// 200/201 wanderrange/maxrange slots.
func TestNpcTypeDecodeRetiredOpcodes(t *testing.T) {
	for _, code := range []uint8{99, 100, 101, 102, 103, 200, 201} {
		t.Run(fmt.Sprintf("opcode_%d", code), func(t *testing.T) {
			pkt := packet2.NewPacket(nil)
			pkt.P1(code)
			pkt.P2(1)
			pkt.P1(0)

			nt := NewNpcType(0)
			if err := DecodeType(packet2.NewPacket(pkt.Bytes()), nt); err == nil {
				t.Errorf("DecodeType(opcode %d): got nil error, want unrecognized-opcode error", code)
			}
		})
	}
}

// TestNpcTypeDecodeHasAlpha pins client opcode 16.
func TestNpcTypeDecodeHasAlpha(t *testing.T) {
	nt := NewNpcType(0)
	if err := DecodeType(packet2.NewPacket([]byte{16, 0}), nt); err != nil {
		t.Fatal(err)
	}
	if !nt.HasAlpha {
		t.Error("HasAlpha: got false, want true")
	}
}
