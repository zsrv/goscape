package world

import "github.com/zsrv/goscape/pkg/script"

// Hash64 implements script.ActivePlayer: TS Player.hash64, the base-37
// encoding of the username (PlayerLoading.ts:32 @e1dea19f) — goscape's
// username37. It identifies the account, not the session: unlike UID it
// does not contain the slot.
func (p *Player) Hash64() int { return int(p.username37) }

// LookupPlayerByHash64 is TS World.getPlayerByHash64 (World.ts:1692-1700 @e1dea19f):
// the in-world player with that hash64, or nil. Used by FINDHERO and
// NPC_FINDHERO to turn a hero-point ledger entry back into a player.
func (s *Server) LookupPlayerByHash64(hash64 int) script.ActivePlayer {
	s.playersMu.RLock()
	defer s.playersMu.RUnlock()
	for p := range s.playerLoop.all() {
		if int(p.username37) == hash64 {
			return p
		}
	}
	return nil
}

// LookupPlayerByHash64 implements script.WorldVars.
func (w worldVarsView) LookupPlayerByHash64(hash64 int) script.ActivePlayer {
	if w.s == nil {
		return nil
	}
	return w.s.LookupPlayerByHash64(hash64)
}
