package world

import "strings"

// BroadcastMes sends a MESSAGE_GAME packet to every logged-in player, mirroring
// TS World.broadcastMes (World.ts:1803-1811):
//
//	for (const player of this.playerLoop.all()) {
//	    if (message.includes('\n')) {
//	        message.split('\n').forEach(wrap => player.wrappedMessageGame(wrap));
//	    } else {
//	        player.wrappedMessageGame(message);
//	    }
//	}
//
// world-ops-1: goscape previously called MessageGame(msg) directly — no
// '\n' split, no font-wrap. Long banner messages or any multi-line broadcast
// arrived as a single oversized chat line that the client would clip or
// render off-screen.
//
// Holds Server.playersMu.RLock for the duration of the fan-out — callers
// must NOT hold playersMu.
func (s *Server) BroadcastMes(msg string) {
	s.playersMu.RLock()
	defer s.playersMu.RUnlock()
	for _, p := range s.players {
		if p == nil {
			continue
		}
		for segment := range strings.SplitSeq(msg, "\n") {
			p.wrappedMessageGame(segment)
		}
	}
}
