package world

import (
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/goscape/goscape-services/pkg/eventspb"
	"github.com/goscape/goscape-services/pkg/telemetry"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
)

// positionEvery is how many ticks go by, at most, between two events that say
// where a player is: a minute.
const positionEvery = 100

// positionReport is a place that an event has told, and when.
type positionReport struct {
	sent        bool
	x, z, level int
	tick        int
}

// emitPosition publishes where a player is, when they have moved and once a
// minute besides. Most players stand still most of the time, and the minute's
// event says that they are still there.
//
// goscape extension: nothing a player or a script can observe depends on it.
func (s *Server) emitPosition(p *Player) {
	if !telemetry.Enabled() {
		return
	}
	last := p.positionReport
	if last.sent && last.x == p.x && last.z == p.z && last.level == p.level && s.currentTick-last.tick < positionEvery {
		return
	}
	p.positionReport = positionReport{sent: true, x: p.x, z: p.z, level: p.level, tick: s.currentTick}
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
