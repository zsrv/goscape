package world

import (
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/goscape/goscape-services/pkg/eventspb"
	"github.com/goscape/goscape-services/pkg/telemetry"
	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/script"
)

// emitScriptError publishes the record of a script the engine could not
// finish, through the telemetry seam (a no-op unless the telemetry module has
// installed an emitter). report is what logScriptExecuteError logs: the
// reference's console output for the error, line for line.
//
// The event is about the entity the script was STARTED for, the same rule
// scriptErrorReport and reportScriptError follow (TS `state.self`): a player
// gives the account, the login session a recording is stored under, and the
// tile; an npc gives its id, type and tile; a script of nobody gives neither.
//
// goscape extension: TS prints the error and tells the player, and keeps no
// record of it. Nothing a player or a script can observe depends on this.
func (s *Server) emitScriptError(state *script.ScriptState, err error, report string) {
	if !telemetry.Enabled() {
		return
	}
	ev := &eventspb.ScriptErrorEvent{
		Subject:    eventspb.ScriptErrorEvent_SUBJECT_WORLD,
		Script:     state.Script.Name,
		File:       state.Script.FileName,
		RootScript: scriptRoot(state).Name,
		Error:      err.Error(),
		Report:     report,
		Tick:       int64(s.currentTick),
	}
	var accountID int64
	switch {
	case state.OwnerPlayer != nil:
		ev.Subject = eventspb.ScriptErrorEvent_SUBJECT_PLAYER
		if p, ok := state.OwnerPlayer.(*Player); ok {
			accountID = p.accountID
			ev.SessionUuid = p.sessionOrHeadless()
			ev.Coord = int32(coordgrid.PackCoord(p.level, p.x, p.z))
		}
	case state.OwnerNpc != nil:
		ev.Subject = eventspb.ScriptErrorEvent_SUBJECT_NPC
		if n, ok := state.OwnerNpc.(*Npc); ok {
			ev.NpcId = int32(n.nid)
			ev.NpcType = int32(n.typeId)
			ev.Coord = int32(coordgrid.PackCoord(n.level, n.x, n.z))
		}
	}
	telemetry.Get().EmitWorld(&eventspb.WorldEnvelope{
		SchemaVersion: 1,
		EventId:       uuid.New().String(),
		Ts:            timestamppb.Now(),
		WorldId:       int32(s.cfg.NodeID),
		AccountId:     accountID,
		Revision:      revision.Expected,
		Profile:       s.cfg.NodeProfile,
		Payload:       &eventspb.WorldEnvelope_ScriptError{ScriptError: ev},
	})
}
