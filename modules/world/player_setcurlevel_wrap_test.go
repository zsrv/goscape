package world

import (
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// TestSetCurLevelWrapsLikeUint8Array pins SetCurLevel as an assignment to an
// element of TS Player.levels, a Uint8Array (Player.ts:295 @9aadcec4): the
// value is taken modulo 256. The table is what a Uint8Array answers under
// bun, the pin's runtime.
//
// STAT_ADD is the one command that can assign a negative level —
// `player.levels[stat] = Math.min(added, 255)` clamps the top only
// (PlayerOps.ts:495-513) — and RUN at the pin, stat_add(hitpoints, -5, 0) on
// a player at level 0 with base 1 leaves a level that is >= the base: the
// handler goes on to clear the hero points
// (pkg/script/testdata/ts244_playerops_vectors.txt, STAT_ADD with stats=1:0
// and 3,-5,0). SetCurLevel used to clamp at 0.
func TestSetCurLevelWrapsLikeUint8Array(t *testing.T) {
	p, _ := newTestPlayer(t)
	for _, tc := range []struct{ in, want int }{
		{50, 50}, {0, 0}, {255, 255}, {-5, 251}, {-1, 255}, {-256, 0},
	} {
		p.SetCurLevel(3, tc.in)
		if got := p.Stat(3); got != tc.want {
			t.Errorf("SetCurLevel(3, %d): level %d, want %d", tc.in, got, tc.want)
		}
	}
	p.SetCurLevel(99, 7) // out of range: dropped
}

// TestSetNpcStatWrapsLikeUint16Array is the npc counterpart: TS Npc.levels is
// a Uint16Array (Npc.ts:50 @9aadcec4), and NPC_STATHEAL / NPC_STATADD clamp
// the top of what they assign only (NpcOps.ts:251, :452), so
// npc_statheal(hitpoints, -100, 0) on an npc at level 50 stores 65486. No
// script command of this pin reads the level back inside the same call, so
// the vectors show only the assignment (ts244_npcops_vectors.txt,
// NPC_STATHEAL with stats=60:50 and 3,-100,0: `levels[3]=-50`); the table is
// what a Uint16Array answers under bun. SetNpcStat used to keep the negative
// number.
func TestSetNpcStatWrapsLikeUint16Array(t *testing.T) {
	n := NewNpc(1, 7, 3222, 3222, 0, &objtype.NpcType{ConfigType: objtype.ConfigType{ID: 7}})
	for _, tc := range []struct{ in, want int }{
		{50, 50}, {0, 0}, {65535, 65535}, {-50, 65486}, {-1, 65535},
	} {
		n.SetNpcStat(3, tc.in)
		if got := n.NpcStat(3); got != tc.want {
			t.Errorf("SetNpcStat(3, %d): level %d, want %d", tc.in, got, tc.want)
		}
	}
}
