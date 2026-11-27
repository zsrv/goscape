package world

import (
	"math"

	"github.com/zsrv/goscape/pkg/coordgrid"
	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/pathfinder/collision"
	"github.com/zsrv/goscape/pkg/pathfinder/reach"
	"github.com/zsrv/goscape/pkg/rsbuf"
	"github.com/zsrv/goscape/pkg/script"
	"github.com/zsrv/goscape/pkg/util/random"
)

// checkOpTrigger reports whether targetOp falls in any OP-trigger band
// (OPPLAYER / OPLOC / OPOBJ / OPNPC — 5 values each, four bands).
// Matches TS Npc.checkOpTrigger at Engine-TS/src/engine/entity/Npc.ts:1073-1080.
func checkOpTrigger(op int) bool {
	return (op >= objtype.NPCModeOpPlayer1 && op <= objtype.NPCModeOpPlayer5) ||
		(op >= objtype.NPCModeOpLoc1 && op <= objtype.NPCModeOpLoc5) ||
		(op >= objtype.NPCModeOpObj1 && op <= objtype.NPCModeOpObj5) ||
		(op >= objtype.NPCModeOpNpc1 && op <= objtype.NPCModeOpNpc5)
}

// checkApTrigger reports whether targetOp falls in any AP-trigger band
// (APPLAYER / APLOC / APOBJ / APNPC — 5 values each, four bands).
// Matches TS Npc.checkApTrigger at Engine-TS/src/engine/entity/Npc.ts:1064-1071.
func checkApTrigger(op int) bool {
	return (op >= objtype.NPCModeApPlayer1 && op <= objtype.NPCModeApPlayer5) ||
		(op >= objtype.NPCModeApLoc1 && op <= objtype.NPCModeApLoc5) ||
		(op >= objtype.NPCModeApObj1 && op <= objtype.NPCModeApObj5) ||
		(op >= objtype.NPCModeApNpc1 && op <= objtype.NPCModeApNpc5)
}

// resetDefaults returns the NPC to its type's idle baseline. Literal port of
// TS Npc.resetDefaults (Npc.ts:411-425 @3c16994c):
//
//	this.clearInteraction();
//	this.targetOp = type.defaultmode;
//	this.faceEntity = -1;
//	this.masks |= this.entitymask;
//	this.huntMode = npcType.huntmode;
//	this.huntrange = npcType.huntrange;
//	this.huntClock = 0;
//	this.huntTarget = nil;
//	this.timerInterval = type.timer;
//
// At this pin the `faceEntity = -1; masks |= entitymask` tail is still
// present (a later revision derives facing per turn instead), so it is kept.
//
// The hunt re-seed is load-bearing, not housekeeping: consumeHuntTarget sets
// huntMode = -1 once a target is found unless the hunt type opts into
// find_keephunting ("it will no longer hunt until its interactions are
// cleared", Npc.ts:922-926 @3c16994c) — and THIS is where interactions are
// cleared. goscape used to reset only target/targetOp here (a scope cut
// recorded in the NAI-14 spec as a "continuing deviation" for apRange/
// apRangeCalled/targetSubject only), so an aggressive NPC hunted exactly once
// per life and stayed passive until it respawned. npc_sethunt /
// npc_sethuntmode / npc_settimer overrides also survived a reset, where TS
// reverts them.
func (n *Npc) resetDefaults() {
	n.clearInteraction()
	n.targetOp = n.defaultMode()
	n.faceEntity = -1
	n.masks |= n.entitymask
	if n.typ != nil {
		n.huntMode = n.typ.HuntMode
		n.huntRange = int(n.typ.HuntRange)
		n.timerInterval = int(n.typ.Timer)
	}
	n.huntClock = 0
	n.huntTarget = nil
}

// clearInteraction resets interaction state to idle: target, targetOp,
// apRange, apRangeCalled, targetSubject, faceEntity. Emits the
// faceEntity mask bit so clients see the NPC stop facing its old target.
// Matches TS Npc.clearInteraction at Engine-TS/.../Npc.ts:402-409,
// which overrides PathingEntity.clearInteraction (PathingEntity.ts:550-556)
// with the `faceEntity = -1` and `masks |= FACE_ENTITY` tail at :407-408.
func (n *Npc) clearInteraction() {
	n.target = nil
	n.targetOp = -1
	n.apRange = 10
	n.apRangeCalled = false
	n.targetSubject = npcTargetSubject{com: -1, typ: -1}
	n.faceEntity = -1
	n.masks |= n.entitymask
}

// noMode is the NPCMode.NONE branch — just walks the existing path if
// any. Matches TS noMode at Engine-TS/.../Npc.ts:693-695.
func (n *Npc) noMode(s *Server) {
	n.updateMovement(s)
}

// wanderMode is the NPCMode.WANDER branch — a 1/8-tick random walk
// within WanderRange of spawn plus movement + a 500-tick
// teleport-to-spawn counter. Matches TS wanderMode at Npc.ts:697-715.
//
// The QueueWaypoint skip-if-equal-to-current guard mirrors the TS
// "if we rolled our own tile, don't queue a null path" check.
//
// The 1/8 roll gate is `moverestrict !== NOMOVE && Math.random() < 0.125`
// per TS Npc.ts:701; TS then calls `randomWalk(wanderrange)` UNCONDITIONALLY
// (Npc.ts:702). For WanderRange=0, the inner block's
// `rand.IntN(rng*2+1)` reduces to `rand.IntN(1) == 0` so dx=dz=0; the
// QueueWaypoint skip-if-equal-to-current guard then re-queues
// (startX, startZ) only when the NPC has drifted off-spawn — matching
// TS randomWalk(0) at Npc.ts:682-691. 2026-05-28 audit row npc-ai-4
// removed the goscape-only `&& WanderRange > 0` clause that suppressed
// the wander roll entirely for 0-range NPCs.
func (n *Npc) wanderMode(s *Server) {
	if n.typ == nil {
		return
	}
	// 2026-05-28 audit row npc-core-2: read moverestrict LIVE from n.typ,
	// not from the frozen n.moveRestrict snapshot captured at NewNpc.
	// TS Npc.wanderMode (Npc.ts:697-703) does `NpcType.get(this.type)`
	// on every tick, so a ChangeType to a different-moverestrict type
	// must take effect immediately on the next wander roll. n.typ is
	// already refreshed on ChangeType (npc_masks.go:87) but n.moveRestrict
	// is not.
	if MoveRestrict(n.typ.MoveRestrict) != MoveRestrictNoMove && random.Float64() < 0.125 {
		// TS Npc.randomWalk (Npc.ts:689-691 @3c16994c):
		//
		//	const dx = Math.round(Math.random() * (range * 2) - range);
		//	const dz = Math.round(Math.random() * (range * 2) - range);
		//
		// Rounding a uniform real over [-range, range) gives the two END
		// offsets half the probability of every other: -range comes from an
		// interval of width 0.5, +range likewise. goscape drew uniformly from
		// the 2*range+1 integers, so npcs reached the edge of their wander
		// area twice as often as in TS. Math.round(x) is floor(x + 0.5).
		rng := int(n.typ.WanderRange)
		dx := wanderOffset(rng)
		dz := wanderOffset(rng)
		if n.startX+dx != n.x || n.startZ+dz != n.z {
			n.QueueWaypoint(n.startX+dx, n.startZ+dz)
		}
	}
	n.updateMovement(s)
	onSpawn := n.x == n.startX && n.z == n.startZ && n.level == n.startLevel
	// TS Npc.wanderMode (Npc.ts:716-721 @3c16994c):
	//
	//	if (this.wanderCounter++ >= 500) { ... this.wanderCounter = 0; }
	//
	// The post-increment compares the value BEFORE this tick's increment, so
	// the teleport home fires on the turn that starts with the counter at
	// 500 — the 501st consecutive wander turn without a move. goscape
	// incremented first and compared the new value, firing one turn early.
	counter := n.wanderCounter
	n.wanderCounter++
	if counter >= 500 {
		if !onSpawn {
			n.Teleport(n.startX, n.startZ, n.startLevel)
		}
		n.wanderCounter = 0
	}
}

// patrolMode is the NPCMode.PATROL branch — advance through PatrolCoord
// with per-waypoint PatrolDelay, 30-tick stuck-teleport horizon, and a
// delayedPatrol latch so the at-waypoint delay doesn't double-trigger.
// Matches TS patrolMode at Engine-TS/.../Npc.ts:717-744.
func (n *Npc) patrolMode(s *Server) {
	if n.typ == nil || len(n.typ.PatrolCoord) == 0 {
		return
	}
	patrolDelay := 0
	if n.nextPatrolPoint < len(n.typ.PatrolDelay) {
		patrolDelay = int(n.typ.PatrolDelay[n.nextPatrolPoint])
	}
	dest := coordgrid.UnpackCoord(int(n.typ.PatrolCoord[n.nextPatrolPoint]))

	n.updateMovement(s)

	if n.waypointIndex < 0 && n.target == nil {
		n.QueueWaypoint(dest.X, dest.Z)
	}
	if (n.x != dest.X || n.z != dest.Z) && n.nextPatrolTick > -1 && s.currentTick >= n.nextPatrolTick {
		// NAI-36-T7: pass dest.Level (was hardcoded 0) per TS Npc.ts:729.
		// PatrolCoord packs the level via PackCoord; preserving it through
		// the patrol-tele preserves multi-level patrol routes.
		n.Teleport(dest.X, dest.Z, dest.Level)
	}
	if n.x == dest.X && n.z == dest.Z && !n.delayedPatrol {
		n.nextPatrolTick = s.currentTick + patrolDelay
		n.delayedPatrol = true
	}
	if n.nextPatrolTick > s.currentTick {
		return
	}

	n.nextPatrolPoint = (n.nextPatrolPoint + 1) % len(n.typ.PatrolCoord)
	n.nextPatrolTick = s.currentTick + 30
	n.delayedPatrol = false
	dest = coordgrid.UnpackCoord(int(n.typ.PatrolCoord[n.nextPatrolPoint]))
	n.QueueWaypoint(dest.X, dest.Z)
}

// processMovementInteraction is the NPC's per-tick movement + interaction
// dispatcher. Replaces the inline wander/patrol/advanceWaypoint block
// that NAI-2..NAI-10 kept in npc_ai.go (the block is collapsed to a
// single call by Task 30). Mirrors TS Npc.processMovementInteraction
// at Engine-TS/.../Npc.ts:562-603.
//
// Dispatch order matches TS:
//  1. delayed / dead bail.
//  2. Null-targetOp failsafe → defaultMode.
//  3. Targetless modes (None / Wander / Patrol).
//  4. Targeted-mode prelude (target-nil or validateTarget-fail → resetDefaults).
//  5. Targeted-mode dispatch: PLAYER* modes → dedicated methods (NAI-13);
//     everything else routes to aiMode.
//
// Note: last-tick coord bookkeeping (lastTickX/Z/lastLevel) and tele flag
// reset have moved to resetPathingEntity (npc_masks.go), called from
// processCleanup at end-of-tick — NAI-167.
func (n *Npc) processMovementInteraction(s *Server) {
	if n.delayed || n.dead {
		return
	}

	if n.targetOp == objtype.NPCModeNull {
		n.targetOp = n.defaultMode()
	}

	// Targetless modes.
	switch n.targetOp {
	case objtype.NPCModeNone:
		n.noMode(s)
		return
	case objtype.NPCModeWander:
		n.wanderMode(s)
		return
	case objtype.NPCModePatrol:
		n.patrolMode(s)
		return
	}

	// Targeted-mode prelude.
	if n.target == nil || !n.validateTarget() {
		n.resetDefaults()
		return
	}

	// Targeted-mode dispatch.
	switch n.targetOp {
	case objtype.NPCModePlayerEscape:
		n.playerEscapeMode(s)
	case objtype.NPCModePlayerFollow:
		n.playerFollowMode(s)
	case objtype.NPCModePlayerFace:
		n.playerFaceMode(s)
	case objtype.NPCModePlayerFaceClose:
		n.playerFaceCloseMode(s)
	default:
		n.aiMode(s)
	}
}

// aiMode is the interactive-target branch of processMovementInteraction.
// Mirrors TS aiMode at Engine-TS/.../Npc.ts:832-858.
//
// Try-twice pattern: tryInteract runs before AND after updateMovement
// so that stepping into range fires the trigger same-tick. The two
// calls differ in allowOpScenery: true pre-move (click-to-interact on
// scenery), false post-move (prevents scenery OP from firing on a
// walk-in that wasn't click-initiated).
//
// The givechase clause: if the NPC took a step but its NpcType forbids
// chasing, clear the interaction so it doesn't walk any further.
func (n *Npc) aiMode(s *Server) {
	if n.typ == nil {
		return
	}
	n.wanderCounter = 0

	// Pre-move attempt.
	if n.tryInteract(s, true) {
		return
	}

	// Not in range — path toward target and step.
	n.pathToTarget()
	moved := n.updateMovement(s)

	if moved && !n.typ.GiveChase {
		n.resetDefaults()
		return
	}

	// Post-move attempt (OP-scenery gated off).
	if n.target != nil {
		n.tryInteract(s, false)
	}
}

// tryInteract evaluates whether an AP or OP trigger should fire this tick.
// OP is checked first (contact range); AP second (approach range).
// allowOpScenery gates whether Loc/Obj OP fires — true on the pre-move
// call, false on the post-move call so scenery OP can't fire twice.
// Mirrors TS Npc.tryInteract at Engine-TS/.../Npc.ts:861-883.
//
// Returns true if a trigger fired (or would have fired, in the Loc/Obj
// + !allowOpScenery short-circuit case — caller treats both as "did
// something this tick").
func (n *Npc) tryInteract(s *Server, allowOpScenery bool) bool {
	if n.target == nil || n.typ == nil {
		return false
	}

	// TS Npc.tryInteract (Npc.ts:868-888 @3c16994c) resolves the script up
	// front and, in both branches, does
	//
	//	if (script) { this.executeScript(...); }
	//	return true;
	//
	// i.e. being in range with NO script for the current mode still counts as
	// an interaction and leaves target and mode untouched: the NPC keeps
	// facing and following until validateTarget fails. The fireAi*Trigger
	// helpers therefore just return when the lookup finds nothing; they used
	// to clearInteraction(), which made such an NPC drop its target the first
	// time it came into range and fall back to its default mode.

	// OP branch — contact range.
	if checkOpTrigger(n.targetOp) && n.inOperableDistance(n.target) {
		_, isPlayer := n.target.(*Player)
		_, isNpc := n.target.(*Npc)
		isPathing := isPlayer || isNpc
		if isPathing || allowOpScenery {
			n.fireAiOpTrigger(s)
			return true
		}
		return false
	}

	// AP branch — approach range.
	if checkApTrigger(n.targetOp) && n.inApproachDistance(int(n.typ.AttackRange), n.target) {
		n.fireAiApTrigger(s)
		return true
	}

	return false
}

// updateMovement is TS Npc.updateMovement (Npc.ts:340-371 @3c16994c):
//
//	if (type.moverestrict === MoveRestrict.NOMOVE) return false;
//	if (this.moveSpeed !== MoveSpeed.INSTANT) this.moveSpeed = this.defaultMoveSpeed();
//	if (this.waypointIndex !== -1) {
//	    ...walktrigger...
//	    super.processMovement();
//	}
//	const moved = this.lastTickX !== this.x || this.lastTickZ !== this.z;
//	if (moved) { this.lastMovement = World.currentTick + 1; this.wanderCounter = 0; }
//	return moved;
//
// It returns "the npc's position changed this tick" — true after a teleport
// earlier in the tick even with no waypoint left — not "a step was taken
// by this call".
func (n *Npc) updateMovement(s *Server) bool {
	// `NpcType.get(this.type)` on every call — a ChangeType to a NoMove (or
	// out of NoMove) type takes effect at once. walkDir/runDir are left as
	// they are: nothing in updateMovement resets them, the end-of-tick
	// resetPathingEntity does.
	// (n.typ is refreshed by ChangeType; the n.moveRestrict snapshot from
	// NewNpc is only the fallback for a test fixture with no typ.)
	moveRestrict := n.moveRestrict
	if n.typ != nil {
		moveRestrict = MoveRestrict(n.typ.MoveRestrict)
	}
	if moveRestrict == MoveRestrictNoMove {
		return false
	}

	// An INSTANT speed — set by a level-changing teleport, and what every
	// npc starts with — is kept for the rest of the tick. It is what stops
	// processMovement below from also walking the npc on the tick it
	// jumped. resetPathingEntity puts the default back at the end of the
	// tick.
	if n.moveSpeed != MoveSpeedInstant {
		n.moveSpeed = n.defaultMoveSpeed()
	}

	if n.waypointIndex != -1 {
		// NAI-51: walktrigger consumer. Fire BEFORE step consumption. TS
		// clears walktrigger BEFORE the script-found check, so a missing
		// script still resets the field. The n.typ guard defends against
		// the nil-typ test path; production NPCs always have typ set by
		// NewNpc.
		if n.walktrigger != -1 && n.typ != nil && s.scriptProvider != nil {
			trigger := script.TriggerAiQueue1 + script.ServerTriggerType(n.walktrigger)
			sf := s.scriptProvider.GetByTrigger(trigger, n.typeId, n.typ.Category)
			wtArg := n.walktriggerArg
			n.walktrigger = -1
			if sf != nil {
				s.runNpcScript(sf, n, nil, trigger, []int{wtArg}, nil)
			}
		}

		n.processMovement(s)
	}

	// lastMovement is read by AI_ARRIVEDELAY / AI_TARGETMOVED.
	//
	// The wanderCounter reset is what makes the wanderMode 500-tick
	// teleport-to-spawn a *stuck-recovery*: a wandering NPC that keeps moving
	// never accumulates 500, so it only snaps home after 500 consecutive
	// stationary ticks. Omitting it (pre-fix) made every healthy wandering
	// NPC teleport home every ~500 ticks (Hans / Lumbridge goblins resetting).
	moved := n.x != n.lastTickX || n.z != n.lastTickZ
	if moved {
		n.lastMovement = s.currentTick + 1
		n.wanderCounter = 0
	}
	return moved
}

// defaultMoveSpeed is TS Npc.defaultMoveSpeed (Npc.ts:403-405 @3c16994c).
func (n *Npc) defaultMoveSpeed() MoveSpeed {
	return MoveSpeedWalk
}

// processMovement is TS PathingEntity.processMovement (PathingEntity.ts:
// 137-154 @3c16994c):
//
//	if (!this.hasWaypoints() || this.moveSpeed === MoveSpeed.STATIONARY || this.moveSpeed === MoveSpeed.INSTANT) {
//	    return false;
//	}
//	if (this.moveSpeed === MoveSpeed.CRAWL) {
//	    this.lastCrawl = !this.lastCrawl;
//	    if (this.lastCrawl && this.walkDir === -1) {
//	        this.walkDir = this.validateAndAdvanceStep();
//	    }
//	} else if (this.walkDir === -1) {
//	    // either walk or run speed here.
//	    this.walkDir = this.validateAndAdvanceStep();
//	    if (this.moveSpeed === MoveSpeed.RUN && this.walkDir !== -1 && this.runDir === -1) {
//	        this.runDir = this.validateAndAdvanceStep();
//	    }
//	}
//	return true;
//
// goscape's version stepped whatever the speed and overwrote walkDir. Three
// things follow from the TS form: an npc whose speed is INSTANT does not
// walk (the tick of a level-changing teleport, and an npc's first turn when
// it is added and takes its turn in the same tick); a step is taken only if
// none has been this tick (walkDir is still -1); and the waypoint check is
// made AFTER the walktrigger script, which may have cleared them. A single
// validateAndAdvanceStep per speed slot; -1 (blocked OR waypoint consumed)
// leaves the dir at -1.
func (n *Npc) processMovement(s *Server) bool {
	if n.waypointIndex == -1 || n.moveSpeed == MoveSpeedStationary || n.moveSpeed == MoveSpeedInstant {
		return false
	}
	if n.moveSpeed == MoveSpeedCrawl {
		n.lastCrawl = !n.lastCrawl
		if n.lastCrawl && n.walkDir == -1 {
			n.walkDir, _ = n.validateAndAdvanceStep(s)
		}
	} else if n.walkDir == -1 {
		// either walk or run speed here.
		n.walkDir, _ = n.validateAndAdvanceStep(s)
		if n.moveSpeed == MoveSpeedRun && n.walkDir != -1 && n.runDir == -1 {
			n.runDir, _ = n.validateAndAdvanceStep(s)
		}
	}
	return true
}

// stepOnce walks one tile toward the current waypoint and returns
// (dir, status). Mirrors TS PathingEntity.takeStep (PathingEntity.ts:617-683).
// Position update + dest-check decrement of waypointIndex happen inline via
// applyStep; transient-block / done / no-move classifications go to the
// validateAndAdvanceStep wrapper for waypointIndex bookkeeping.
//
// Tri-state contract (mirrors TS takeStep return number | null):
//
//	stepBlocked = TS null   → all canTravel arms failed; wrapper preserves waypointIndex (NAI-176 D2)
//	stepDone    = TS -1     → strategy null / extraFlag null / Face==-1; wrapper decrements
//	stepMoved   = TS number → moved; position applied via applyStep
//
// NAI-175 status: D0 strategy plumbing (T4) + D1 axis-fallback (T6) +
// D2 wrapper waypoint retention (NAI-176 B1) + D3 width>1 axis split
// (NAI-176 B2) all shipped.
func (n *Npc) stepOnce(s *Server) (int, stepStatus) {
	if n.waypointIndex < 0 {
		return -1, stepBlocked
	}
	cs := n.getCollisionStrategy()
	if cs == nil {
		return -1, stepDone
	}
	extraFlag := n.blockWalkFlag()
	if extraFlag == collision.FlagNull {
		return -1, stepDone
	}
	dest := coordgrid.UnpackCoord(n.waypoints[n.waypointIndex])

	// NAI-176 D3: TS PathingEntity.takeStep (PathingEntity.ts:648-658
	// @3c16994c) — width>1 NPCs use axis-only Face checks (no diagonal
	// step). X-axis tried first; if both axes fail TS returns -1, not null:
	// the waypoint is DROPPED and the wrapper goes on to the next one.
	if n.size > 1 {
		if s != nil && s.gamemap != nil {
			tryDirX := coordgrid.Face(n.x, 0, dest.X, 0)
			if tryDirX != -1 && s.gamemap.CanTravel(n.level, n.x, n.z, coordgrid.DeltaX(tryDirX), 0, n.Width(), extraFlag, *cs) {
				return n.applyStep(s, dest, coordgrid.DeltaX(tryDirX), 0, int(tryDirX))
			}
			tryDirZ := coordgrid.Face(0, n.z, 0, dest.Z)
			if tryDirZ != -1 && s.gamemap.CanTravel(n.level, n.x, n.z, 0, coordgrid.DeltaZ(tryDirZ), n.Width(), extraFlag, *cs) {
				return n.applyStep(s, dest, 0, coordgrid.DeltaZ(tryDirZ), int(tryDirZ))
			}
			// Both axes failed. TS `return -1;` (PathingEntity.ts:657
			// @3c16994c) — the same value as "reached the destination", so
			// validateAndAdvanceStep decrements waypointIndex and tries the
			// next waypoint (PathingEntity.ts:207-212). goscape returned
			// stepBlocked here, the `null` of the width-1 arm, and so kept
			// a blocked multi-tile npc pushing at the same waypoint every
			// tick where TS gives that waypoint up. (canTravel with a zero
			// offset is false in rsmod-pathfinder 5.0.4 for every collision
			// type, so the `!= -1` guards above change nothing.)
			return -1, stepDone
		}
		// Test-fixture path with no gamemap — fall through to single-tile
		// arm below (Face on full delta). Width>1 only matters when canTravel
		// actually runs.
	}

	dir := coordgrid.Face(n.x, n.z, dest.X, dest.Z)
	if dir == -1 {
		// TS L659-661: dx==0 && dz==0 → -1 (waypoint reached on current tile).
		return -1, stepDone
	}
	dx := coordgrid.DeltaX(dir)
	dz := coordgrid.DeltaZ(dir)

	// NAI-176-D-FLY-NO-CONTENT-WIRES: TS PathingEntity.takeStep:663-665
	// — MoveStrategyFly bypasses collision entirely. No NpcType or content
	// in goscape's cache currently assigns MoveStrategyFly; the enum +
	// early-return ship for engine-fidelity only. To retire: when first
	// FLY-moveStrategy content (wyvern, dragon) ports + a smoke binds.
	if n.moveStrategy == MoveStrategyFly {
		return n.applyStep(s, dest, dx, dz, int(dir))
	}

	if s == nil || s.gamemap == nil {
		// Test-fixture path: no gamemap → skip collision and apply step.
		return n.applyStep(s, dest, dx, dz, int(dir))
	}
	// NAI-175 D1: TS takeStep PathingEntity.ts:668-682 — direct, then X-only,
	// then Z-only fallback before giving up.
	if s.gamemap.CanTravel(n.level, n.x, n.z, dx, dz, n.Width(), extraFlag, *cs) {
		return n.applyStep(s, dest, dx, dz, int(dir))
	}
	if dx != 0 && s.gamemap.CanTravel(n.level, n.x, n.z, dx, 0, n.Width(), extraFlag, *cs) {
		axisDir := coordgrid.Face(n.x, n.z, dest.X, n.z)
		return n.applyStep(s, dest, dx, 0, int(axisDir))
	}
	if dz != 0 && s.gamemap.CanTravel(n.level, n.x, n.z, 0, dz, n.Width(), extraFlag, *cs) {
		axisDir := coordgrid.Face(n.x, n.z, n.x, dest.Z)
		return n.applyStep(s, dest, 0, dz, int(axisDir))
	}
	// NAI-176 D2: TS L682 returns null here (transient block); wrapper
	// preserves waypointIndex.
	return -1, stepBlocked
}

// applyStep advances the NPC one tile by (dx, dz), refreshes its zone,
// and decrements waypointIndex if the destination is reached. Factored
// from stepOnce so axis-fallback arms share the same post-step bookkeeping.
// Returns (dir, stepMoved) — applyStep is only invoked from the moved arms.
func (n *Npc) applyStep(s *Server, dest coordgrid.Position, dx, dz, dir int) (int, stepStatus) {
	prevX, prevZ := n.x, n.z
	n.x += dx
	n.z += dz
	// M2: per-step focus (TS PathingEntity.ts:216-220) — face one tile ahead in
	// the travel direction so faceAngle tracks movement. client=false → faceAngle
	// only. Paired with D1's per-tick faceSquare reset so a wandering NPC's
	// rendered orientation follows its walk for newly-visible observers.
	n.focus(coordgrid.Fine(coordgrid.MoveX(n.x, coordgrid.Direction(dir)), n.size), coordgrid.Fine(coordgrid.MoveZ(n.z, coordgrid.Direction(dir)), n.size), false)
	n.stepsTaken++
	// Full zone presence (collision-follow + zone swap) per TS
	// PathingEntity.ts:225 → refreshZonePresence(:163-188).
	refreshNpcZonePresence(s, n, prevX, prevZ, n.level)
	if n.x == dest.X && n.z == dest.Z {
		n.waypointIndex--
	}
	return dir, stepMoved
}

// validateAndAdvanceStep wraps stepOnce with the TS waypointIndex
// bookkeeping + recursive try-next-waypoint cascade. Mirrors TS
// PathingEntity.validateAndAdvanceStep (PathingEntity.ts:202-232).
// Returns (dir, true) when a step landed, (-1, false) when blocked /
// done / no-move.
func (n *Npc) validateAndAdvanceStep(s *Server) (int, bool) {
	dir, status := n.stepOnce(s)
	switch status {
	case stepBlocked:
		// NAI-176 D2: waypointIndex preserved; entity stays put this tick.
		return -1, false
	case stepDone:
		n.waypointIndex--
		if n.waypointIndex >= 0 {
			return n.validateAndAdvanceStep(s)
		}
		return -1, false
	case stepMoved:
		// Position already applied inside stepOnce.applyStep.
		return dir, true
	}
	return -1, false
}

// pathToTarget mirrors TS Npc.pathToTarget (Npc.ts:319-335). Override of
// PathingEntity.pathToTarget that short-circuits PathingEntity targets to
// FindNaivePath when bbox-intersect (UNCONDITIONAL — no NodeClientRoutefinder
// gate, unlike Player-side PathingEntity branch). Otherwise delegates to
// pathToTargetBase which mirrors PathingEntity.pathToTarget.
func (n *Npc) pathToTarget() {
	if n.target == nil {
		return
	}

	if t, ok := n.target.(pathingEntity); ok {
		tx, tz, _ := t.Coords()
		tw, tl := t.Width(), t.Length()
		if coordgrid.Intersects(n.x, n.z, n.Width(), n.Length(), tx, tz, tw, tl) {
			pf := n.pathfinder()
			if pf == nil {
				// (goscape defensive; TS skips this check) — gamemap absent
				// in test fixtures; queue a single waypoint at target tile.
				n.QueueWaypoint(tx, tz)
				return
			}
			route := pf.FindNaivePath(n.level, n.x, n.z, tx, tz, n.Width(), n.Length(), tw, tl, 0, collision.TypeNormal)
			n.queueWaypoints(routeToPacked(route))
			return
		}
	}

	n.pathToTargetBase()
}

// pathToTargetBase is the shared base dispatch consumed by Npc, mirroring
// TS PathingEntity.pathToTarget (PathingEntity.ts:457-508). Identical
// structure to Player.pathToTarget — see modules/world/interaction.go for
// the cross-reference. Logic is duplicated rather than factored because of
// asymmetric server-access (Player: client.server, Npc: server).
func (n *Npc) pathToTargetBase() {
	switch n.moveStrategy {
	case MoveStrategySmart:
		n.pathToTargetSmart()
	case MoveStrategyNaive:
		n.pathToTargetNaive()
	default:
		n.pathToTargetNoStrategy()
	}
}

// pathToTargetSmart — Npc-side analogue of Player.pathToTargetSmart.
// Cross-reference: modules/world/interaction.go pathToTargetSmart.
// NB: NODE_CLIENT_ROUTEFINDER+intersect shortcut from the Player side is
// NOT mirrored here because Npc.pathToTarget already short-circuits
// intersect cases UNCONDITIONALLY (TS Npc.ts:319-335). The PathingEntity
// no-intersect case falls through to FindPathToEntity unconditionally.
func (n *Npc) pathToTargetSmart() {
	pf := n.pathfinder()
	tx, tz, _ := n.target.Coords()

	switch t := n.target.(type) {
	case *entitypkg.Loc:
		if pf == nil {
			// (goscape defensive; TS skips this check)
			n.QueueWaypoint(tx, tz)
			return
		}
		var fap int
		// (goscape defensive; TS skips this check) — TS LocType.get(t.type)
		// throws on missing; goscape returns nil and we treat as forceapproach=0.
		if cfg := n.server.locTypeOrNil(t.Type()); cfg != nil {
			fap = cfg.ForceApproach
		}
		route := pf.FindPathToLoc(n.level, n.x, n.z, tx, tz, n.Width(), t.Width, t.Length, t.Angle(), t.Shape(), fap)
		n.queueWaypoints(routeToPacked(route))

	case pathingEntity:
		// Intersect shortcut handled in pathToTarget override; this is the
		// no-intersect fallthrough.
		if pf == nil {
			// (goscape defensive; TS skips this check)
			n.QueueWaypoint(tx, tz)
			return
		}
		tw, tl := t.Width(), t.Length()
		route := pf.FindPathToEntity(n.level, n.x, n.z, tx, tz, n.Width(), tw, tl)
		n.queueWaypoints(routeToPacked(route))

	case *entitypkg.Obj:
		if n.x == tx && n.z == tz {
			n.QueueWaypoint(tx, tz)
			return
		}
		if pf == nil {
			// (goscape defensive; TS skips this check)
			n.QueueWaypoint(tx, tz)
			return
		}
		route := pf.FindPathPlain(n.level, n.x, n.z, tx, tz)
		n.queueWaypoints(routeToPacked(route))

	default:
		// Unhandled target type (TS pathToTarget has no fallthrough default).
		// (goscape defensive; TS skips this check)
		if pf == nil {
			n.QueueWaypoint(tx, tz)
			return
		}
		route := pf.FindPathPlain(n.level, n.x, n.z, tx, tz)
		n.queueWaypoints(routeToPacked(route))
	}
}

// pathToTargetNaive — Npc-side analogue of Player.pathToTargetNaive.
// Cross-reference: modules/world/interaction.go pathToTargetNaive.
// Mirrors TS PathingEntity.pathToTarget NAIVE arm (PathingEntity.ts:477-493).
func (n *Npc) pathToTargetNaive() {
	cs := n.getCollisionStrategy()
	if cs == nil {
		// nomove moverestrict returns nil = no walking allowed.
		return
	}
	extraFlag := n.blockWalkFlag()
	if extraFlag == collision.FlagNull {
		// nomove moverestrict returns NULL = no walking allowed. Unlike
		// Player.blockWalkFlag (which is unconditional), this branch CAN
		// fire on NPCs (Npc.blockWalkFlag returns NULL for MoveRestrictNoMove
		// and the default fallthrough; see Npc.ts:381-398).
		return
	}

	tx, tz, _ := n.target.Coords()
	if t, ok := n.target.(pathingEntity); ok {
		pf := n.pathfinder()
		if pf == nil {
			// (goscape defensive; TS skips this check)
			n.QueueWaypoint(tx, tz)
			return
		}
		route := pf.FindNaivePath(n.level, n.x, n.z, tx, tz, n.Width(), n.Length(), t.Width(), t.Length(), extraFlag, *cs)
		n.queueWaypoints(routeToPacked(route))
	} else {
		n.QueueWaypoint(tx, tz)
	}
}

// pathToTargetNoStrategy — Npc-side analogue of Player.pathToTargetNoStrategy.
// Cross-reference: modules/world/interaction.go pathToTargetNoStrategy.
// Mirrors TS PathingEntity.pathToTarget trailing else (PathingEntity.ts:494-507).
func (n *Npc) pathToTargetNoStrategy() {
	if n.getCollisionStrategy() == nil {
		return
	}
	if n.blockWalkFlag() == collision.FlagNull {
		return
	}
	tx, tz, _ := n.target.Coords()
	n.QueueWaypoint(tx, tz)
}

// validateTarget enforces per-tick target validity. Four gates matching
// TS Npc.validateTarget at Engine-TS/.../Npc.ts:606-627:
//  1. Same-level.
//  2. targetWithinMaxRange (per-mode maxrange math).
//  3. targetSubject.typ equality (catches changetype mid-interaction)
//     for Npc/Loc targets.
//  4. Concrete lifecycle: *Npc → isActive only (!dead — a DELAYED npc
//     target stays valid, TS Npc.ts:629-632); *Loc/*Obj → intrinsic +
//     zone-membership; *Player → IsValid.
//
// The *Npc branch is the one place that must not use Npc.IsValid(): a
// PLAYER targeting a delayed npc loses the target ((*Player).validateTarget,
// TS Player.ts → target.isValid()), an NPC targeting one does not.
func (n *Npc) validateTarget() bool {
	if n.target == nil {
		return false
	}

	// Gate 1: level.
	_, _, tlevel := n.target.Coords()
	if tlevel != n.level {
		return false
	}

	// Gate 2: maxrange.
	if !n.targetWithinMaxRange() {
		return false
	}

	// Gate 3: type-changed check for Npc/Loc (TS :618).
	switch t := n.target.(type) {
	case *Npc:
		if n.targetSubject.typ != t.typeId {
			return false
		}
	case *entitypkg.Loc:
		if n.targetSubject.typ != t.Type() {
			return false
		}
	}

	// Gate 4: concrete lifecycle.
	switch t := n.target.(type) {
	case *Npc:
		// TS Npc.validateTarget (Npc.ts:629-632 @3c16994c):
		//
		//	// Npcs can interact with other Npcs who are delayed, so this is a special check
		//	if (this.target instanceof Npc) {
		//	    return this.target.isActive;
		//	}
		//
		// Deliberately NOT Npc.isValid (which also requires !delayed): an
		// NPC keeps its NPC target through the target's npc_delay. Testing
		// !t.delayed here made the interaction resetDefaults on every tick
		// the target was delayed.
		return !t.dead
	case *entitypkg.Loc:
		tx, tz, lvl := t.Coords()
		return t.IsValid() && locStillValid(n.server, t, n.targetSubject.typ, tx, tz, lvl)
	case *entitypkg.Obj:
		tx, tz, lvl := t.Coords()
		return t.IsValid() && objStillValid(n.server, t, tx, tz, lvl)
	case *Player:
		return t.IsValid()
	default:
		return n.target.IsValid()
	}
}

// targetWithinMaxRange enforces the per-mode maxrange rules on n.target.
// Five branches: PLAYERFOLLOW (always true), PLAYERESCAPE (AND-gated
// retreat using NPC-to-start AND target-to-start), OP (maxrange+1 with
// corner-removal quirk), AP (maxrange + attackrange SW-distance), default
// (maxrange+1 SW-distance). Matches TS Npc.targetWithinMaxRange at
// Engine-TS/.../Npc.ts:629-680.
func (n *Npc) targetWithinMaxRange() bool {
	if n.target == nil {
		return true
	}
	if n.typ == nil {
		return false
	}

	// TS :633-635 — PLAYERFOLLOW has no retreat bound.
	if n.targetOp == objtype.NPCModePlayerFollow {
		return true
	}

	maxrng := int(n.typ.MaxRange)
	attackrng := int(n.typ.AttackRange)
	tx, tz, _ := n.target.Coords()

	// TS :657-673 — PLAYERESCAPE retreat. Size-aware distanceTo from BOTH
	// NPC and target to (startX, startZ); rejects only when BOTH exceed
	// maxrange. TS quirk: the start-coord rectangle adopts the SUBJECT's
	// width/length on each call (n's size for the n-call, target's size
	// for the target-call). NAI-20 closes the NAI-12 size-approximation
	// follow-up at this site.
	if n.targetOp == objtype.NPCModePlayerEscape {
		tw, tl := approachEntitySize(n.target)
		distanceToEscape := coordgrid.DistanceTo(
			n.x, n.z, n.size, n.size,
			n.startX, n.startZ, n.size, n.size)
		targetDistanceFromStart := coordgrid.DistanceTo(
			tx, tz, tw, tl,
			n.startX, n.startZ, tw, tl)
		if targetDistanceFromStart > maxrng && distanceToEscape > maxrng {
			return false
		}
		return true
	}

	switch {
	case checkOpTrigger(n.targetOp):
		// TS :640-648 — maxrange+1 with corner-removal quirk. dx/dz
		// locality matches TS (:640-641 computes them inside this branch).
		dx := tx - n.startX
		if dx < 0 {
			dx = -dx
		}
		dz := tz - n.startZ
		if dz < 0 {
			dz = -dz
		}
		maxAxis := max(dx, dz)
		if maxAxis > maxrng+1 {
			return false
		}
		if dx == maxrng+1 && dz == maxrng+1 {
			return false
		}
		return true

	case checkApTrigger(n.targetOp):
		// TS :651-654 — SW-distance up to maxrange + attackrange. Per TS,
		// this branch uses distanceToSW (no size); NAI-20 audit confirmed
		// TS does not size this comparison. KEEP DistanceToSW.
		d := coordgrid.DistanceToSW(tx, tz, n.startX, n.startZ)
		return d <= maxrng+attackrng

	default:
		// TS :676 — SW-distance up to maxrange + 1. Per TS, this branch
		// uses distanceToSW (no size); KEEP DistanceToSW (NAI-20 audit).
		d := coordgrid.DistanceToSW(tx, tz, n.startX, n.startZ)
		return d <= maxrng+1
	}
}

// TargetWithinMaxRange exports the unexported targetWithinMaxRange for
// the ActiveNpc.TargetWithinMaxRange surface consumed by NPC_INRANGE
// (TS NpcOps.ts:556-558). Thin wrapper; no logic. NAI-160 T7.
func (n *Npc) TargetWithinMaxRange() bool {
	return n.targetWithinMaxRange()
}

// inOperableDistance reports whether n is in contact range of target.
// Mirrors TS PathingEntity.inOperableDistance (PathingEntity.ts:378-390):
//   - Loc targets dispatch to pkg/pathfinder/reach.Reached (shape /
//     angle / forceapproach-aware) with srcSize=n.size (NAI-91).
//   - Obj targets dispatch to reach.Reached with locShape=-1
//     (reachedObj). No OR-chain — TS base class uses reachedObj only;
//     Player.ts:1110 overrides to OR reachedEntity but Npc inherits the
//     base (NAI-152 B2 T3). Same-tile pickup succeeds via the
//     strategy.go:37 short-circuit.
//   - PathingEntity (Player, Npc) targets dispatch to reach.Reached with
//     locShape=-2 (reachedEntity) (NAI-173). srcSize=n.size with the
//     "if srcSize <= 0 { srcSize = 1 }" defensive guard mirrored from the
//     Loc/Obj branches.
//
// Defensive: nil n.server / nil gamemap falls through to Chebyshev so test
// fixtures constructing minimal *Npc without a server keep working
// (goscape defensive; production Server.Init always sets gamemap).
func (n *Npc) inOperableDistance(target entity) bool {
	tx, tz, tlevel := target.Coords()
	if tlevel != n.level {
		return false
	}
	if loc, ok := target.(*entitypkg.Loc); ok && n.server != nil && n.server.gamemap != nil {
		flags := n.server.gamemap.Pathfinder.Flags
		var fap int
		if cfg := n.server.locTypeOrNil(loc.Type()); cfg != nil {
			fap = cfg.ForceApproach
		}
		srcSize := n.size
		if srcSize <= 0 {
			srcSize = 1
		}
		return reach.Reached(flags, n.level, n.x, n.z, tx, tz,
			loc.Width, loc.Length, srcSize, loc.Angle(), loc.Shape(), fap)
	}
	if obj, ok := target.(*entitypkg.Obj); ok && n.server != nil && n.server.gamemap != nil {
		// TS PathingEntity.ts:389 (base class) — reachedObj only. Asymmetric
		// with Player.ts:1110's reachedEntity || reachedObj override; Npc
		// inherits the base. Per audit_full_method_against_ts.md +
		// ts_base_class_read_for_inherited_behavior.md.
		flags := n.server.gamemap.Pathfinder.Flags
		srcSize := n.size
		if srcSize <= 0 {
			srcSize = 1
		}
		return reach.Reached(flags, n.level, n.x, n.z, tx, tz,
			obj.Width, obj.Length, srcSize, 0, -1, 0)
	}
	if t, ok := target.(pathingEntity); ok && n.server != nil && n.server.gamemap != nil {
		flags := n.server.gamemap.Pathfinder.Flags
		srcSize := n.size
		if srcSize <= 0 {
			srcSize = 1
		}
		// TS PathingEntity.ts:383 — reachedEntity (locShape=-2,
		// blockAccessFlags=0). Npc inherits this from the base class
		// (no Player-style Obj override; that's npc_interaction.go's Obj branch).
		return reach.Reached(flags, n.level, n.x, n.z, tx, tz,
			t.Width(), t.Length(), srcSize, 0, -2, 0)
	}
	// Defensive: nil server / nil gamemap (test fixtures), or non-pathing
	// non-Loc non-Obj target (test doubles only). Production target is always
	// one of those types and production server always has a gamemap.
	return inOperableDistanceCheb(n.x, n.z, tx, tz)
}

// wanderOffset is TS `Math.round(Math.random() * (range * 2) - range)`.
func wanderOffset(rng int) int {
	return int(math.Floor(random.Float64()*float64(rng*2) - float64(rng) + 0.5))
}

// approachEntitySize returns target (width, length) for the NPC-side
// LoS sizing call in inApproachDistance. Mirrors TS PathingEntity.width
// and .length per concrete entity type:
//
//	*Player → (1, 1)           players are always square size-1
//	*Npc    → (typ.Size, typ.Size)  NPCs are square; typ.Size is side length
//	default → (1, 1)           test doubles / future non-pathing entities
//
// Length is returned for API symmetry with TS; current callers consume
// only width because Go's HasLineOfSight collapses src to scalar srcSize
// (see FIDELITY note on inApproachDistance).
func approachEntitySize(e entity) (width, length int) {
	switch t := e.(type) {
	case *Player:
		return 1, 1
	case *Npc:
		size := int(t.size)
		return size, size
	case *entitypkg.Loc:
		// TS passes `target.width, target.length` (PathingEntity.ts:406
		// @3c16994c) — for a Loc, the entity's own dimensions. goscape
		// treated every non-pathing target as 1x1, so an npc approaching a
		// multi-tile loc (ai_aploc: a 2x2 or larger scenery object) cast its
		// line of sight from a 1x1 source at the loc's corner.
		return t.Width, t.Length
	default:
		return 1, 1
	}
}

// inApproachDistance checks whether target is within rng tiles
// (Chebyshev, excluding same tile) AND within TS-style line-of-sight.
// Mirrors TS PathingEntity.inApproachDistance at
// PathingEntity.ts:392-406 (NPC branch at :402-403).
//
// NAI-12 closes the NAI-11 "no LoS gating" deferral.
//
// FIDELITY: "Los for Npcs is always calculated backwards for all Entity
// types" — source is target, dest is self. TS's isApproached
// (GameMap.ts:433-435) dispatches to hasLineOfSight with
// CollisionFlag.PLAYER as extraFlag — Go equivalent
// collision.FlagBlockPlayers.
//
// FIDELITY: LoS sizing uses approachEntitySize per target concrete
// type (*Player → 1, *Npc → typ.Size; all current pathing entities
// are square). Go's HasLineOfSight collapses src to scalar srcSize
// (linevalidator.go:21 forces srcLength = srcWidth in the underlying
// RayCast), which is lossless for square entities. NAI-18 closed the
// NAI-12 tracked size-aware deferral.
func (n *Npc) inApproachDistance(rng int, target entity) bool {
	// TS has no early-out on the range (PathingEntity.ts:406 @3c16994c):
	// range 0 is satisfied at distance 0. A negative range matches nothing,
	// which the distance test below already yields.
	tx, tz, tlevel := target.Coords()
	if tlevel != n.level {
		return false
	}
	tw, tl := approachTargetSize(target)
	// TS PathingEntity.ts:395-398 — a source on/under the target footprint is
	// not in approach distance, but ONLY when the target is a PathingEntity
	// (Player / Npc). For Loc / Obj targets, TS skips this bail entirely: a
	// player or NPC standing on/inside a Loc footprint (e.g. a banker counter,
	// shop stall) or on an Obj tile is still in approach distance to fire its
	// AP script. npc-ai-5 / pathing-5 / interaction-5: the gate was applied
	// unconditionally, suppressing valid Loc/Obj AP fires whenever the
	// source overlapped the target footprint.
	switch target.(type) {
	case *Player, *Npc:
		if coordgrid.Intersects(n.x, n.z, n.size, n.size, tx, tz, tw, tl) {
			return false
		}
	}
	// TS PathingEntity.ts:404 — CoordGrid.distanceTo (edge-aware Chebyshev
	// across both footprints), NOT origin-corner distance. Matches the
	// player-side inApproachDistance and the size-aware targetWithinMaxRange.
	if coordgrid.DistanceTo(n.x, n.z, n.size, n.size, tx, tz, tw, tl) > rng {
		return false
	}
	// LoS gate — TS PathingEntity.ts:402-405. Target-as-source + self-as-dest
	// (NPC-backward quirk); FlagBlockPlayers as extraFlag (GameMap.ts:433-435).
	// gamemap==nil short-circuits to gate-pass; see NAI-12 spec § error handling.
	targetSize, _ := approachEntitySize(target)
	selfSize := int(n.size)
	if n.server != nil && n.server.gamemap != nil &&
		!n.server.gamemap.Pathfinder.LineValidator.HasLineOfSight(
			n.level, tx, tz, n.x, n.z, targetSize, selfSize, selfSize,
			collision.FlagBlockPlayers) {
		return false
	}
	return true
}

// SetInteraction anchors the NPC's interaction on target. Mirrors TS
// PathingEntity.setInteraction at Engine-TS/.../PathingEntity.ts:510-548.
// Closes the seven NAI-10 deferred setInteraction fields:
//  1. apRange = 10
//  2. apRangeCalled = false
//  3. targetSubject.com/typ snapshot
//  4. focus() → faceAngleX/Z
//  5. faceEntity + masks|=entitymask (Player/Npc targets)
//  6. targetX/targetZ (Loc/Obj targets)
//  7. target.IsValid() pre-check
//
// TS quirk preserved: `com ? com : -1` coerces 0 → -1 on subject.com.
func (n *Npc) SetInteraction(kind InteractionKind, target entity, op, com int) bool {
	if !target.IsValid() {
		return false
	}

	n.target = target
	n.targetOp = op
	n.apRange = 10
	n.apRangeCalled = false

	// TS "com ? com : -1": 0 coerces to -1.
	if com == 0 {
		n.targetSubject.com = -1
	} else {
		n.targetSubject.com = com
	}

	// targetSubject.typ snapshot for changetype-detection in validateTarget.
	switch t := target.(type) {
	case *Npc:
		n.targetSubject.typ = t.typeId
	case *entitypkg.Loc:
		n.targetSubject.typ = t.Type()
	case *entitypkg.Obj:
		n.targetSubject.typ = t.Type
	default:
		n.targetSubject.typ = -1
	}

	// focus — fine-grained face-angle coord. Non-pathing targets
	// (Loc/Obj) use the engine-face path when the kind is engine;
	// pathing targets (Player/Npc) never set instant.
	tx, tz, _ := target.Coords()
	tw, tl := targetWidthLength(target)
	fx := coordgrid.Fine(tx, tw)
	fz := coordgrid.Fine(tz, tl)
	isNonPathing := false
	switch target.(type) {
	case *entitypkg.Loc, *entitypkg.Obj:
		isNonPathing = true
	}
	n.focus(fx, fz, isNonPathing && kind == InteractionEngine)

	// faceEntity (Player/Npc) or targetX/Z (Loc/Obj) dispatch.
	switch t := target.(type) {
	case *Player:
		pid := t.pid + 32768
		if n.faceEntity != pid {
			n.faceEntity = pid
			n.masks |= n.entitymask
		}
	case *Npc:
		if n.faceEntity != t.nid {
			n.faceEntity = t.nid
			n.masks |= n.entitymask
		}
	default:
		n.targetX = fx
		n.targetZ = fz
	}

	return true
}

// targetWidthLength returns the target's (width, length) for fine-grained
// coord math. 1x1 for PathingEntity; real dimensions for Loc; 1x1 for Obj.
func targetWidthLength(target entity) (width, length int) {
	if l, ok := target.(*entitypkg.Loc); ok {
		return l.Width, l.Length
	}
	return 1, 1
}

// focus records the fine-grained face-angle coord. Mirrors TS
// PathingEntity.focus (Engine-TS/src/engine/entity/PathingEntity.ts:321-333).
// instant=true ALSO writes faceSquareX/Z to (fx, fz) and ORs
// NpcMaskFaceCoord into masks.
//
// Coord-frame note: focus() takes RAW fine coords. Distinct from
// (*Npc).FaceSquare in modules/world/npc_masks.go which takes absolute
// coords and applies *2+1.
//
// Drivers per TS: takeStep (PathingEntity.ts:220), Teleport
// (PathingEntity.ts:289), reorient (PathingEntity.ts:353,358),
// setInteraction (PathingEntity.ts:528). The setInteraction site
// (modules/world/npc_interaction.go:665) is the only one that ever
// passes instant=true.
func (n *Npc) focus(fx, fz int, instant bool) {
	n.faceAngleX = fx
	n.faceAngleZ = fz
	if instant {
		n.faceSquareX = fx
		n.faceSquareZ = fz
		n.masks |= rsbuf.NpcMaskFaceCoord
	}
}

// unfocus restores the default-south face-angle. Mirrors TS
// PathingEntity.unfocus (Engine-TS/src/engine/entity/PathingEntity.ts:338-341).
// No mask emit — TS unfocus leaves coordmask alone (faceAngle is the
// "where am I oriented" channel; mask is the wire signal, only fired
// from focus(instant=true) or FaceSquare).
//
// Caller: resetEntityForRespawn (modules/world/npc_registry.go), the
// goscape-shape equivalent of TS Npc.resetEntity(true) at Npc.ts:284.
func (n *Npc) unfocus() {
	n.faceAngleX = coordgrid.Fine(n.x, n.size)
	n.faceAngleZ = coordgrid.Fine(n.z-1, n.size)
}

// effectiveFaceCoord returns the fine coord the NPC should be shown facing on
// the wire: its active faceSquare when set, otherwise its resting orientation
// (faceAngle — default south via unfocus on spawn, or the last-movement
// direction). The rsbuf FACE_COORD payload is always forced into the NPC
// low-def (NpcInfo.lowdefinition), so a freshly-observed resting NPC whose faceSquare is
// unset (-1) must fall back to faceAngle; otherwise the client receives
// FACE_COORD(-1,-1) and orients the NPC to its own default (north-east) instead
// of south. Mirrors TS, which passes faceAngleX/Z to rsbuf as the orientation.
func (n *Npc) effectiveFaceCoord() (x, z int) {
	if n.faceSquareX == -1 && n.faceSquareZ == -1 {
		return n.faceAngleX, n.faceAngleZ
	}
	return n.faceSquareX, n.faceSquareZ
}

// reorient is the Npc-side per-tick refocus invoked from
// Server.processInfo before rsbuf compute. Mirrors TS
// PathingEntity.reorient at PathingEntity.ts:349-361. Same shape as
// (*Player).reorient.
func (n *Npc) reorient() {
	switch t := n.target.(type) {
	case *Player:
		n.focus(coordgrid.Fine(t.x, 1), coordgrid.Fine(t.z, 1), false)
	case *Npc:
		n.focus(coordgrid.Fine(t.x, t.size), coordgrid.Fine(t.z, t.size), false)
	default:
		_ = t
		if n.targetX != -1 && n.stepsTaken == 0 {
			n.focus(n.targetX, n.targetZ, false)
			n.targetX = -1
			n.targetZ = -1
		}
	}
}

// defaultMode returns the NPC's baseline mode — the stored
// NpcType.DefaultMode (opcode 210, default WANDER). Single source of truth
// used by NewNpc (initial targetOp) and resetDefaults (revert targetOp).
// Mirrors TS, which reads type.defaultmode directly (Npc.ts:100, 414); it
// does NOT re-derive the mode from patrol/wander config.
func (n *Npc) defaultMode() int {
	if n.typ == nil {
		return objtype.NPCModeNone
	}
	return n.typ.DefaultMode
}

// clearPatrol resets the patrol-tick countdown so the NPC immediately
// resumes patrol-pathing on the next tick. Mirrors TS Npc.clearPatrol at
// Engine-TS/.../Npc.ts:377-379.
//
// Called by the NPC_SETMODE script handler when the new mode is PATROL
// (NAI-36).
func (n *Npc) clearPatrol() {
	n.nextPatrolTick = -1
}
