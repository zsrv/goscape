package world

import (
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/telemetry"
)

// handleEventTracking handles EVENT_TRACKING, one upload of what the client
// recorded since ENABLE_TRACKING. Port of TS EventTrackingHandler.handle
// @6a3536c5; the bool is what TS returns, which decides the packet's rate
// limit. The bytes are opaque to the server, here as in TS.
func handleEventTracking(p *Player, payload []byte) (bool, error) {
	if len(payload) == 0 || len(payload) > inputTrackingMaxReport {
		return false, nil
	}
	if p.input == nil || p.client == nil || p.client.server == nil {
		return false, nil
	}
	s := p.client.server
	if !p.input.IsActive(s.currentTick) {
		return false, nil
	}
	p.input.hasSeenReport = true
	if !p.submitInput {
		return true, nil
	}
	if p.input.recordedBlobsSizeTotal > inputTrackingMaxSession {
		return false, nil
	}
	p.input.Record(payload)

	// goscape-only: note the report on the telemetry stream. The coordinates
	// stay zero, since nothing on the server decodes them; the recording
	// itself goes to the logger bridge.
	telemetry.Get().EmitPlayerInput(&eventspb.PlayerInputEnvelope{
		SchemaVersion: 1,
		EventId:       uuid.New().String(),
		Ts:            timestamppb.Now(),
		WorldId:       int32(s.cfg.NodeID),
		AccountId:     p.accountID,
		Revision:      revision.Expected,
		Profile:       s.cfg.NodeProfile,
		Payload: &eventspb.PlayerInputEnvelope_MouseMove{
			MouseMove: &eventspb.MouseMoveEvent{X: 0, Y: 0},
		},
	})
	return true, nil
}
