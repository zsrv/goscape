package world

import (
	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/zone"
)

// AddLoc routes a loc spawn through the world's zone map. Wires
// collision flags via gamemap.ChangeLocCollision when the loc's
// LocType has BlockWalk=true. Mirrors TS World.addLoc
// (Engine-TS/src/engine/World.ts:1337-1348).
//
// IsActive=true is written by the called Zone.AddLoc (pkg/zone/zone.go),
// matching TS Zone.addLoc (Zone.ts:226). duration > 0 schedules
// a despawn-revert via NonPathing.SetLifeCycle, which Registers the
// loc in s.locObjTracker for per-tick processing.
//
// The footprint passed to ChangeLocCollision here and in ChangeLoc,
// RemoveLoc and RevertLoc is the LocType's — TS `type.length, type.width`
// with the type looked up from the loc's CURRENT id (World.ts:1374-1485
// @3c16994c) — not the Loc entity's own Width/Length, which are fixed at
// construction from the type it was created as. They differ once a loc is
// changed to a type of another size (a 1x1 loc swapped for a 2x2 one, or
// the reverse): goscape then blocked or freed the wrong set of tiles, and
// on the way back removed a footprint it had never added.
func (s *Server) AddLoc(loc *entitypkg.Loc, duration int) {
	if s.gamemap != nil && s.locTypes != nil {
		if lt := s.locTypeOrNil(loc.Type()); lt != nil && lt.BlockWalk {
			s.gamemap.ChangeLocCollision(loc.Shape(), loc.Angle(), lt.BlockRange,
				lt.Length, lt.Width, lt.Active, loc.X, loc.Z, loc.Level, true)
		}
	}
	z := s.zoneMap.Get(loc.Level, loc.X, loc.Z)
	z.AddLoc(loc)
	s.TrackZone(z)
	loc.SetLifeCycle(duration, s.currentTick, s.locObjTracker)
}

// ChangeLoc rewrites the loc's render fields to (typ, shape, angle)
// and reschedules its lifecycle to despawn/revert at currentTick+duration.
// Mirrors TS World.changeLoc (Engine-TS/src/engine/World.ts:1350-1386).
//
// Order matters per TS: (1) early-return if DESPAWN+!IsActive (don't
// return inactive DESPAWN to game world; goscape uses IsActive where
// TS uses isValid — see spec D-N86-2 — defensive gate, TS-equivalent);
// (2) remove old collision; (3) loc.Change(); (4) add new collision;
// (5) zone.ChangeLoc; (6) trackZone; (7) SetLifeCycle (duration if
// changed-or-DESPAWN, else -1 to untrack a no-op static change).
//
// IsActive=true is written by the called Zone.ChangeLoc (pkg/zone/zone.go),
// matching TS Zone.changeLoc (Zone.ts:232).
func (s *Server) ChangeLoc(loc *entitypkg.Loc, typ, shape, angle, duration int) {
	if loc.Lifecycle == entitypkg.LifecycleDespawn && !loc.IsActive {
		return
	}
	if loc.IsActive && s.gamemap != nil && s.locTypes != nil {
		if oldLt := s.locTypeOrNil(loc.Type()); oldLt != nil && oldLt.BlockWalk {
			s.gamemap.ChangeLocCollision(loc.Shape(), loc.Angle(), oldLt.BlockRange,
				oldLt.Length, oldLt.Width, oldLt.Active, loc.X, loc.Z, loc.Level, false)
		}
	}
	loc.Change(typ, shape, angle)
	if s.gamemap != nil && s.locTypes != nil {
		if newLt := s.locTypeOrNil(typ); newLt != nil && newLt.BlockWalk {
			s.gamemap.ChangeLocCollision(loc.Shape(), loc.Angle(), newLt.BlockRange,
				newLt.Length, newLt.Width, newLt.Active, loc.X, loc.Z, loc.Level, true)
		}
	}
	z := s.zoneMap.Get(loc.Level, loc.X, loc.Z)
	z.ChangeLoc(loc)
	s.TrackZone(z)
	if loc.IsChanged() || loc.Lifecycle == entitypkg.LifecycleDespawn {
		loc.SetLifeCycle(duration, s.currentTick, s.locObjTracker)
	} else {
		loc.SetLifeCycle(-1, s.currentTick, nil)
	}
}

// RemoveLoc clears collision (if BlockWalk), routes the zone-side
// removal, and reschedules respawn (RESPAWN) or untracks (DESPAWN).
// Mirrors TS World.removeLoc (Engine-TS/src/engine/World.ts:1402-1425).
//
// IsActive=false is written by the called Zone.RemoveLoc (pkg/zone/zone.go),
// matching TS Zone.removeLoc (Zone.ts:254).
func (s *Server) RemoveLoc(loc *entitypkg.Loc, duration int) {
	if !loc.IsActive {
		return
	}
	if s.gamemap != nil && s.locTypes != nil {
		if lt := s.locTypeOrNil(loc.Type()); lt != nil && lt.BlockWalk {
			s.gamemap.ChangeLocCollision(loc.Shape(), loc.Angle(), lt.BlockRange,
				lt.Length, lt.Width, lt.Active, loc.X, loc.Z, loc.Level, false)
		}
	}
	z := s.zoneMap.Get(loc.Level, loc.X, loc.Z)
	z.RemoveLoc(loc)
	s.TrackZone(z)
	if loc.Lifecycle == entitypkg.LifecycleRespawn {
		loc.SetLifeCycle(duration, s.currentTick, s.locObjTracker)
	} else {
		loc.SetLifeCycle(-1, s.currentTick, nil)
	}
}

// locTypeOrNil returns the LocType for id with bounds checking, or nil
// if id is out of range or the type is unloaded.
func (s *Server) locTypeOrNil(id int) *objtype.LocType {
	if s.locTypes == nil || id < 0 || id >= len(s.locTypes.Configs) {
		return nil
	}
	return s.locTypes.Configs[id]
}

// AnimLoc routes a loc animation.
func (s *Server) AnimLoc(loc *entitypkg.Loc, seq int) {
	z := s.zoneMap.Get(loc.Level, loc.X, loc.Z)
	z.AnimLoc(loc, seq)
	s.TrackZone(z)
}

// MergeLoc routes a multi-tile loc merge.
func (s *Server) MergeLoc(
	loc *entitypkg.Loc,
	playerSlot, startCycle, endCycle int,
	east, south, west, north int,
) {
	z := s.zoneMap.Get(loc.Level, loc.X, loc.Z)
	z.MergeLoc(loc, playerSlot, startCycle, endCycle, east, south, west, north)
	s.TrackZone(z)
}

// AddObj is TS World.addObj(obj, receiver64, duration) (World.ts:1487-1522
// @3c16994c). receiverID == zone.PublicReceiver (TS Obj.NO_RECEIVER) for an
// obj everyone sees; otherwise the hash64 of the one player it is for
// (script.ActivePlayer.Hash64(), the base-37 username). Every TS caller
// passes `player.hash64` — never the uid — so the obj belongs to the
// account: its owner still sees it, can still take it and is still named
// by its reveal after logging out and back in to another slot, and whoever
// takes over the old slot does not. The per-player filters in
// player_zone.go compare it against Player.Hash64() (Zone.ts:137, 190).
//
// A receiver makes the obj private and starts its reveal countdown
// (World.ts:1508-1516); without one the countdown is cleared
// (World.ts:1518-1521). Both are set here, after the zone has the obj, as
// in TS — not by the caller.
//
// duration > 0 schedules despawn via NonPathing.SetLifeCycle, registering
// the obj in s.locObjTracker for per-tick processing. duration == 0 leaves
// the obj untracked (preserves pre-NAI-177 behavior). Mirrors TS
// World.addObj lifecycle wiring (Engine-TS/.../World.ts:1467-1484).
func (s *Server) AddObj(obj *entitypkg.Obj, receiverID, duration int, dropperAccountID int64) {
	// Stack-merge: a fresh stackable DESPAWN drop landing on an existing
	// stackable DESPAWN pile of the same type+receiver merges into that pile
	// (changeobj + refreshed despawn timer) rather than spawning a second
	// entry — so repeated drops on one tile (e.g. ranged ammo falling onto
	// the NPC's tile) accumulate into one growing stack. Mirrors TS
	// World.addObj (Engine-TS/src/engine/World.ts:1453-1465). The merge uses
	// getObjOfReceiver (exact-receiver match), not GetObj, so public and
	// private piles never cross-merge.
	if obj.Lifecycle == entitypkg.LifecycleDespawn {
		if ot := (serverConfigsView{s}).ObjType(obj.Type); ot != nil && ot.Stackable {
			if existing := s.getObjOfReceiver(obj.Level, obj.X, obj.Z, obj.Type, receiverID); existing != nil &&
				existing.Lifecycle == entitypkg.LifecycleDespawn {
				if nextCount := obj.Count + existing.Count; nextCount <= inventory.StackLimit {
					s.ChangeObj(existing, existing.Count, nextCount)
					// TS World.addObj (World.ts:1497-1498 @3c16994c):
					//
					//	// Set the lifecycle without all the extra logic surrounding it
					//	existing.lifecycleTick = duration;
					//
					// A bare field write: the pile's countdown is replaced and
					// NOTHING else happens — lastLifecycleTick is not touched and
					// the pile keeps its place in the tracker. goscape called
					// SetLifeCycle, which stamped LastLifecycleTick (so the zone
					// treated the pile as added this tick when choosing which
					// events a newly arriving player is sent) and moved the pile
					// to the tail of the tracker.
					existing.LifecycleTick = duration
					// goscape extension: a pile is a death's only if every part of
					// it is, or anything dropped onto it would pass for loot.
					existing.SetDroppedOnDeath(existing.DroppedOnDeath() && obj.DroppedOnDeath())
					return
				}
			}
		}
	}

	z := s.zoneMap.Get(obj.Level, obj.X, obj.Z)
	// Per-zone obj cap: a despawn obj landing in a full zone (>= MaxObjs)
	// evicts the oldest despawn obj first. Mirrors TS Zone.addObj
	// (Engine-TS/src/engine/zone/Zone.ts:281-289), which calls World.removeObj
	// — here s.RemoveObj, the world-layer removal that also untracks lifecycle.
	if obj.Lifecycle == entitypkg.LifecycleDespawn && z.TotalObjs() >= zone.MaxObjs {
		if victim := z.FirstDespawnObj(); victim != nil {
			s.RemoveObj(victim, 0)
		}
	}
	obj.SetLifeCycle(duration, s.currentTick, s.locObjTracker)
	z.AddObj(obj, receiverID, dropperAccountID)
	s.TrackZone(z)
	if receiverID != zone.PublicReceiver {
		// "objs with a receiver always attempt to reveal 100 ticks after
		// being dropped. items that can't be revealed (untradable, members
		// obj in f2p) will be skipped in revealObj"
		obj.ReceiverID = receiverID
		obj.Reveal = entitypkg.ObjReveal
	} else {
		// TS leaves receiver64 alone on this arm.
		obj.Reveal = -1
	}
}

// ChangeObj updates obj.Count and routes an OBJ_COUNT follows event.
func (s *Server) ChangeObj(obj *entitypkg.Obj, oldCount, newCount int) {
	z := s.zoneMap.Get(obj.Level, obj.X, obj.Z)
	z.ChangeObj(obj, oldCount, newCount, s.currentTick)
	s.TrackZone(z)
}

// RemoveObj routes an obj removal and reschedules respawn (RESPAWN) or
// untracks (DESPAWN/FOREVER). Mirrors TS World.removeObj
// (Engine-TS/src/engine/World.ts:1500-1518).
//
// IsActive=false is written by the called Zone.RemoveObj (pkg/zone/zone.go:312),
// matching TS Zone.removeObj.
//
// duration > 0 + RESPAWN lifecycle → schedules respawn via
// NonPathing.SetLifeCycle (registering the obj in s.locObjTracker for
// per-tick processing). All other shapes (DESPAWN, FOREVER, or
// duration<=0) untrack with SetLifeCycle(-1, ...).
//
// duration is scaled by current player count (low-pop worlds get faster
// respawns) — see scaleByPlayerCount at server.go:764.
func (s *Server) RemoveObj(obj *entitypkg.Obj, duration int) {
	if !obj.IsActive {
		return
	}
	adjustedDuration := s.scaleByPlayerCount(duration)
	z := s.zoneMap.Get(obj.Level, obj.X, obj.Z)
	z.RemoveObj(obj, s.currentTick)
	s.TrackZone(z)
	if duration > 0 && obj.Lifecycle == entitypkg.LifecycleRespawn {
		obj.SetLifeCycle(adjustedDuration, s.currentTick, s.locObjTracker)
	} else {
		obj.SetLifeCycle(-1, s.currentTick, nil)
	}
}

// RevealObj transitions a private drop to public — but only if the obj is
// tradeable and not members-locked on an f2p world. Mirrors TS Zone.revealObj
// (Zone.ts:304-312): `if (!tradeable || (members && !NODE_MEMBERS) || reveal
// === -1) { reveal = -1; return }`. M9: goscape previously revealed
// unconditionally, so a non-tradeable or members-in-f2p private drop became
// public. obj.Reveal is forced to -1 either way so the countdown does not
// retrigger (the reveal===-1 arm of the TS guard is structurally satisfied by
// turnObj only calling this at Reveal==0).
//
// The OBJ_REVEAL message names the receiver's slot so that their client,
// which already has the obj, ignores it. TS finds that slot by the obj's
// hash64 at the moment of the reveal (Zone.ts:321 @3c16994c):
//
//	World.getPlayerByHash64(initialReceiver)?.pid ?? 0
//
// so it is the slot the owner holds NOW — not the one they dropped from —
// and 0 when they are not in the world.
func (s *Server) RevealObj(obj *entitypkg.Obj) {
	obj.LastChange = -1
	ot := s.objTypeFor(obj.Type)
	if ot == nil || !ot.Tradeable || (ot.Members && !s.cfg.NodeMembers) {
		obj.Reveal = -1 // stays private with its original receiver
		return
	}
	receiverSlot := 0
	if p := s.LookupPlayerByHash64(obj.ReceiverID); p != nil {
		receiverSlot = p.Slot()
	}
	z := s.zoneMap.Get(obj.Level, obj.X, obj.Z)
	z.RevealObj(obj, receiverSlot)
	s.TrackZone(z)
}

// objTypeFor returns the ObjType config for id, or nil when unconfigured /
// out of range. Matches the inline guard pattern used across the op handlers
// (e.g. handler_opheld.go:73).
func (s *Server) objTypeFor(id int) *objtype.ObjType {
	if s.objTypes == nil || id < 0 || id >= len(s.objTypes.Configs) {
		return nil
	}
	return s.objTypes.Configs[id]
}

// AnimMap routes a tile-based spotanim event.
func (s *Server) AnimMap(level, x, zc, spotanim, height, delay int) {
	z := s.zoneMap.Get(level, x, zc)
	z.AnimMap(x, zc, spotanim, height, delay)
	s.TrackZone(z)
}

// MapProjAnim routes a projectile event. The zone is keyed by the source
// tile (the TS reference does the same).
func (s *Server) MapProjAnim(
	level, srcX, srcZ, dstX, dstZ int,
	target, spotanim, srcHeight, dstHeight int,
	startDelay, endDelay, peak, arc int,
) {
	z := s.zoneMap.Get(level, srcX, srcZ)
	z.MapProjAnim(srcX, srcZ, dstX, dstZ,
		target, spotanim, srcHeight, dstHeight,
		startDelay, endDelay, peak, arc)
	s.TrackZone(z)
}

// IsZoneAllocated reports whether the (level, x, z) zone has been allocated
// in the FlagMap collision layer (pkg/pathfinder/collision/flagmap.go:142).
// Mirrors TS World.gameMap.isZoneAllocated; called by Player.Teleport and
// Npc.Teleport per TS PathingEntity.ts:271 to silently reject teleports
// into uninitialised zones. NAI-36-T7.
//
// When s.gamemap is nil (test fixtures that bypass the standard map
// loader), returns true so existing tests don't see false rejections.
// Production paths always have gamemap set during App start.
func (s *Server) IsZoneAllocated(level, x, z int) bool {
	if s == nil || s.gamemap == nil {
		return true
	}
	return s.gamemap.Pathfinder.Flags.IsZoneAllocated(x, z, level)
}
