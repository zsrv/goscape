package rsbuf

import "testing"

// parityEncode produces one observer's PLAYER_INFO and NPC_INFO payloads.
func parityEncode(b *Buf, pos int, pid int32, dx, dz int, rebuild bool) (pi, ni []byte) {
	r := NewRenderer()
	pi = b.PlayerInfo.Encode(b, pid, dx, dz, rebuild, r)
	ni = b.NpcInfo.Encode(b, pid, dx, dz, rebuild, r)
	return pi, ni
}

// parityCompare checks what this stage of the port is expected to match:
// the build-area state (who each observer tracks, in what order, at what
// view distance) and the npc observer counts.
func parityCompare(t *testing.T, tick int, got, want parityTick) {
	t.Helper()
	if got.Probe != want.Probe {
		t.Errorf("tick %d: build-area state differs from TS", tick)
	}
}
