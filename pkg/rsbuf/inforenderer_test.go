package rsbuf

import (
	"bytes"
	"testing"
)

// computeTestPlayer feeds one tick of state for pid with the given masks
// and payload inputs; everything else is at its "nothing this tick" value.
func computeTestPlayer(b *Buf, pid int32, x int, masks uint32, appearance []byte, lastAppearance int32, say *string, message []byte) {
	b.ComputePlayer(pid,
		x, 0, 3200, 3200, 3200, false, false, -1, -1, VisibilityDefault, 0, true, masks,
		appearance, lastAppearance, -1, -1, -1, -1, -1,
		-1, -1, -1, -1, -1, -1, -1, -1,
		say, message, 3, 1, 2, -1, -1, -1,
		-1, -1, -1, -1, -1, -1, -1,
	)
}

// A player's appearance payload and its introduction allowance outlive the
// tick; its update block size and other payloads do not (TS
// PlayerRenderer.removeTemporary, renderer.ts:128-133). Removing the player
// clears the rest (removePermanent, renderer.ts:135-139), so the next player
// in the slot does not inherit them.
func TestPlayerRenderer_WhatOutlivesATick(t *testing.T) {
	b := New()
	b.AddPlayer(5)
	app := []byte{1, 2, 3, 4}
	computeTestPlayer(b, 5, 3200, MaskAppearance|MaskSay, app, 9, new("hi"), nil)

	r := b.playerRenderer
	// highs: appearance 1+4, say 2+1, header 1. lows: header 1, appearance 5, 2+4.
	if r.highs[5] != 9 || r.lows[5] != 12 {
		t.Fatalf("after compute: highs=%d lows=%d, want 9 and 12", r.highs[5], r.lows[5])
	}
	if !r.has(5, MaskAppearance) || !r.has(5, MaskSay) {
		t.Fatal("after compute: appearance and say should be cached")
	}

	b.Cleanup()
	if r.highs[5] != 0 || r.has(5, MaskSay) {
		t.Errorf("after Cleanup: highs=%d say cached=%v, want 0 and false", r.highs[5], r.has(5, MaskSay))
	}
	if r.lows[5] != 12 || !r.has(5, MaskAppearance) {
		t.Errorf("after Cleanup: lows=%d appearance cached=%v, want 12 and true", r.lows[5], r.has(5, MaskAppearance))
	}

	b.RemovePlayer(5)
	if r.lows[5] != 0 || r.has(5, MaskAppearance) {
		t.Errorf("after RemovePlayer: lows=%d appearance cached=%v, want 0 and false", r.lows[5], r.has(5, MaskAppearance))
	}
}

// An npc's introduction allowance appears the first time its own masks
// carry a facing, outlives the tick, and goes when the npc is removed (TS
// NpcRenderer, renderer.ts:199-202, 233-243).
func TestNpcRenderer_WhatOutlivesATick(t *testing.T) {
	b := New()
	b.AddNpc(9, 40)
	compute := func(masks uint32) {
		b.ComputeNpc(9, 40, 3200, 0, 3200, false, false, -1, -1, true, masks,
			77, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, nil, -1, -1, -1)
	}
	r := b.npcRenderer

	compute(0)
	if r.highs[9] != 0 || r.lows[9] != 0 {
		t.Fatalf("no masks: highs=%d lows=%d, want 0 and 0", r.highs[9], r.lows[9])
	}
	b.Cleanup()

	compute(NpcMaskFaceEntity)
	if r.highs[9] != 3 || r.lows[9] != 7 {
		t.Fatalf("face entity: highs=%d lows=%d, want 3 and 7", r.highs[9], r.lows[9])
	}
	b.Cleanup()
	if r.highs[9] != 0 || r.lows[9] != 7 || r.has(9, NpcMaskFaceEntity) {
		t.Errorf("after Cleanup: highs=%d lows=%d cached=%v, want 0, 7 and false", r.highs[9], r.lows[9], r.has(9, NpcMaskFaceEntity))
	}

	b.RemoveNpc(9)
	if r.lows[9] != 0 {
		t.Errorf("after RemoveNpc: lows=%d, want 0", r.lows[9])
	}
}

// A Go caller with empty text or an empty chat message passes nil. With the
// mask set that still means a payload: TS, given ” or an empty array,
// writes the newline alone and a zero-length message (the empty-say case of
// TestTSParityCases has TS's bytes for the first).
func TestComputePlayer_NilPayloadWithMaskIsEmpty(t *testing.T) {
	b := New()
	b.AddPlayer(1)
	b.AddPlayer(2)
	computeTestPlayer(b, 1, 3200, 0, nil, -1, nil, nil)
	computeTestPlayer(b, 2, 3201, 0, nil, -1, nil, nil)
	b.PlayerInfo.Encode(b, 0, 1, 0, 0, false) // player 1 now tracks player 2
	b.Cleanup()

	computeTestPlayer(b, 1, 3200, 0, nil, -1, nil, nil)
	computeTestPlayer(b, 2, 3201, MaskSay|MaskChat, nil, -1, nil, nil)
	out := b.PlayerInfo.Encode(b, 0, 1, 0, 0, false)

	// 0 | 00000001 | 1 00 | 11111111111 → 00 cf fe; mask 0x48; say "\n";
	// chat colour 3, effect 1, ignored 2, length 0.
	want := []byte{0x00, 0xcf, 0xfe, 0x48, 10, 3, 1, 2, 0}
	if !bytes.Equal(out, want) {
		t.Errorf("got % x, want % x", out, want)
	}
}

// TestMaskDamage2BitValue pins MaskDamage2 == 0x400 (rsbuf 244 prot.rs DAMAGE2=0x400).
func TestMaskDamage2BitValue(t *testing.T) {
	if MaskDamage2 != 0x400 {
		t.Errorf("MaskDamage2: got 0x%x, want 0x400", MaskDamage2)
	}
}

// TestNpcMaskDamage2BitValue pins NpcMaskDamage2 == 0x1 (rsbuf 244 prot.rs DAMAGE2=0x1).
func TestNpcMaskDamage2BitValue(t *testing.T) {
	if NpcMaskDamage2 != 0x1 {
		t.Errorf("NpcMaskDamage2: got 0x%x, want 0x1", NpcMaskDamage2)
	}
}
