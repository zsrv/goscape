package world

import "testing"

// TestSetCurLevelWrapsLikeUint8Array pins SetCurLevel as an assignment to an
// element of TS Player.levels, a Uint8Array (Player.ts:295 @3c16994c): the
// value is taken modulo 256.
//
// STAT_ADD is the one command that can assign a negative level —
// `player.levels[stat] = Math.min(added, 255)` clamps the top only
// (PlayerOps.ts STAT_ADD) — and RUN under node at the pin,
// stat_add(hitpoints, -5, 0) on a player at level 0 with base 1 leaves a
// level that is >= the base: the handler goes on to clear the hero points
// (pkg/script/testdata/ts245_playerops_vectors.txt, STAT_ADD with
// stats=1:0 and 3,-5,0). SetCurLevel used to clamp at 0.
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
