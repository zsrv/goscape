package world

import (
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
)

// updatePlayers runs during processClientsOut. Calls
// s.rsbuf.PlayerInfo.Encode for the local player's PlayerInfo
// payload, writes the result as an OpPlayerInfo packet.
//
// TS NetworkPlayer.updatePlayers (NetworkPlayer.ts:286-288 @1d25566c) hands
// rsbuf how far the player moved since the last tick and whether it changed
// level; rsbuf restarts the tracked-player set on a jump past the view
// distance or a level change.
func (p *Player) updatePlayers() {
	s := p.client.server
	if s == nil || s.rsbuf == nil {
		return
	}
	dx, dz, rebuild := p.infoDelta()
	payload := s.rsbuf.PlayerInfo.Encode(s.rsbuf, p.client.outPos, int32(p.slot), dx, dz, rebuild)
	p.writeOut(gameserver.OpPlayerInfo, payload)

	s.emitPosition(p)
}

// infoDelta is the movement summary TS passes to rsbuf.playerInfo and
// rsbuf.npcInfo (NetworkPlayer.ts:287,291 @1d25566c):
//
//	Math.abs(this.lastTickX - this.x), Math.abs(this.lastTickZ - this.z),
//	this.lastLevel !== this.level
func (p *Player) infoDelta() (dx, dz int, rebuild bool) {
	dx = p.lastTickX - p.x
	if dx < 0 {
		dx = -dx
	}
	dz = p.lastTickZ - p.z
	if dz < 0 {
		dz = -dz
	}
	return dx, dz, p.lastLevel != p.level
}
