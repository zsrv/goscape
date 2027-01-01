package world

import (
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/goscape/goscape-services/pkg/eventspb"
	"github.com/goscape/goscape-services/pkg/telemetry"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
)

// markLoggingOut is `player.loggingOut = true`, plus why. The first reason
// stays: a player who was kicked, and whom a shutdown finds still waiting to
// be removed, was kicked.
//
// It is not the connection's close reason (client.closeReason), which the
// packet capture reports. That one is recorded when somebody ASKS for the
// player to go, and a request can be refused: a player who presses logout in
// combat is told to wait and may play on for hours, and the connection that
// drops at the end of that still reads "logout". loggingOut is only set once
// the player really is leaving, and nothing ever clears it.
func (p *Player) markLoggingOut(reason eventspb.LogoutEvent_Reason) {
	if !p.loggingOut {
		p.logoutReason = reason
	}
	p.loggingOut = true
}

// requestedLogoutReason says why a player whose logout request processLogouts
// has just granted is leaving.
func (s *Server) requestedLogoutReason(p *Player) eventspb.LogoutEvent_Reason {
	switch {
	case p.client != nil && closeReasonCode(p.client.closeReason.Load()) == closeReasonCodeCrash:
		// recoverPlayer asks for a logout like any other, after closing the
		// connection itself.
		return eventspb.LogoutEvent_REASON_SERVER_ERROR
	case p.requestLogout:
		return eventspb.LogoutEvent_REASON_USER_INITIATED
	case s.currentTick-p.lastConnected >= timeoutNoConnection:
		return eventspb.LogoutEvent_REASON_CONNECTION_LOST
	default:
		return eventspb.LogoutEvent_REASON_IDLE_TIMEOUT
	}
}

// emitLogout publishes a player's departure through the telemetry seam (a
// no-op unless the telemetry module has installed an emitter). Called once
// per stay, from removePlayerOnTick.
//
// The world emits it, although the login event is the login service's: only
// the world knows why the player left and how long they were in it. A player
// who came in without the login service (a standalone world) has no account
// and no login event, so they get no logout event either.
//
// goscape extension: TS writes a "Logged out" session log and nothing else.
func (s *Server) emitLogout(p *Player) {
	if p.accountID == 0 || !telemetry.Enabled() {
		return
	}
	var stay time.Duration
	if !p.enteredAt.IsZero() {
		stay = time.Since(p.enteredAt)
	}
	telemetry.Get().EmitAuth(&eventspb.AuthEnvelope{
		SchemaVersion:   1,
		EventId:         uuid.New().String(),
		Ts:              timestamppb.Now(),
		AccountId:       p.accountID,
		PortalAccountId: p.portalAccountID,
		WorldId:         int32(s.cfg.NodeID),
		Revision:        revision.Expected,
		Profile:         s.cfg.NodeProfile,
		Payload: &eventspb.AuthEnvelope_Logout{
			Logout: &eventspb.LogoutEvent{
				Reason:         p.logoutReason,
				SessionSeconds: uint32(stay / time.Second),
				SessionUuid:    p.session,
			},
		},
	})
}
