package rsbuf

import (
	"bytes"
	"strings"
	"testing"
)

// setupNpc is a test helper that registers nid with ntype in b and calls
// ComputeNpc with sentinel defaults (same level=0, x=3200, z=3200 as the
// local player, active=true, RunDir=-1, WalkDir=-1, Masks=0). An optional
// modify callback may mutate the *Npc directly after ComputeNpc so that
// individual tests can set Tele, NID, Observers, Masks, etc.
func setupNpc(b *Buf, nid, ntype int32, modify func(n *Npc)) {
	b.AddNpc(nid, ntype)
	b.ComputeNpc(
		nid, ntype,
		3200, 0, 3200, // x, level, z — same zone as local player
		false,  // tele
		false,  // jump
		-1, -1, // runDir, walkDir
		true,       // active
		0,          // masks
		-1, -1, -1, // faceEntity, faceX, faceZ
		-1, -1, // orientationX, orientationZ
		-1, -1, // damageTaken, damageType
		-1, -1, // damageTaken2, damageType2
		-1, -1, // currentHitpoints, baseHitpoints
		-1, -1, // animID, animDelay
		nil,        // say
		-1, -1, -1, // graphicID, graphicHeight, graphicDelay
	)
	if modify != nil {
		modify(b.npcs[nid])
		// modify may have set masks: encode their payloads, as ComputeNpc
		// would have.
		b.npcRenderer.computeInfo(b.npcs[nid])
	}
}

func TestNpcInfo_Encode_Empty(t *testing.T) {
	b := New()
	ni := NewNpcInfo()
	b.AddPlayer(1)
	// Position self at (3200, 0, 3200) — no NPCs registered, so nearby/tracked
	// sets are both empty. 44-arg ComputePlayer signature (verify against
	// (*Buf).ComputePlayer in pkg/rsbuf/buf.go).
	b.ComputePlayer(
		1,             // pid
		3200, 0, 3200, // x, level, z
		3200, 3200, // originX, originZ
		false, false, // tele, jump
		-1, -1, // runDir, walkDir
		VisibilityDefault, // visibility
		0,                 // staffModLevel
		true,              // active
		0,                 // masks
		nil,               // appearance
		-1,                // lastAppearance
		-1,                // faceEntity
		-1, -1,            // faceX, faceZ
		-1, -1, // orientationX, orientationZ
		-1, -1, // damageTaken, damageType
		-1, -1, // damageTaken2, damageType2
		-1, -1, // currentHitpoints, baseHitpoints
		-1, -1, // animID, animDelay
		nil,          // say
		nil, 0, 0, 0, // message, color, effect, ignored
		-1, -1, -1, // graphicID, graphicHeight, graphicDelay
		-1, -1, // exactStartX, exactStartZ
		-1, -1, // exactEndX, exactEndZ
		-1, -1, -1, // exactMoveStart, exactMoveEnd, exactMoveDirection
	)

	out := ni.Encode(b, 0, 1, 0, 0, false)

	// Skeleton: writeNpcs emits PBit(8, 0) → 8 bits exactly → 1 byte after AccessBytes.
	// writeNewNpcs is a no-op; updates buffer empty; no terminator.
	if len(out) != 1 {
		t.Errorf("empty NpcInfo: got %d bytes, want 1; payload=% x", len(out), out)
	}
	if len(out) >= 1 && out[0] != 0 {
		t.Errorf("empty NpcInfo first byte: got 0x%02x, want 0x00 (8-bit zero count)", out[0])
	}
}

// ── Mode-branch tests (tracked NPC survives the reject gauntlet) ─────────────

// TestNpcInfo_TrackedNpc_Idle pins the idle branch: NPC at same level,
// in-distance, !Tele, Active, NID>=0; RunDir=-1, WalkDir=-1, Masks=0.
// writeNpcs emits: PBit(8,1) + PBit(1,0) = 9 bits → 2 bytes: 0x01 0x00.
func TestNpcInfo_TrackedNpc_Idle(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, nil)
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	// PBit(8,1)+PBit(1,0) = 9 bits → 2 bytes: 00000001 0_______
	// byte 0 = 0x01; byte 1 = 0x00
	if len(out) < 2 {
		t.Fatalf("tracked-idle: got %d bytes, want >= 2; bytes: % x", len(out), out)
	}
	if out[0] != 0x01 {
		t.Errorf("tracked-idle byte[0]: got 0x%02x, want 0x01 (count=1)", out[0])
	}
	if out[1] != 0x00 {
		t.Errorf("tracked-idle byte[1]: got 0x%02x, want 0x00 (idle bit=0)", out[1])
	}
}

// TestNpcInfo_TrackedNpc_Walk pins the walk branch: WalkDir=2, RunDir=-1,
// no high-def payload.
// writeNpcs emits: PBit(8,1)+PBit(1,1)+PBit(2,1)+PBit(3,2)+PBit(1,0)
// = 15 bits → 2 bytes: 00000001 10101000 = 0x01 0xa8.
func TestNpcInfo_TrackedNpc_Walk(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, func(n *Npc) {
		n.WalkDir = 2
		// RunDir stays -1 (default from setupNpc)
	})
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	// PBit(8,1)+PBit(1,1)+PBit(2,1)+PBit(3,2)+PBit(1,0) = 15 bits → 2 bytes.
	// bits: 00000001 1 01 010 0 → 00000001 10101000 = 0x01 0xa8
	if len(out) < 2 {
		t.Fatalf("tracked-walk: got %d bytes, want >= 2; bytes: % x", len(out), out)
	}
	if out[0] != 0x01 || out[1] != 0xa8 {
		t.Errorf("tracked-walk: got % x, want 01 a8", out)
	}
	// NPC was NOT removed — still in tracking set.
	if !b.players[1].Build.Npcs.Contains(7) {
		t.Error("walk-mode NPC should remain in tracking set after Encode")
	}
}

// TestNpcInfo_TrackedNpc_Run pins the run branch: RunDir=4, WalkDir=2,
// no high-def payload.
// writeNpcs emits: PBit(8,1)+PBit(1,1)+PBit(2,2)+PBit(3,2)+PBit(3,4)+PBit(1,0)
// = 18 bits → 3 bytes: 0x01 0xca 0x00.
func TestNpcInfo_TrackedNpc_Run(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, func(n *Npc) {
		n.WalkDir = 2
		n.RunDir = 4
	})
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	// PBit(8,1)+PBit(1,1)+PBit(2,2)+PBit(3,2)+PBit(3,4)+PBit(1,0) = 18 bits → 3 bytes.
	// bits: 00000001 1 10 010 100 0 → 00000001 11001010 0_______
	// byte 0 = 0x01; byte 1 = 11001010 = 0xca; byte 2 = 0x00
	if len(out) < 3 {
		t.Fatalf("tracked-run: got %d bytes, want >= 3; bytes: % x", len(out), out)
	}
	if out[0] != 0x01 || out[1] != 0xca || out[2] != 0x00 {
		t.Errorf("tracked-run: got % x, want 01 ca 00", out)
	}
}

// TestNpcInfo_TrackedNpc_Extend pins the extend-only branch: RunDir=-1,
// WalkDir=-1, but the npc has an update block this tick (an anim).
// writeNpcs emits PBit(8,1)+PBit(1,1)+PBit(2,0) = 11 bits, Encode adds the
// 14-bit 16383 terminator because a block follows, and after AccessBytes
// comes the block: mask 0x02, anim 0x1234, delay 5. The bytes are what
// Engine-TS's rsbuf produces for the same state.
func TestNpcInfo_TrackedNpc_Extend(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, func(n *Npc) {
		n.Masks = NpcMaskAnim
		n.AnimID = 0x1234
		n.AnimDelay = 5
	})
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	//   bits 0-7:   PBit(8,1)              → byte 0 = 0x01
	//   bits 8-10:  PBit(1,1)+PBit(2,0)    → "100"
	//   bits 11-24: PBit(14,16383)         → 14 ones (terminator)
	//   AccessBytes pads to byte 4
	//   bytes 4-7:  02 12 34 05
	want := []byte{0x01, 0x9f, 0xff, 0x80, 0x02, 0x12, 0x34, 0x05}
	if !bytes.Equal(out, want) {
		t.Errorf("tracked-extend: got % x, want % x", out, want)
	}
}

// ── Remove-branch tests ────────────────────────────────────────────────────

// removeLeafInOutput returns true if the 3-bit "1 11" remove-leaf is present
// at the expected bit offset after PBit(8,1): bits 8,9,10 = "111".
// Bit 8 is the MSB of byte[1]; bits 9-10 are the next two bits of byte[1].
// So byte[1] high nibble should have bits `111_____` ≥ 0xe0.
func removeLeafInOutput(out []byte) bool {
	if len(out) < 2 {
		return false
	}
	// PBit(8,1) consumes byte 0 = 0x01.
	// The remove leaf "1 11" occupies bits [8..10] of byte[1]:
	// byte[1] & 0xe0 must be 0xe0.
	return out[0] == 0x01 && (out[1]&0xe0) == 0xe0
}

// TestNpcInfo_TrackedNpc_RemoveBecauseSlotEmpty: nid is in tracking set but
// b.npcs[nid] is nil (RemoveNpc was called). The bounds/nil-slot branch fires;
// decObservers no-ops (slot is nil). NPC is removed from tracking set.
func TestNpcInfo_TrackedNpc_RemoveBecauseSlotEmpty(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	// Insert nid into tracking set WITHOUT setting up an Npc slot.
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	// Remove-leaf must appear (no panic even with nil slot).
	if !removeLeafInOutput(out) {
		t.Errorf("slot-empty remove: expected remove-leaf in output % x", out)
	}
	// nid 7 must be gone from the tracking set.
	if b.players[1].Build.Npcs.Contains(7) {
		t.Error("slot-empty remove: nid 7 should be removed from tracking set after Encode")
	}
}

// TestNpcInfo_TrackedNpc_RemoveBecauseNidSentinel: b.npcs[nid].NID == -1.
// Observer counter must decrement from 5 to 4; nid removed from tracking set;
// remove-leaf emitted.
func TestNpcInfo_TrackedNpc_RemoveBecauseNidSentinel(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, func(n *Npc) {
		n.NID = -1 // sentinel
		n.Observers = 5
	})
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	if !removeLeafInOutput(out) {
		t.Errorf("NID=-1 remove: expected remove-leaf in output % x", out)
	}
	if b.players[1].Build.Npcs.Contains(7) {
		t.Error("NID=-1 remove: nid 7 should not be in tracking set after Encode")
	}
	if got := b.NpcForTest(7).Observers; got != 4 {
		t.Errorf("NID=-1 remove: Observers after remove: got %d, want 4", got)
	}
}

// TestNpcInfo_TrackedNpc_RemoveBecauseTele: NPC has Tele=true.
// writeNpcs removes the NPC (emits remove-leaf, decrements Observers 5→4).
// writeNewNpcs immediately re-discovers and re-adds it (filter_npc does not
// check Tele — mirrors Rust build.rs:324). End state: nid is back in
// tracking set, Observers returns to 5, remove-leaf still in output
// (before the add-leaf).
//
// This matches the Rust reference behavior (info.rs:478-480 removes;
// info.rs:511-528 re-adds in the same tick for a teleporting NPC that is
// still within range and active). The remove-leaf IS emitted (the
// remove-leaf clears the NPC from the client's tracked set so the
// add-leaf re-registers it with the new tile position).
func TestNpcInfo_TrackedNpc_RemoveBecauseTele(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, func(n *Npc) {
		n.Tele = true
		n.Observers = 5
	})
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	// The remove-leaf must appear in the output (writeNpcs emits it first).
	if !removeLeafInOutput(out) {
		t.Errorf("tele remove: expected remove-leaf in output % x", out)
	}
	// After writeNewNpcs re-adds the NPC, nid 7 is back in the tracking set.
	if !b.players[1].Build.Npcs.Contains(7) {
		t.Error("tele remove: nid 7 should be back in tracking set (re-added by writeNewNpcs)")
	}
	// Observers: decremented 5→4 in writeNpcs, incremented 4→5 in writeNewNpcs.
	if got := b.NpcForTest(7).Observers; got != 5 {
		t.Errorf("tele remove: Observers after remove+re-add: got %d, want 5", got)
	}
}

// TestNpcInfo_TrackedNpc_RemoveBecauseLevelMismatch: self at level=0, NPC
// at level=1. Level comparison fires remove.
func TestNpcInfo_TrackedNpc_RemoveBecauseLevelMismatch(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil) // level 0
	b.AddNpc(7, 100)
	b.ComputeNpc(
		7, 100,
		3200, 1, 3200, // level=1 — mismatch with player level=0
		false, false, -1, -1, true, 0, // tele, jump, runDir, walkDir, active, masks
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, nil, -1, -1, -1,
	)
	b.npcs[7].Observers = 5
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	if !removeLeafInOutput(out) {
		t.Errorf("level-mismatch remove: expected remove-leaf in output % x", out)
	}
	if b.players[1].Build.Npcs.Contains(7) {
		t.Error("level-mismatch remove: nid 7 should not be in tracking set after Encode")
	}
	if got := b.NpcForTest(7).Observers; got != 4 {
		t.Errorf("level-mismatch remove: Observers after remove: got %d, want 4", got)
	}
}

// TestNpcInfo_TrackedNpc_RemoveBecauseOutOfDistance: self at (3200, 0, 3200);
// NPC at (3200+16*8, 0, 3200). Chebyshev distance in tiles = 16*8 = 128 >
// preferredViewDistance(15). Out-of-distance branch fires.
func TestNpcInfo_TrackedNpc_RemoveBecauseOutOfDistance(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil) // x=3200, z=3200, level=0
	npcX := 3200 + 16*8         // 128 tiles away — distance > 15
	b.AddNpc(7, 100)
	b.ComputeNpc(
		7, 100,
		npcX, 0, 3200,
		false, false, -1, -1, true, 0, // tele, jump, runDir, walkDir, active, masks
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, nil, -1, -1, -1,
	)
	b.npcs[7].Observers = 5
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	if !removeLeafInOutput(out) {
		t.Errorf("out-of-distance remove: expected remove-leaf in output % x", out)
	}
	if b.players[1].Build.Npcs.Contains(7) {
		t.Error("out-of-distance remove: nid 7 should not be in tracking set after Encode")
	}
	if got := b.NpcForTest(7).Observers; got != 4 {
		t.Errorf("out-of-distance remove: Observers after remove: got %d, want 4", got)
	}
}

// TestNpcInfo_TrackedNpc_RemoveBecauseInactive: NPC has Active=false.
// Observer counter decrements; nid removed; remove-leaf emitted.
func TestNpcInfo_TrackedNpc_RemoveBecauseInactive(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	b.AddNpc(7, 100)
	b.ComputeNpc(
		7, 100,
		3200, 0, 3200,
		false, false, -1, -1, // tele, jump, runDir, walkDir
		false, // active=false
		0,
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, nil, -1, -1, -1,
	)
	b.npcs[7].Observers = 5
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	if !removeLeafInOutput(out) {
		t.Errorf("inactive remove: expected remove-leaf in output % x", out)
	}
	if b.players[1].Build.Npcs.Contains(7) {
		t.Error("inactive remove: nid 7 should not be in tracking set after Encode")
	}
	if got := b.NpcForTest(7).Observers; got != 4 {
		t.Errorf("inactive remove: Observers after remove: got %d, want 4", got)
	}
}

// ── writeNewNpcs tests ────────────────────────────────────────────────────────

// TestNpcInfo_NewNpcs_DiscoversAndAdds: 1 NPC near self, Build.Npcs empty
// initially. After Encode: nid is in tracking set, Observers incremented to 1,
// and the output bit stream contains the 37-bit add-leaf.
//
// Add-leaf bit layout (rev-274: jump bit added between dz and extend, crate
// 66911610; 254: nid widened 13→14 bits, crate 304955d5):
// PBit(8,0) [count] + PBit(14,nid) + PBit(11,ntype) +
// PBit(5,dx&0x1f) + PBit(5,dz&0x1f) + PBit(1,jump) + PBit(1,1) [extend always
// 1 for new add]. With nid=7, ntype=100, self=(3200,0,3200),
// npc=(3200,0,3200), jump=false → dx=0,dz=0:
//
//	bits 0-7:  0x00 (count=0)
//	bits 8-21: 0b00000000000111 = 7  → nid
//	bits 22-32: 0b00001100100 = 100 → ntype
//	bits 33-37: 0b00000 → dx=0
//	bits 38-42: 0b00000 → dz=0
//	bit 43:    0 → jump (rev-274 NEW)
//	bit 44:    1 → extend
//
// Total: 45 bits → 6 bytes (rounded up). First byte 0x00 (count=0).
func TestNpcInfo_NewNpcs_DiscoversAndAdds(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, nil)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	// nid 7 must be in tracking set after Encode.
	if !b.PlayerForTest(1).Build.Npcs.Contains(7) {
		t.Error("DiscoversAndAdds: nid 7 should be in tracking set after Encode")
	}
	// Observer counter must have been incremented from 0 to 1.
	if got := b.NpcForTest(7).Observers; got != 1 {
		t.Errorf("DiscoversAndAdds: Observers after add: got %d, want 1", got)
	}
	// Output must be longer than the 1-byte empty-case (count byte only).
	if len(out) <= 1 {
		t.Errorf("DiscoversAndAdds: got %d bytes, want > 1 (add-leaf present); bytes: % x", len(out), out)
	}
	// First byte = PBit(8, 0) = 0x00 (tracked-count = 0).
	if out[0] != 0x00 {
		t.Errorf("DiscoversAndAdds: byte[0] = 0x%02x, want 0x00 (count=0)", out[0])
	}
}

// TestNpcInfo_NewNpcs_RespectsPreferredCap: 256 NPCs (nids 1-256) all at
// self's coord. After Encode, exactly 255 are in tracking (preferredNpcs cap).
//
// The cap mechanism is GetNearbyNpcs's internal
//
//	remaining := int(preferredNpcs) - count
//
// guard: when Build.Npcs starts empty (count=0), GetNearbyNpcs returns at
// most 255 candidates regardless of how many NPCs are registered in the zone.
// The 256th NPC is silently excluded by GetNearbyNpcs, not by writeNewNpcs's
// own Len() >= preferredNpcs check. The test asserts the observable end-state (255 added),
// not which internal check fired.
func TestNpcInfo_NewNpcs_RespectsPreferredCap(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	// Register 256 NPCs (nids 1-256), all at self's coord (3200, 0, 3200).
	for nid := int32(1); nid <= 256; nid++ {
		setupNpc(b, nid, 100, nil)
	}

	ni := NewNpcInfo()
	ni.Encode(b, 0, 1, 0, 0, false)

	got := b.PlayerForTest(1).Build.Npcs.Len()
	// GetNearbyNpcs caps at preferredNpcs (255) regardless of how many are
	// registered; writeNewNpcs can add at most what GetNearbyNpcs returns.
	if got != 255 {
		t.Errorf("RespectsPreferredCap: Build.Npcs.Len() = %d, want 255", got)
	}
}

// TestNpcInfo_NewNpcs_ByteBudgetOverflow_Stops: when an npc does not fit the
// budget the loop returns without adding it and without writing anything
// (TS rsbuf/info.ts:350-352 `if (!this.fits(...)) return;`). No block was
// written, so Encode writes no terminator either: the packet is the count
// byte alone.
//
// This test used to pin a 14-bit terminator written by the loop itself on
// overflow. TS has no such write; with a block already queued the packet
// then carried the terminator twice. TestTSParityCases/npc-budget-stop
// pins the bytes of that case against TS.
func TestNpcInfo_NewNpcs_ByteBudgetOverflow_Stops(t *testing.T) {
	const nid = int32(7)
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, nid, 100, nil)

	ni := NewNpcInfo()
	// pos 4991: ((8+36+7)>>3) + (4991+1) + 0 = 4998 > 4997.
	out := ni.Encode(b, 4991, 1, 0, 0, false)

	if b.PlayerForTest(1).Build.Npcs.Contains(nid) {
		t.Error("ByteBudgetOverflow: nid 7 should NOT be in tracking set")
	}
	if got := b.NpcForTest(nid).Observers; got != 0 {
		t.Errorf("ByteBudgetOverflow: Observers = %d, want 0 (not incremented)", got)
	}
	if want := []byte{0x00}; !bytes.Equal(out, want) {
		t.Errorf("ByteBudgetOverflow: got % x, want % x (count only, no terminator)", out, want)
	}

	// One byte less of pos and it fits.
	out = ni.Encode(b, 4990, 1, 0, 0, false)
	if !b.PlayerForTest(1).Build.Npcs.Contains(nid) {
		t.Errorf("pos 4990: nid 7 should be tracked; bytes % x", out)
	}
}

// TestNpcInfo_ObserverCountFloorsAtZero: NPC with Observers=0, forced into a
// remove condition via level mismatch (NPC at level=1, player at level=0).
// Level mismatch both triggers remove in writeNpcs AND prevents re-discovery
// by filterNpc (which also rejects level mismatches). Verifies that
// decObservers floors at 0 and does NOT underflow to -1.
//
// Note: Tele=true alone cannot be used here — filter_npc does not check Tele
// (matches Rust build.rs:324), so a teleporting NPC that is still in range
// and active would be re-added by writeNewNpcs in the same tick.
func TestNpcInfo_ObserverCountFloorsAtZero(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil) // player at level=0
	b.AddNpc(7, 100)
	b.ComputeNpc(
		7, 100,
		3200, 1, 3200, // level=1 — mismatch with player level=0; prevents re-add
		false, false, -1, -1, true, 0, // tele, jump, runDir, walkDir, active, masks
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, nil, -1, -1, -1,
	)
	b.npcs[7].Observers = 0
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	ni.Encode(b, 0, 1, 0, 0, false)

	// decObservers must floor at 0 — not decrement to -1.
	if got := b.NpcForTest(7).Observers; got != 0 {
		t.Errorf("ObserverCountFloorsAtZero: Observers = %d, want 0 (floored)", got)
	}
}

// TestNpcInfo_NewNpcs_SkipsAlreadyTracked: pre-insert nid into Build.Npcs
// BEFORE Encode. filterNpc (buildarea.go:218) excludes already-tracked
// candidates from GetNearbyNpcs, so the NPC never appears in the candidates
// slice. The in-loop Contains check in writeNewNpcs is a defensive fallback
// for any hypothetical duplicate.
//
// Asserts: no double-add (Observers stays 0), Build.Npcs still contains nid,
// and no add-leaf appears in the output (output is only the 1-byte count).
func TestNpcInfo_NewNpcs_SkipsAlreadyTracked(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, nil)
	// Pre-insert nid=7 into Build.Npcs BEFORE Encode.
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	// Build.Npcs must still contain nid=7 (not double-removed).
	if !b.PlayerForTest(1).Build.Npcs.Contains(7) {
		t.Error("SkipsAlreadyTracked: nid 7 should still be in tracking set after Encode")
	}
	// Observers must be 0 — no add (already tracked before Encode).
	if got := b.NpcForTest(7).Observers; got != 0 {
		t.Errorf("SkipsAlreadyTracked: Observers = %d, want 0 (no double-increment)", got)
	}
	// No add-leaf: output is just the tracked-delta loop result for 1 NPC.
	// PBit(8,1) + PBit(1,0) = 9 bits → 2 bytes (idle branch: no walk/run/extend).
	if len(out) != 2 {
		t.Errorf("SkipsAlreadyTracked: got %d bytes, want 2 (tracked idle, no add-leaf); bytes: % x", len(out), out)
	}
}

// TestNpcInfo_Encode_OutputBytesAreCopy regression-locks the
// make+copy pattern at the end of (ni *NpcInfo).Encode (T3.2).
// Each Encode call returns an independent byte slice; the next
// Encode call mutates ni.buf.Data (truncates + rewrites) but must
// not corrupt the previously-returned slice.
func TestNpcInfo_Encode_OutputBytesAreCopy(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, nil) // NPC near self at default coords
	ni := NewNpcInfo()

	out1 := ni.Encode(b, 0, 1, 0, 0, false)
	out1Saved := append([]byte(nil), out1...)

	// Mutate the NPC to force a different branch in the second Encode.
	// out1 added the NPC via writeNewNpcs (Build.Npcs now contains 7);
	// out2 will see it in writeNpcs's tracked-loop and emit the walk-mode
	// branch instead of the add-leaf, producing different bytes.
	b.npcs[7].WalkDir = 2
	out2 := ni.Encode(b, 0, 1, 0, 0, false)

	if !bytes.Equal(out1, out1Saved) {
		t.Errorf("out1 mutated after second Encode: got %x, want %x", out1, out1Saved)
	}
	if bytes.Equal(out1, out2) {
		t.Errorf("out2 identical to out1 (expected different branch); both = %x", out1)
	}
}

// TestNpcInfo_FaceCoord_PreservedAcrossEncode pins that Encode does not
// mutate b.npcs[nid].FaceX or FaceZ. The encoder reads NpcHighDefOf /
// NpcLowDefOf (eager Renderer) for the face-coord wire bits but never
// writes back to the Npc struct.
//
// NAI-31 will port the upstream Rust lowdefinition fallback ladder
// (info.rs:642-664) where face_x falls back to orientation_x when
// face_x == -1. At that point this test expands to pin the fallback
// fires when face_x is -1; for NAI-30, the placeholder pins
// non-mutation only.
func TestNpcInfo_FaceCoord_PreservedAcrossEncode(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, func(n *Npc) {
		n.FaceX = 12345
		n.FaceZ = 67890
	})
	// Pre-track the NPC so writeNpcs's tracked loop iterates it
	// (rather than writeNewNpcs's add path, which is also non-mutating
	// but exercises a different code path).
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	ni.Encode(b, 0, 1, 0, 0, false)

	if got := b.npcs[7].FaceX; got != 12345 {
		t.Errorf("FaceX mutated by Encode: got %d, want 12345", got)
	}
	if got := b.npcs[7].FaceZ; got != 67890 {
		t.Errorf("FaceZ mutated by Encode: got %d, want 67890", got)
	}
}

// TestNpcInfo_Orientation_PreservedAcrossEncode pins that Encode does
// not mutate b.npcs[nid].OrientationX or OrientationZ. Per Rust
// upstream npc.rs:68-71, orientation values persist across cleanup
// (and across Encode). The encoder's fallback ladder uses orientation
// as the face_x fallback when face_x == -1 (info.rs:328-340); the
// orientation producer (set_orient script + npc-config initial
// orientation) is deferred to the engine-port series per NAI-30-D1.
// This test pins non-mutation.
func TestNpcInfo_Orientation_PreservedAcrossEncode(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, func(n *Npc) {
		n.OrientationX = 256
		n.OrientationZ = 512
	})
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	ni.Encode(b, 0, 1, 0, 0, false)

	if got := b.npcs[7].OrientationX; got != 256 {
		t.Errorf("OrientationX mutated by Encode: got %d, want 256", got)
	}
	if got := b.npcs[7].OrientationZ; got != 512 {
		t.Errorf("OrientationZ mutated by Encode: got %d, want 512", got)
	}
}

// TestNpcInfo_FaceEntity_PreservedAcrossEncode pins that Encode does
// not mutate b.npcs[nid].FaceEntity. Per Rust upstream npc.rs:68-71,
// FaceEntity persists across cleanup. NAI-31 may add fallback semantics
// for FaceEntity when no producer set it; for NAI-30, the placeholder
// pins non-mutation.
func TestNpcInfo_FaceEntity_PreservedAcrossEncode(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, func(n *Npc) {
		n.FaceEntity = 42
	})
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	ni.Encode(b, 0, 1, 0, 0, false)

	if got := b.npcs[7].FaceEntity; got != 42 {
		t.Errorf("FaceEntity mutated by Encode: got %d, want 42", got)
	}
}

// readBitsRange extracts a range of bits [start, start+n) from a byte
// slice MSB-first within each byte. Used for terminator-position
// assertions where GBit's uint8 return doesn't fit a 14-bit value.
func readBitsRange(data []byte, start, n int) int {
	v := 0
	for i := range n {
		bitIdx := start + i
		byteIdx := bitIdx >> 3
		bitInByte := 7 - (bitIdx & 7)
		bit := (int(data[byteIdx]) >> bitInByte) & 1
		v = (v << 1) | bit
	}
	return v
}

// TestNpcInfo_Encode_EmitsTerminatorBeforeMaskPayloads is the NAI-31
// Bundle 3 regression: NpcInfo.Encode must emit the 14-bit 16383
// terminator (254 wire, crate 304955d5) after the bit-packed new-NPCs
// section and before the AccessBytes-aligned mask-payload section.
//
// Without the terminator, the Java client's getNpcPosNewVis loops
// `bitPos + N < packetSize*8` and exits only on the terminator sentinel
// OR on bit-budget exhaustion; it reads bits past the new-NPCs section
// into the mask-payload bytes, parses garbage NTypes, and crashes
// ("Error: T2").
//
// Setup: 1 player at default coord, 1 NPC nid=7 ntype=100. Introducing it
// writes a block (mask 0x80 + face coord), so the terminator branch fires.
//
// Bit layout after Encode (rev-274 jump bit shifts the terminator 44→45):
//
//	bits  0-7:   PBit(8,0)        — count
//	bits  8-21:  PBit(14,7)       — nid
//	bits 22-32:  PBit(11,100)     — ntype
//	bits 33-37:  PBit(5,0)        — dx
//	bits 38-42:  PBit(5,0)        — dz
//	bit  43:     PBit(1,0)        — jump (rev-274 NEW; jump=false here)
//	bit  44:     PBit(1,1)        — extend
//	bits 45-58:  PBit(14,16383)   — terminator (the bug fix)
//	bytes 8+:    mask payload bytes (after AccessBytes)
//
// Assertion: bits 45-58 must equal 16383.
func TestNpcInfo_Encode_EmitsTerminatorBeforeMaskPayloads(t *testing.T) {
	const nid = int32(7)
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, nid, 100, nil)

	ni := NewNpcInfo()
	// Introducing an npc always writes a block (mask 0x80 + a face coord),
	// so the terminator branch fires.
	out := ni.Encode(b, 0, 1, 0, 0, false)

	// 8 + 37 + 14 = 59 bits packed into 8 bytes, then the 5-byte block.
	// The bytes are what Engine-TS's rsbuf produces for the same state.
	want := []byte{0x00, 0x00, 0x1c, 0x32, 0x00, 0x0f, 0xff, 0xe0, 0x80, 0x19, 0x01, 0x19, 0x01}
	if !bytes.Equal(out, want) {
		t.Fatalf("EmitsTerminator: got % x, want % x", out, want)
	}

	// Extract bits 45-58 (14 bits) MSB-first; must equal 16383.
	got := readBitsRange(out, 45, 14)
	if got != 16383 {
		t.Errorf("EmitsTerminator: bits 45-58 = %d (0x%x), want 16383 (0x3FFF); bytes: % x",
			got, got, out)
	}
}

// TestNpcInfo_NewNpcs_Add14BitNid_Wire274 pins the NPC add-leaf wire layout
// at rev-274 (rsbuf crate 66911610 / TS rsbuf info.ts @dee467c8): the add-leaf
// gains a 1-bit jump flag between the dz 5-bit write and the extend bit
// (36→37 add-leaf bits). It also preserves the 254 widening (crate 304955d5):
// NPC ids occupy 14 bits and the terminator is 14 bits of 16383. nid=9000 is
// unrepresentable in the 244-era 13-bit field (max 8191).
//
// Setup: 1 player at default coord, NPC nid=9000 ntype=100 at the same
// coord. Introducing it writes a 5-byte block (forces the terminator
// branch).
//
// Bit layout after Encode (jump=false here):
//
//	bits  0-7:   PBit(8,0)        — count = 0 (nothing tracked)
//	bits  8-21:  PBit(14,9000)    — nid (needs all 14 bits: 9000 > 8191)
//	bits 22-32:  PBit(11,100)     — ntype
//	bits 33-37:  PBit(5,0)        — dx
//	bits 38-42:  PBit(5,0)        — dz
//	bit  43:     PBit(1,jump)     — jump (rev-274 NEW)
//	bit  44:     PBit(1,1)        — extend
//	bits 45-58:  PBit(14,16383)   — terminator
//	AccessBytes pads to bit 64; bytes 8-12 = mask 0x80 + face coord
//
// The jump bit shifts the extend bit 43→44 and the terminator 44-57→45-58
// vs the 254 layout (hard rule #2: the 254 pin is UPDATED, not kept).
func TestNpcInfo_NewNpcs_Add14BitNid_Wire274(t *testing.T) {
	const nid = int32(9000)

	for _, tc := range []struct {
		name     string
		jump     bool
		wantJump int
	}{
		{"jump=false", false, 0},
		{"jump=true", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := New()
			setupLocalPlayer(b, 1, nil)
			setupNpc(b, nid, 100, func(n *Npc) { n.Jump = tc.jump })

			ni := NewNpcInfo()
			out := ni.Encode(b, 0, 1, 0, 0, false)

			if !b.PlayerForTest(1).Build.Npcs.Contains(nid) {
				t.Fatalf("Add14BitNid: nid %d should be in tracking set after Encode; bytes: % x", nid, out)
			}
			if len(out) != 13 {
				t.Fatalf("Add14BitNid: got %d bytes, want 13; bytes: % x", len(out), out)
			}
			if out[0] != 0x00 {
				t.Errorf("Add14BitNid: byte[0] = 0x%02x, want 0x00 (count=0)", out[0])
			}
			if got := readBitsRange(out, 8, 14); got != 9000 {
				t.Errorf("Add14BitNid: bits 8-21 (nid) = %d, want 9000; bytes: % x", got, out)
			}
			if got := readBitsRange(out, 22, 11); got != 100 {
				t.Errorf("Add14BitNid: bits 22-32 (ntype) = %d, want 100; bytes: % x", got, out)
			}
			if got := readBitsRange(out, 33, 5); got != 0 {
				t.Errorf("Add14BitNid: bits 33-37 (dx) = %d, want 0", got)
			}
			if got := readBitsRange(out, 38, 5); got != 0 {
				t.Errorf("Add14BitNid: bits 38-42 (dz) = %d, want 0", got)
			}
			if got := readBitsRange(out, 43, 1); got != tc.wantJump {
				t.Errorf("Add14BitNid: bit 43 (jump) = %d, want %d", got, tc.wantJump)
			}
			if got := readBitsRange(out, 44, 1); got != 1 {
				t.Errorf("Add14BitNid: bit 44 (extend) = %d, want 1", got)
			}
			if got := readBitsRange(out, 45, 14); got != 16383 {
				t.Errorf("Add14BitNid: bits 45-58 (terminator) = %d (0x%x), want 16383 (0x3FFF); bytes: % x",
					got, got, out)
			}
			// The block: mask 0x80, then the npc's own tile as its face
			// coord (fine 6401 = 0x1901 on both axes).
			if want := []byte{0x80, 0x19, 0x01, 0x19, 0x01}; !bytes.Equal(out[8:], want) {
				t.Errorf("Add14BitNid: block = % x, want % x", out[8:], want)
			}
		})
	}
}

// TestNpcInfo_Encode_NoOrphanByteOnPersistentFaceEntity pins the NAI-116
// wire-output: a tracked npc that keeps facing an entity but has no masks
// this tick takes the Idle branch and produces a 2-byte NpcInfo payload
// [0x01, 0x00]: PBit(8,1) [count=1] + PBit(1,0) [Idle leaf] = 9 bits. No
// Extend bit, no terminator (updates stays empty), no orphan 0x00
// mask-header byte. Engine-TS's rsbuf gives the same two bytes.
//
// Pre-NAI-116, the same setup produced 4 bytes [0x01, 0x9F, 0xFF, 0x00]:
// count + Extend leaf "1 00" + 13-bit terminator 8191 + orphan mask byte
// — the exact bytes the Java client crashed decoding (T2 - 1,184,162 -
// 4,3072,3090 - 1,-97,-1,0).
func TestNpcInfo_Encode_NoOrphanByteOnPersistentFaceEntity(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)
	setupNpc(b, 7, 100, func(n *Npc) { n.FaceEntity = 12345 }) // masks stay 0
	// Pre-track nid=7 so writeNpcs handles it (skip writeNewNpcs path).
	b.players[1].Build.Npcs.Insert(7)

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)
	want := []byte{0x01, 0x00}
	if !bytes.Equal(out, want) {
		t.Errorf("Encode: got % x, want % x (NAI-116: orphan 0x00 mask byte must not leak)", out, want)
	}
}

// TestNpcInfo_TrackedNpcs_RespectByteBudget pins rsbuf-npc-1: the
// per-tracked-NPC extend decision in writeNpcs must be gated on the byte
// budget, exactly as Rust write_npcs gates each extend on
// `len>0 && self.fits(...)` and falls to idle() once the budget is
// exhausted (info.rs:483-491). Without the gate, writeNpcs sets extend=1
// for every tracked NPC whose high-def block is non-empty and the
// NpcInfo packet overflows the 4997-byte budget the Java client decodes.
// NpcInfo sibling of TestPlayerInfo_TrackedOthers_RespectByteBudget.
//
// Crowd the view with many tracked NPCs each carrying a large high-def
// block (total far exceeding the budget). The encoder must pack high-def
// for as many as fit and idle the rest, keeping the packet within budget.
func TestNpcInfo_TrackedNpcs_RespectByteBudget(t *testing.T) {
	b := New()
	setupLocalPlayer(b, 1, nil)

	// Each tracked NPC says 248 characters: a 250-byte block (mask, text,
	// newline). With 40 of them an ungated encoder would emit ~10000 bytes.
	const npcs = 40
	const blockBytes = 250
	say := strings.Repeat("x", blockBytes-2)
	for nid := int32(1); nid <= npcs; nid++ {
		setupNpc(b, nid, 100, func(n *Npc) { // RunDir=-1, WalkDir=-1 → extend-only arm
			n.Masks = NpcMaskSay
			n.Say = &say
		})
		b.players[1].Build.Npcs.Insert(nid)
	}

	ni := NewNpcInfo()
	out := ni.Encode(b, 0, 1, 0, 0, false)

	if len(out) > maxInfoBytes {
		t.Errorf("NpcInfo packet overflowed budget: got %d bytes, want <= %d", len(out), maxInfoBytes)
	}
	// Sanity: the gate must pack as many high-def blocks as fit, not bail out
	// early and emit almost nothing.
	if len(out) <= blockBytes {
		t.Errorf("encoder packed too little: got %d bytes, want it to fill near the budget", len(out))
	}
}
