package world

import (
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/eventspb"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/telemetry"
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
	if s == nil || s.rsbuf == nil || s.renderer == nil {
		return
	}
	dx, dz, rebuild := p.infoDelta()
	payload := s.rsbuf.PlayerInfo.Encode(s.rsbuf, infoOutPos, int32(p.slot), dx, dz, rebuild)
	p.writeOut(gameserver.OpPlayerInfo, payload)

	telemetry.Get().EmitWorld(&eventspb.WorldEnvelope{
		SchemaVersion: 1,
		EventId:       uuid.New().String(),
		Ts:            timestamppb.Now(),
		WorldId:       int32(s.cfg.NodeID),
		AccountId:     p.accountID,
		Revision:      revision.Expected,
		Profile:       s.cfg.NodeProfile,
		Payload: &eventspb.WorldEnvelope_TilePosition{
			TilePosition: &eventspb.TilePositionEvent{
				X:     int32(p.x),
				Y:     int32(p.z),
				Plane: int32(p.level),
			},
		},
	})
}

// infoOutPos stands in for the first argument TS gives rsbuf.playerInfo and
// rsbuf.npcInfo, `this.client.out.pos` (NetworkPlayer.ts:287,291
// @1d25566c): the size, framing included, of the packet last written to
// this client. rsbuf starts the 4997-byte budget of the info packet that
// many bytes down (rsbuf/info.ts:37,290).
//
// goscape does not keep that number: writeOut computes each packet's framed
// size for the bandwidth counter and drops it. Until it is recorded on the
// client the encoders are given 0, so an info packet near its budget can
// carry up to one packet's worth more than TS would let it.
const infoOutPos = 0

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
