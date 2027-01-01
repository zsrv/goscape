package world

import (
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/goscape/goscape-services/pkg/eventspb"
	"github.com/goscape/goscape-services/pkg/loginpb"
	"github.com/goscape/goscape-services/pkg/telemetry"
	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// xpCause is where a change of a player's experience came from.
type xpCause struct {
	// script is the script the run began with, or the server's own command
	// (::setstat).
	script string
	// byCommand says that staff made the change with a command, a script's or
	// the server's.
	byCommand bool
	// rate is the multiplier the award was given with.
	rate int
}

// xpByCommand is the cause of a change made by one of the server's own staff
// commands. None of them applies the world's multiplier.
func xpByCommand(name string) xpCause {
	return xpCause{script: "::" + name, byCommand: true, rate: 1}
}

// AwardXP implements script.ActivePlayer for the STAT_ADVANCE opcode: AddXP at
// the world's xp rate, plus the record of what it changed.
func (p *Player) AwardXP(id int, xp int, by *script.ScriptState) {
	p.recordXP(id, xpCause{
		script:    by.FirstScript().Name,
		byCommand: by.Trigger == script.TriggerDebugProc,
		rate:      p.xpRate(),
	}, func() { p.AddXP(id, xp, true) })
}

// recordXP runs change, which may alter the player's experience in stat, and
// publishes what came of it through the telemetry seam (a no-op unless the
// telemetry module has installed an emitter): an ExperienceEvent if the total
// is not what it was, and a LevelUpEvent if the level is higher. A level that
// was reached by playing is also reported for the public event feed
// (feedReports), which is something else: that one is for everybody. What was
// gained by playing is reported for the experience history (experienceReports),
// which is for whom the player lets see it.
//
// It compares before and after instead of reporting from inside AddXP and
// SetStat: those are the reference's, and a staff command also writes the same
// arrays by hand. So a new way to change a player's experience has to be
// wrapped in this as well.
//
// A player who came in without the login service has no account: there is
// nobody the events could be about, and none is sent (as in emitLogout).
//
// goscape extension: TS writes the "Levelled up" session log and keeps no
// record of experience. Nothing a player or a script can observe depends on
// this.
func (p *Player) recordXP(stat int, cause xpCause, change func()) {
	if !statBounds(stat) || p.accountID == 0 || p.client == nil || p.client.server == nil {
		change()
		return
	}
	s := p.client.server
	xpBefore, levelBefore := p.stats[stat], p.baseLevels[stat]
	change()
	xpAfter, levelAfter := p.stats[stat], p.baseLevels[stat]
	coord := int32(coordgrid.PackCoord(p.level, p.x, p.z))

	if xpAfter != xpBefore && telemetry.Enabled() {
		telemetry.Get().EmitWorld(&eventspb.WorldEnvelope{
			SchemaVersion: 1,
			EventId:       uuid.New().String(),
			Ts:            timestamppb.Now(),
			WorldId:       int32(s.cfg.NodeID),
			AccountId:     p.accountID,
			Revision:      revision.Expected,
			Profile:       s.cfg.NodeProfile,
			Payload: &eventspb.WorldEnvelope_Experience{
				Experience: &eventspb.ExperienceEvent{
					Skill:     objtype.PlayerStatNames[stat],
					Gained:    int64(xpAfter) - int64(xpBefore),
					Total:     xpAfter,
					Level:     int32(levelAfter),
					Rate:      int32(cause.rate),
					Script:    cause.script,
					ByCommand: cause.byCommand,
					Coord:     coord,
				},
			},
		})
	}
	if xpAfter > xpBefore && !cause.byCommand {
		s.experienceReports.add(p.accountID, objtype.PlayerStatNames[stat], int64(xpAfter)-int64(xpBefore), int64(xpAfter), int(levelAfter), time.Now())
	}
	if levelAfter > levelBefore && telemetry.Enabled() {
		telemetry.Get().EmitWorld(&eventspb.WorldEnvelope{
			SchemaVersion: 1,
			EventId:       uuid.New().String(),
			Ts:            timestamppb.Now(),
			WorldId:       int32(s.cfg.NodeID),
			AccountId:     p.accountID,
			Revision:      revision.Expected,
			Profile:       s.cfg.NodeProfile,
			Payload: &eventspb.WorldEnvelope_LevelUp{
				LevelUp: &eventspb.LevelUpEvent{
					Skill:       objtype.PlayerStatNames[stat],
					FromLevel:   int32(levelBefore),
					ToLevel:     int32(levelAfter),
					TotalLevel:  p.totalLevel(),
					CombatLevel: int32(p.combatLevel),
					PlayedTicks: int64(p.playtime),
					ByCommand:   cause.byCommand,
					Coord:       coord,
				},
			},
		})
	}
	if levelAfter > levelBefore {
		// What staff do with a command is no achievement, and nobody's to
		// hear about.
		if !cause.byCommand {
			s.feedReports.add(&loginpb.FeedEvent{
				EventId:   uuid.New().String(),
				AccountId: p.accountID,
				At:        timestamppb.Now(),
				Kind: &loginpb.FeedEvent_LevelUp{LevelUp: &loginpb.FeedLevelUp{
					Skill:      objtype.PlayerStatNames[stat],
					FromLevel:  int32(levelBefore),
					ToLevel:    int32(levelAfter),
					TotalLevel: p.totalLevel(),
				}},
			})
		}
	}
}

// totalLevel is the sum of the player's levels in all skills, without boosts
// or drains.
func (p *Player) totalLevel() int32 {
	var total int32
	for stat, enabled := range objtype.PlayerStatEnabled {
		if enabled {
			total += int32(p.baseLevels[stat])
		}
	}
	return total
}
