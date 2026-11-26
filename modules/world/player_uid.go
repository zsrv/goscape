package world

// composeUID derives a Player.uid from username37 + slot.
//
// Mirrors TS Engine-TS World.ts:922 @2e3bcf43:
//
//	player.uid = ((Number(player.username37 & 0x1fffffn) << 11) | player.slot) >>> 0;
//
// The lower 21 bits of username37 are shifted up 11 bits; the 11-bit
// slot occupies the low bits. Stable per (account, slot) for the
// session. Goscape masks slot to 11 bits defensively (TS slot is ≤2046
// by construction); username37 is masked to 21 bits matching TS.
//
// The uid is a session identity: TS reads it for the UID script opcode,
// p_finduid / World.getPlayerByUid, and inv listeners (INV_TRANSMIT). It is
// NOT who a private ground obj or a hero-point entry belongs to — those are
// keyed by hash64 (Player.Hash64), which survives a relog into another slot.
//
// Single source of truth for the formula. Production callers:
// Server.addPlayer. Test callers: newInvListenerTestPlayer (and any
// future test fixture that needs a deterministic per-player uid).
func composeUID(username37 uint64, slot int) int {
	return int(((username37 & 0x1FFFFF) << 11) | uint64(slot&0x7FF))
}
