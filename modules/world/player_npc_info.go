package world

import (
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
)

// updateNpcs runs during processClientsOut. Calls
// s.rsbuf.NpcInfo.Encode for the local player's NpcInfo
// payload, writes the result as an OpNpcInfo packet.
func (p *Player) updateNpcs() {
	s := p.client.server
	if s == nil || s.rsbuf == nil || s.renderer == nil {
		return
	}
	// TS NetworkPlayer.updateNpcs (NetworkPlayer.ts:290-292 @1d25566c).
	dx, dz, rebuild := p.infoDelta()
	payload := s.rsbuf.NpcInfo.Encode(s.rsbuf, p.client.outPos, int32(p.slot), dx, dz, rebuild)
	p.writeOut(gameserver.OpNpcInfo, payload)
}
