package world

import (
	"cmp"
	"strings"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/script"
	"github.com/zsrv/goscape/pkg/telemetry"
)

// emitScriptError publishes the record of a script the engine could not
// finish, through the telemetry seam (a no-op unless the telemetry module has
// installed an emitter).
//
// The event is about the script's owner as logScriptError is handed it: the
// entity the script was STARTED for (TS `state.self`), which reportScriptError
// has already worked out.
// A player gives the account, the login session a recording is stored under,
// and the tile; an npc gives its id, type and tile; a script of nobody gives
// neither.
//
// The report is the reference's console output for the error, line for line:
// the headline about the owner when there is one, the error, the file, an
// empty line and the stack of scripts.
//
// goscape extension: TS prints the error and tells the player, and keeps no
// record of it. Nothing a player or a script can observe depends on this.
func (s *Server) emitScriptError(state *script.ScriptState, err error, headline string, player script.ActivePlayer, npc script.ActiveNpc) {
	var lines []string
	if headline != "" {
		lines = append(lines, headline)
	}
	lines = append(lines, "script error: "+err.Error(), "file: "+state.Script.FileName, "")
	lines = append(lines, script.Backtrace(state)...)

	ev := &eventspb.ScriptErrorEvent{
		Subject:    eventspb.ScriptErrorEvent_SUBJECT_WORLD,
		Script:     state.Script.Name,
		File:       state.Script.FileName,
		RootScript: scriptRoot(state).Name,
		Error:      err.Error(),
		Report:     strings.Join(lines, "\n"),
		Tick:       int64(s.currentTick),
	}
	var accountID int64
	switch {
	case player != nil:
		ev.Subject = eventspb.ScriptErrorEvent_SUBJECT_PLAYER
		if p, ok := player.(*Player); ok {
			accountID = p.accountID
			ev.SessionUuid = cmp.Or(p.session, "headless")
			ev.Coord = int32(coordgrid.PackCoord(p.level, p.x, p.z))
		}
	case npc != nil:
		ev.Subject = eventspb.ScriptErrorEvent_SUBJECT_NPC
		if n, ok := npc.(*Npc); ok {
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
