package world

import (
	"fmt"
	"strconv"

	"github.com/zsrv/goscape/pkg/coordgrid"
	entitypkg "github.com/zsrv/goscape/pkg/entity"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/pathfinder/collision"
	"github.com/zsrv/goscape/pkg/pathfinder/reach"
	"github.com/zsrv/goscape/pkg/script"
)

// InteractionKind distinguishes engine-triggered from script-queued
// interactions. S6a wired InteractionEngine for wire clicks (OpLoc,
// OpNpc, etc.). S6v wired InteractionScript as the kind set by
// p_op_loc / p_op_npc script opcodes. Both kinds fire the same AP/OP
// trigger dispatch via processInteraction — the kind is metadata for
// provenance, not a gate on trigger-firing.
type InteractionKind int

const (
	InteractionEngine InteractionKind = iota
	InteractionScript
)

// Sentinel targetOp values for non-op-numbered T/U interaction variants.
// OpLoc1..5/OpNpc1..5 use op = 1..5 (the op slot clicked); T/U variants
// use these sentinels so fireXxxTriggerYyy can dispatch to the correct
// single-trigger (e.g. APLOCT, OPNPCU). The targetOp interpretation is
// per-entity-type: tryFireXxxTrigger type-switches on p.target first,
// then each branch reads targetOp independently. Distinct NPC values
// (8, 9) chosen for clarity — reusing 6, 7 is safe via type-switch
// but less self-documenting.
const (
	targetOpLocT    = 6  // APLOCT / OPLOCT dispatch marker
	targetOpLocU    = 7  // APLOCU / OPLOCU dispatch marker
	targetOpNpcT    = 8  // APNPCT / OPNPCT dispatch marker (S6o)
	targetOpNpcU    = 9  // APNPCU / OPNPCU dispatch marker (S6o)
	targetOpPlayerT = 10 // APPLAYERT / OPPLAYERT dispatch marker (NAI-40)
	targetOpPlayerU = 11 // APPLAYERU / OPPLAYERU dispatch marker (NAI-40)
	targetOpObjT    = 12 // APOBJT / OPOBJT dispatch marker (NAI-50)
	targetOpObjU    = 13 // APOBJU / OPOBJU dispatch marker (NAI-50)
)

// sendUnsetMapFlag clears the client's pending map-click indicator.
func sendUnsetMapFlag(p *Player) {
	p.writeOut(gameserver.OpUnsetMapFlag, nil)
}

// unsetMapFlag clears the player's waypoint queue and emits the
// OpUnsetMapFlag packet. Mirrors TS Player.unsetMapFlag
// (Engine-TS/.../Player.ts:2169-2172) — the bundled
// clearWaypoints + write helper. Distinct from the wire-only
// sendUnsetMapFlag(p), which is preserved for decode-time handler
// call sites that already manage waypoint state inline.
//
// Per memory ts_helper_method_bundles.md: when porting a TS site
// that calls unsetMapFlag(), use this method, not sendUnsetMapFlag.
func (p *Player) unsetMapFlag() {
	p.waypointIndex = -1
	sendUnsetMapFlag(p)
}

// SetInteraction anchors the interaction state machine on a target entity.
// The com parameter carries:
//   - OpLocT/OpNpcT/OpObjT/OpPlayerT: spellCom (UI component ID of the spell).
//   - OpPlayerU: useObj (the obj/item ID used on the target player; NAI-62
//     producer fix per TS OpPlayerUHandler.ts:77).
//   - OpLoc1..5 / OpNpc1..5 / OpObj1..5 / OpLocU / OpNpcU / OpObjU: -1.
//
// Storage canonicalises com=0 → -1 (NAI-62, matching TS truthy
// PathingEntity.ts:520) so the lookup-side != -1 override check in
// resolveTriggerTypeId behaves identically to TS !== -1.
//
// faceEntity is NOT written here — ee28c1aa @2e3bcf43 removed the
// Player/Npc faceEntity arms from setInteraction; facing is derived
// per-tick from the target by setFaceEntity() (face_entity.go). (The
// NAI-41 contact-time→SetInteraction-time migration is superseded by
// that per-tick derivation.)
//
// e31a8719 @4c95f87e: SetInteraction no longer calls focus() at all —
// facing only changes during the entity's own turn (reorientEntity() for
// a pathing target, reorient() for loc/obj target). For a Loc/Obj target,
// targetX/targetZ are still cached here (TS PathingEntity.ts:549-552)
// for reorient() to consume once the player stops moving. Mirrors
// (*Npc).SetInteraction at modules/world/npc_interaction.go.
func (p *Player) SetInteraction(kind InteractionKind, target entity, op, com int) bool {
	// TS PathingEntity.setInteraction (PathingEntity.ts:534-537 @1d25566c):
	//
	//	if (!target.isValid(this instanceof Player ? this.hash64 : undefined)) {
	//	    return false;
	//	}
	//
	// An interaction is never set on a target that is already invalid — a
	// dead or delayed npc, a removed loc, an obj that has been picked up or
	// is not visible to this player, a player who is logging out or
	// invisible. goscape set it regardless and relied on next tick's
	// validateTarget to clear it, by which time the click had already
	// cancelled whatever the player was doing and started them walking.
	if !p.targetIsValid(target) {
		return false
	}

	p.target = target
	p.targetOp = op
	// TS PathingEntity.ts:520 truthy: com=0 → -1. Lookup-side checks
	// use != -1, so canonicalising at storage means a single sentinel
	// reaches resolveTriggerTypeId.
	if com == 0 {
		p.targetSubject.com = -1
	} else {
		p.targetSubject.com = com
	}
	// targetSubject.typ snapshot for changetype detection in validateTarget
	// (TS PathingEntity.ts:521-526 — targetSubject.type = target.type for
	// Npc/Loc/Obj, else -1). interaction-2: the player path previously left
	// typ untouched, so Npc/Player targets retained a leftover typ from a
	// prior interaction. Mirrors (*Npc).SetInteraction (npc_interaction.go).
	// For Loc/Obj this also re-asserts what the OpLoc/OpObj handlers snapshot
	// afterwards (identical value); the Npc and non-typed cases are new.
	//
	// Loc/Obj additionally snapshot x/z/level, which locStillValid and
	// objStillValid use to re-find the entity in its zone on later ticks.
	// Only the engine click handlers used to set them, so a SCRIPT-initiated
	// interaction — p_oploc / p_opobj, which reach here via StopAction() →
	// ClearInteraction() and so arrive with the fields reset to -1 — left the
	// re-armed interaction pointing at zone (-1,-1,-1). The next tick's
	// locStillValid missed and cleared the interaction with no message. That
	// silently broke every content loop that sustains itself by re-arming
	// from inside its own OP trigger, woodcutting's [oploc3,_tree] included.
	switch t := target.(type) {
	case *Npc:
		p.targetSubject.typ = t.typeId
	case *entitypkg.Loc:
		p.targetSubject.typ = t.Type()
		p.targetSubject.x, p.targetSubject.z, p.targetSubject.level = t.Coords()
	case *entitypkg.Obj:
		p.targetSubject.typ = t.Type
		p.targetSubject.x, p.targetSubject.z, p.targetSubject.level = t.Coords()
	default:
		p.targetSubject.typ = -1
	}
	p.interactionKind = kind
	// TS PathingEntity.ts:517-518: setInteraction resets ONLY apRange + apRangeCalled.
	// goscape previously also reset interacted/repathed here as belt-and-braces;
	// interaction-6 closed that gap by making ResetMasks reset interacted per-tick
	// (TS PathingEntity.ts:587), so the non-TS resets here are now redundant.
	// `repathed` has no production reader (NAI-98 retired its gate) and no
	// production writer, so it stays at its zero-value (false) for the lifetime
	// of every Player — the field is vestigial.
	p.apRange = 10
	p.apRangeCalled = false

	// Upstream #100 (@dee467c8) deleted the f0ccbe8a SCRIPT-interaction
	// allowRepath set-site (TS PathingEntity.ts:533-536) along with the whole
	// AllowRepath mechanism — the "I can't reach that!" fix.

	// Setting an interaction no longer focus()es here — facing only
	// changes during the entity's own turn (reorientEntity() for a
	// pathing target, reorient() for loc/obj; both from processPlayers /
	// Npc.turn). For non-pathing targets we still record targetX/Z for
	// reorient() to consume. TS PathingEntity.ts @4c95f87e
	// (setInteraction, e31a8719). Mirrors (*Npc).SetInteraction at
	// modules/world/npc_interaction.go.
	// (Consumer is (*Player).reorient at modules/world/movement.go, NAI-66.)
	switch target.(type) {
	case *entitypkg.Loc, *entitypkg.Obj:
		tx, tz, _ := target.Coords()
		tw, tl := targetWidthLength(target)
		p.targetX = coordgrid.Fine(tx, tw)
		p.targetZ = coordgrid.Fine(tz, tl)
	}
	return true
}

// validateTarget enforces per-tick target validity for the player
// interaction loop. Mirrors TS Player.validateTarget
// (Engine-TS/.../Player.ts:1186-1198) — three gates, any failure of which
// makes the caller clearInteraction()+unsetMapFlag():
//  1. same level,
//  2. changetype for Npc/Loc targets (targetSubject.typ snapshot vs the
//     target's current type — catches a mid-interaction morph),
//  3. the polymorphic target.isValid(hash64): Npc → !dead && !delayed
//     (TS Npc.isValid), Obj → private-reveal + count keyed on this player's
//     hash64 (TS Obj.isValid(hash64)),
//     else the intrinsic Entity.isValid (Player loggingOut/visibility,
//     Loc/other isActive).
//
// Gate 2 reads p.targetSubject.typ, snapshotted by SetInteraction. This is
// the player counterpart of (*Npc).validateTarget (npc_interaction.go);
// the player path additionally honours the obj reveal hash64 because, unlike
// an NPC, a player is an observer with a hash64. interaction-1.
func (p *Player) validateTarget() bool {
	if p.target == nil {
		return false
	}

	// Gate 1: same level (TS L1188).
	_, _, tlevel := p.target.Coords()
	if tlevel != p.level {
		return false
	}

	// Gate 2: changetype for Npc/Loc (TS L1193).
	switch t := p.target.(type) {
	case *Npc:
		if p.targetSubject.typ != t.typeId {
			return false
		}
	case *entitypkg.Loc:
		if p.targetSubject.typ != t.Type() {
			return false
		}
	}

	// Gate 3: target.isValid(hash64) (TS L1197).
	return p.targetIsValid(p.target)
}

// targetIsValid is TS `target.isValid(this.hash64)` for a player looking at
// target — shared by SetInteraction's entry gate and validateTarget.
func (p *Player) targetIsValid(target entity) bool {
	switch t := target.(type) {
	case nil:
		return false
	case *Npc:
		// TS Npc.isValid (Npc.ts:370-375): !delayed && isActive.
		return !t.dead && !t.delayed
	case *entitypkg.Obj:
		// TS Obj.isValid(hash64) (Obj.ts:52-62): private-reveal + count.
		return t.IsValidFor(p.Hash64())
	default:
		// Player → !loggingOut && visibility==DEFAULT && isActive;
		// Loc/other → intrinsic isActive (TS Entity.isValid base).
		return target.IsValid()
	}
}

// ClearInteraction resets interaction state to idle.
//
// Mirrors TS PathingEntity.clearInteraction (PathingEntity.ts:550-555):
// target, targetOp, the targetSubject identity snapshot, apRange, and
// apRangeCalled are reset. goscape's targetSubject additionally carries the
// loc/obj x/z/level snapshot (written by handler_oploc/handler_opobj for
// locStillValid/objStillValid), so all five fields reset to -1 — interaction-4
// (TS resets only {type:-1, com:-1}; the x/z/level extension is goscape's).
//
// interacted/repathed are NOT reset here — the per-tick reset of `interacted`
// now lives in ResetMasks (interaction-6), matching TS PathingEntity.ts:587.
// `repathed` is vestigial (no production reader since NAI-98, no production
// writer ever).
func (p *Player) ClearInteraction() {
	p.target = nil
	p.targetOp = -1
	p.targetSubject.typ = -1
	p.targetSubject.x = -1
	p.targetSubject.z = -1
	p.targetSubject.level = -1
	p.targetSubject.com = -1
	p.apRange = 10 // S6l: reset to default (TS PathingEntity.ts:554)
	p.apRangeCalled = false
}

// isFollowOp reports whether the current interaction is in chase-the-target
// mode. TS Player.ts:1205: followOp = targetOp == APPLAYER3 || OPPLAYER3.
// Goscape's targetOp is the raw op slot 1..4 (interaction.go:56), so a
// single equality check covers both AP and OP variants of slot 3. Player
// targets only — OPLOC/OPNPC/OPOBJ slot-3 ops are unrelated to the
// player→player chase semantics.
func isFollowOp(p *Player) bool {
	if p.targetOp != 3 {
		return false
	}
	_, ok := p.target.(*Player)
	return ok
}

// interactTickState carries per-tick interaction state from the pre-move
// pass to the post-move pass (see the Player.interactTick field comment).
type interactTickState struct {
	// active is true when processInteractionPreMove ran (the player is
	// wired to a server) and did NOT already finalize via the
	// validateTarget-failure clear, which is a `return` out of TS
	// processInteraction. Only then does the post-move pass run.
	active bool
	// hadTarget records whether the player had an interaction target on
	// entry. The pass runs either way — TS processInteraction is not
	// conditional on a target — but the NodeDebug "interaction tick" frame
	// is only meaningful (and only emitted) when there was one.
	hadTarget        bool
	interacted       bool
	followOp         bool
	initialTarget    entity
	initialTargetX   int
	initialTargetZ   int
	opTriggerPresent bool
	apTriggerPresent bool
}

// processInteraction is TS Player.processInteraction (Player.ts:1247-1313
// @1d25566c), movement included:
//
//	pre-step interact
//	if (!interacted) {
//	    path recompute, walktrigger, stun clear
//	    this.updateMovement();
//	    post-step interact
//	}
//	nextTarget pop / auto-clear, tail map-flag clear
//
// updateMovement runs ONLY inside `if (!interacted)`: on a tick whose
// pre-step interaction succeeds the player does not move, even if the
// script that just ran queued waypoints (p_walk and friends take effect next
// tick). It is also skipped when validateTarget fails, which is a `return`
// out of the whole method.
//
// It is called once per player from Server.processPlayers, in the player's
// own turn. The Pre/PostMove halves exist so that the interact arms can be
// read, and tested, on either side of the movement step.
func (p *Player) processInteraction() {
	p.processInteractionPreMove()
	st := &p.interactTick
	if !st.active {
		// validateTarget failed (TS `return`), or a fixture without a server.
		return
	}
	if !st.interacted {
		p.resolveMovement()
	}
	p.processInteractionPostMove()
}

// processInteractionPreMove is the part of TS Player.processInteraction that
// runs BEFORE updateMovement (Player.ts:1200-1240): the unconditional top
// writes, entry guards, level-mismatch clear, the pre-step interact arm, and
// the path recompute / walktrigger / stun-clear of the post-step arm's head.
//
// In the production tick this runs as its own pass BEFORE processPathing, so
// the pre-step interact fires at the player's PRE-movement position — which
// is what lets a player who clicks an NPC already within range attack from
// where they stand instead of stepping to contact first. State needed by the
// post-move pass is stashed on p.interactTick.
func (p *Player) processInteractionPreMove() {
	// TS L1201-1203 — unconditional top writes. These fire every tick
	// for every player regardless of target/canAccess state. The
	// followX/Z refresh is required for player-follow: a follower's
	// pathToPathingTarget arm reads the leader's followX/Z, so the leader
	// must update them even when they have no target of their own (NAI-174).
	p.followX = p.lastStepX
	p.followZ = p.lastStepZ
	p.nextTarget = nil
	p.interactTick = interactTickState{}

	if p.client == nil || p.client.server == nil {
		return
	}
	s := p.client.server
	// NOTE: there is deliberately no `if p.target == nil { return }` here.
	// TS Player.processInteraction (Player.ts:1247-1313 @1d25566c) runs its
	// `if (!interacted) { ... }` block for EVERY player every tick, target or
	// not: pathToPathingTarget() (a no-op without a pathing target), then
	//
	//	if (this.hasWaypoints() && this.canAccess()) { this.processWalktrigger(); }
	//
	// then updateMovement(), and after it the tail map-flag clear. goscape
	// used to return early for target-less players, so a walktrigger set on
	// a player who was simply WALKING — the freeze/stun/bind scripts set
	// `walktrigger(frozen)` and rely on [walktrigger,frozen] to stop the
	// player — never fired until their next click: a frozen player carried
	// on to their destination. With node_client_routefinder off, plain
	// walking never fired walktriggers at all (TS MoveClickHandler does not
	// fire them at click time in that mode).
	hadTarget := p.target != nil
	p.interactTick.hadTarget = hadTarget
	// interaction-7: the goscape-only `delayed && currentTick<delayedUntil`
	// short-circuit that used to live here pre-empted the post-step HEAD
	// (TS Player.ts:1227-1239) for a delayed player, skipping
	// pathToPathingTarget's followOp chase recompute (TS L1039-1042) and
	// the L1237 exhaustion clear. TS only gates the INTERACT arms on
	// canAccess (L1210, L1244); the post-step HEAD runs unconditionally
	// on !interacted. The pre-step arm's CanAccess() gate below (and the
	// post-move pass's matching gate) handle the actually-delayed case
	// TS-faithfully via the existing canAccess gates — no goscape-side
	// short-circuit is needed. Pinned by
	// TestProcessInteraction_CanAccessGate_Delayed_FollowOp_PathRecomputed.

	// NAI-79 Stage 1 — pre-step state capture for Frame B emit (post-move
	// pass). Trigger-lookup capture is gated on NodeDebug to avoid the
	// per-tick hot-path cost when instrumentation is disabled.
	p.interactTick.active = true
	if hadTarget {
		p.interactTick.initialTarget = p.target
		p.interactTick.initialTargetX, p.interactTick.initialTargetZ, _ = p.target.Coords()
		if s.cfg.NodeDebug {
			p.interactTick.opTriggerPresent = getOpTrigger(p, s) != nil
			p.interactTick.apTriggerPresent = getApTrigger(p, s) != nil
		}
	}
	p.lastInteractBranchPre = 0
	p.lastInteractBranchPost = 0
	p.interactCallSlot = 0

	followOp := isFollowOp(p)
	p.interactTick.followOp = followOp

	interacted := false

	// Pre-step interact arm (TS L1209-1224). Gated on target + CanAccess
	// so a modal/protected/delayed state preserves the interaction across
	// the tick (TS L1210 mirror; NAI-155).
	if p.target != nil && p.CanAccess() {
		// validateTarget (TS L1212-1218): level / changetype / isValid.
		// On any failure TS clears the interaction, unsets the map flag, and
		// returns from processInteraction. In goscape's pre/post split that
		// means finalizing the tick here — emit Frame B and deactivate the
		// interactTick so the post-move pass does not re-run or double-emit.
		// interaction-1: previously only the level gate was ported, as an
		// inline check ahead of (and outside) this CanAccess gate.
		if !p.validateTarget() {
			p.ClearInteraction()
			p.unsetMapFlag()
			emitInteractionTickFrame(s, p, true, p.interactTick.initialTarget,
				p.interactTick.initialTargetX, p.interactTick.initialTargetZ,
				p.interactTick.opTriggerPresent, p.interactTick.apTriggerPresent,
				false /*interactedFinal*/)
			p.interactTick.active = false
			return
		}
		// TS Player.ts:1266-1268 (f0ccbe8a): the pre-step walktrigger fires
		// only under NODE_CLIENT_ROUTEFINDER (&& !followOp). Non-routefinder
		// servers still fire walktriggers via the unconditional
		// hasWaypoints+canAccess call in the post-step head below (TS
		// L1279-1281).
		if s.cfg.NodeClientRoutefinder && !followOp {
			p.processWalktrigger()
		}
		p.interactCallSlot = 0
		interacted = p.tryInteract(false)
	}

	// Post-step arm HEAD (TS L1227-1239), which runs BEFORE updateMovement.
	// Skipped when pre-step interacted.
	if !interacted {
		// Recalc path (TS L1228-1229).
		p.pathToPathingTarget()

		// Process walktrigger if waypoints exist AND CanAccess (TS L1232).
		if p.hasWaypoints() && p.CanAccess() {
			p.processWalktrigger()
		}

		// followOp + waypoint exhaustion → clear (TS L1237-1239).
		if !p.hasWaypoints() && followOp {
			p.ClearInteraction()
		}
	}

	p.interactTick.interacted = interacted
}

// processInteractionPostMove is the part of TS Player.processInteraction that
// runs AFTER updateMovement (Player.ts:1242-1268): the post-step interact arm
// (which now sees the player's POST-movement position), the nextTarget pop /
// auto-clear, the tail mapflag clear, and the Frame B emit. Runs as its own
// pass AFTER processPathing in the production tick.
func (p *Player) processInteractionPostMove() {
	st := &p.interactTick
	if !st.active {
		return
	}
	if p.client == nil || p.client.server == nil {
		return
	}
	s := p.client.server
	interacted := st.interacted
	followOp := st.followOp

	// Post-step interact (TS L1244-1252). Gated on CanAccess: when a
	// modal/protected/delayed state transiently blocks interaction,
	// PRESERVE the anchor — do NOT fire "I can't reach!" + Clear.
	if !interacted {
		if p.target != nil && p.CanAccess() && !followOp {
			p.interactCallSlot = 1
			interacted = p.tryInteract(p.stepsTaken == 0)
			// TS Player.ts:1293-1297 (f0ccbe8a adds !apRangeCalled): an AP
			// script that called p_aprange this tick keeps the interaction
			// alive instead of terminating with "I can't reach that!".
			if !interacted && !p.apRangeCalled && !p.hasWaypoints() && p.stepsTaken == 0 {
				p.MessageGame("I can't reach that!")
				p.ClearInteraction()
			}
		}
	}

	// nextTarget pop + auto-clear (TS L1255-1263). When an OP/AP trigger
	// script called p_op_* mid-trigger, the fire helpers captured the
	// script-set target into p.nextTarget; pop it here. Otherwise,
	// auto-clear the interaction. NAI-68/NAI-69.
	if p.nextTarget != nil {
		p.target = p.nextTarget
	} else if interacted && !p.apRangeCalled {
		p.ClearInteraction()
	}

	// Tail mapflag clear (TS Player.ts:1310-1312). When the player has
	// consumed at least one step this tick and no waypoints remain, clear
	// the client's pending map-click indicator. Like the rest of the tail it
	// applies to target-less players too: this is what removes the flag when
	// an ordinary walk reaches its destination.
	if !p.hasWaypoints() && p.stepsTaken > 0 {
		sendUnsetMapFlag(p)
	}

	// NAI-79 Stage 1 — Frame B emit at tail (NodeDebug-gated internally);
	// only when the tick started with an interaction target.
	if st.hadTarget {
		emitInteractionTickFrame(s, p, true, st.initialTarget,
			st.initialTargetX, st.initialTargetZ, st.opTriggerPresent,
			st.apTriggerPresent, interacted)
	}
}

// hasWaypoints reports whether the player has an active waypoint queue.
// Goscape's convention: waypointIndex == -1 means no path; >= 0 means
// active. Mirrors TS Player.hasWaypoints(); the predicate is consumed by
// processInteraction's pre/post-step arms.
func (p *Player) hasWaypoints() bool {
	return p.waypointIndex >= 0
}

// processWalktrigger is the per-tick walktrigger consumption hook
// invoked by processInteraction's pre-step and post-step arms. Looks up
// the queued script id, clears the field BEFORE the script-found check
// (TS clear-before-check semantics at Player.ts:1064), then dispatches
// via runScript with protect=true. Mirrors TS Player.processWalktrigger
// at Player.ts:1057-1070.
//
// The !p.protectedScriptActive() gate is TS L1062 !this.protect: the
// player's own flag (see Player.protect).
func (p *Player) processWalktrigger() {
	if p.walktrigger == -1 || p.delayed || p.protectedScriptActive() {
		return
	}
	if p.client == nil || p.client.server == nil {
		return
	}
	s := p.client.server
	sf := s.scriptProvider.GetByID(uint32(p.walktrigger))
	p.walktrigger = -1
	if sf == nil {
		return
	}
	// TS: `this.runScript(script, true)` (Player.ts:1114 @1d25566c) —
	// runScript, NOT executeScript. See runScriptDiscardingSuspend.
	s.runScriptDiscardingSuspend(sf, p, script.TriggerWalkTrigger)
}

// targetIsUseWith reports whether the interaction uses an inventory item on
// its target: TS targetOp === APPLAYERU, APNPCU, APLOCU or APOBJU.
func (p *Player) targetIsUseWith() bool {
	switch p.targetOp {
	case targetOpPlayerU, targetOpNpcU, targetOpLocU, targetOpObjU:
		return true
	}
	return false
}

// hasLastUseItem is `this.getInventory(InvType.INV)?.hasAt(this.lastUseSlot,
// this.lastUseItem)`: false as well for a player who has no main inventory.
func (p *Player) hasLastUseItem(s *Server) bool {
	if s.invTypes == nil {
		return false
	}
	inv := p.invs[s.invTypes.Inv]
	return inv != nil && inv.HasAt(p.lastUseSlot, p.lastUseItem)
}

// tryInteract is the contact/approach-distance dispatch unifying the
// OP and AP arms that processInteraction previously inlined. Mirrors
// LostCityRS/Engine-TS Player.tryInteract at Player.ts:1113-1184.
//
// 4-branch dispatch (after NAI-78). Resolves opTrigger/apTrigger via
// getOpTrigger/getApTrigger (interaction_trigger.go) at entry, then
// dispatches:
//
//  1. opTrigger != nil && (PathingEntity || allowOpScenery) && operable
//     → fire OP, return true.
//  2. apTrigger != nil && approach
//     → fire AP, return true (or false on NAI-69 same-tick retry).
//  3. approach (apTrigger nil)
//     → apRange=-1, return false. Allows processInteraction's post-step
//     to run pathToTarget + tryInteract(allowOpScenery=true).
//  4. (PathingEntity || allowOpScenery) && operable (opTrigger nil)
//     → defaultOp NIH ("Nothing interesting happens." + clear waypoints),
//     return true.
//
// Fixes NAI-78 root cause: pre-NAI-78, the 2-branch shape returned true
// from the AP block even when no AP script existed, which gated the
// post-step branch off and let the auto-clear nuke the anchor — the
// Tutorial Island RS Guide door symptom. Branch 3's `return false`
// closure is the load-bearing change.
//
// allowOpScenery gates branches 1 and 4 for non-PathingEntity targets
// (Loc, Obj). Mirrors TS Player.tryInteract(allowOpScenery: boolean).
// Callers:
//   - pre-step (always false): scenery OP blocked before movement
//   - post-step (stepsTaken==0): scenery OP allowed only if no walk
//
// NPC side equivalent: (*Npc).tryInteract(s, allowOpScenery bool)
// at npc_interaction.go:247.
func (p *Player) tryInteract(allowOpScenery bool) bool {
	// NAI-155 closes NAI-78-D-HASINTERACTION-GUARD's CanAccess half:
	// CanAccess gate lifted to processInteraction call sites (TS L1210/
	// L1244 parity). Inner guard now matches TS Player.ts:1114 minus
	// canAccess: target presence + HasInteraction (follow-op filter).
	// Production callers (interaction.go:249, 269) gate CanAccess at the
	// call site; no other production caller of (*Player).tryInteract
	// exists per NAI-155 controller-preflight enumeration.
	if p.target == nil || !p.HasInteraction() {
		recordTryInteractBranch(p, 0) // NAI-79 Stage 1 (combined early-return)
		return false
	}
	srv := p.client.server

	opTrigger := getOpTrigger(p, srv)
	apTrigger := getApTrigger(p, srv)

	// TS Player.tryInteract (Player.ts:1167-1173 @fba2f4a3): the item being
	// used on the target has to be where it was when the player clicked. It
	// may have left the slot while they walked over.
	if p.targetIsUseWith() && !p.hasLastUseItem(srv) {
		p.ClearInteraction()
		recordTryInteractBranch(p, 0)
		return false
	}

	tx, tz, _ := p.target.Coords()
	tw, tl := approachTargetSize(p.target)
	operable := inOperableDistance(p, p.target)

	isPathing := false
	switch p.target.(type) {
	case *Npc, *Player:
		isPathing = true
	}

	// TS PathingEntity.inApproachDistance (PathingEntity.ts:405, player/else
	// branch) is `distanceTo(...) <= range && isApproached(...)`. The free
	// inApproachDistance below is the range half; approachHasLineOfSight is the
	// LoS half (M1 — the player side previously omitted it and could fire AP
	// through walls; the NPC branch already gated). Short-circuits: when the
	// range half is false (incl. apRange<=0) LoS is never evaluated, so no
	// gamemap call happens when no AP script exists. isPathing gates the
	// footprint-overlap bail per TS PathingEntity.ts:395 (npc-ai-5 /
	// pathing-5 / interaction-5).
	approach := inApproachDistance(p.x, p.z, tx, tz, tw, tl, effectiveApRange(p), isPathing) &&
		p.approachHasLineOfSight(tx, tz, tw, tl)

	// Branch 1 — OP fire (TS Player.ts:1123). Fire is unconditional per
	// TS — the Go-only interactionFired gate that previously wrapped this
	// call was removed in NAI-218 (TS-parity restore); intra-tick re-fire
	// is already prevented by processInteraction's `if !interacted`
	// post-step gate.
	if opTrigger != nil && (isPathing || allowOpScenery) && operable {
		p.interacted = true
		tryFireOpTrigger(p)
		recordTryInteractBranch(p, 1) // NAI-79 Stage 1
		return true
	}

	// Branch 2 — AP fire (TS Player.ts:1139). Fire is unconditional per
	// TS (interactionFired removed in NAI-218).
	if apTrigger != nil && approach {
		p.interacted = true
		tryFireApTrigger(p)
		// NAI-69 same-tick retry (TS Player.ts:1158-1167). When the AP
		// script set apRangeCalled and did not call p_op_* (no nextTarget),
		// return false so processInteraction's post-step path-then-retry
		// arm re-enters and can fire AP again at the new range.
		if p.nextTarget == nil && p.apRangeCalled {
			recordTryInteractBranch(p, 2) // NAI-79 Stage 1 (retry-no-op)
			return false
		}
		recordTryInteractBranch(p, 2) // NAI-79 Stage 1
		return true
	}

	// Branch 3 — default-AP no-op (TS Player.ts:1173-1175).
	// Player is in approach distance but no [ap…] script exists.
	// Force apRange = -1 so the AP block can never re-enter on this
	// interaction, then return false to let processInteraction's
	// post-step branch run (pathToTarget → walktrigger → post-step
	// tryInteract with allowOpScenery=true so branch 1 can fire OP).
	if approach {
		p.apRange = -1
		recordTryInteractBranch(p, 3) // NAI-79 Stage 1
		return false
	}

	// Branch 4 — default-OP NIH (TS Player.ts:1179-1182).
	if (isPathing || allowOpScenery) && operable {
		defaultOp(p, opTrigger, apTrigger)
		recordTryInteractBranch(p, 4) // NAI-79 Stage 1
		return true
	}

	recordTryInteractBranch(p, 0) // NAI-79 Stage 1 (fallthrough)
	return false
}

// defaultOp implements the NIH (Not-Implemented-Here) fallback fired by
// tryInteract branch 4 when the player reaches operable distance but no
// [op…] script is registered. Mirrors LostCityRS/Engine-TS
// Player.ts:1072-1097.
//
// NAI-147 T4 closed NAI-78-D-DEBUG-MSG-DEFERRED: under cfg.NodeDebug
// (TS !NODE_PRODUCTION analogue) and both triggers nil, emit the TS
// L1076-1093 debug chat.
//
// NAI-148 closed NAI-147-D-TRIGGER-NAME-NUMERIC: trigger name now
// resolved via tsTriggerForOpFire(p.target, p.targetOp).String() —
// emits TS-faithful lowered name (e.g. "opnpc1") instead of the
// numeric `targetOp+7` form. tsTriggerForOpFire bridges goscape's
// op-slot/sentinel namespace to TS's AP*/OP* ServerTriggerType.
func defaultOp(p *Player, opTrigger, apTrigger *script.ScriptFile) {
	if p.client != nil && p.client.server != nil {
		s := p.client.server
		if s.cfg.NodeDebug && opTrigger == nil && apTrigger == nil {
			debugname := defaultOpDebugname(p, s)
			trigger := tsTriggerForOpFire(p.target, p.targetOp)
			p.MessageGame(fmt.Sprintf("No trigger for [%s,%s]", trigger, debugname))
		}
	}
	p.MessageGame("Nothing interesting happens.")
	p.waypointIndex = -1 // TS Player.ts:1096 — clearWaypoints()
}

// defaultOpDebugname mirrors TS Player.ts:1077-1090 fan-out, returning
// a human-readable name for the player's current target. Used only by
// defaultOp's NodeDebug-gated chat. Internal — not exported.
func defaultOpDebugname(p *Player, s *Server) string {
	switch tgt := p.target.(type) {
	case *Npc:
		if tgt.typ != nil && tgt.typ.DebugName != "" {
			return tgt.typ.DebugName
		}
		return strconv.Itoa(tgt.typeId)
	case *entitypkg.Loc:
		typeId := tgt.Type()
		if s.locTypes != nil && typeId >= 0 && typeId < len(s.locTypes.Configs) {
			if lt := s.locTypes.Configs[typeId]; lt != nil && lt.DebugName != "" {
				return lt.DebugName
			}
		}
		return strconv.Itoa(typeId)
	case *entitypkg.Obj:
		if s.objTypes != nil && tgt.Type >= 0 && tgt.Type < len(s.objTypes.Configs) {
			if ot := s.objTypes.Configs[tgt.Type]; ot != nil && ot.DebugName != "" {
				return ot.DebugName
			}
		}
		return strconv.Itoa(tgt.Type)
	}

	// T-trigger com-branch (TS L1086). The `com != -1` guard applies
	// only to APNPCT in TS; APPLAYERT/APLOCT/APOBJT enter the com
	// branch unconditionally and fall through to the numeric
	// targetSubject form when com is -1.
	if (p.targetSubject.com != -1 && p.targetOp == targetOpNpcT) ||
		p.targetOp == targetOpPlayerT || p.targetOp == targetOpLocT ||
		p.targetOp == targetOpObjT {
		com := p.targetSubject.com
		if s.componentTypes != nil && com >= 0 && com < len(s.componentTypes.Configs) {
			if ct := s.componentTypes.Configs[com]; ct != nil && ct.ComName != "" {
				return ct.ComName
			}
		}
		return strconv.Itoa(com)
	}

	// targetSubject.typ override branch (TS L1088 — TS field name `type`,
	// goscape field name `typ` per player.go:143).
	if p.targetSubject.typ != -1 {
		typ := p.targetSubject.typ
		if s.objTypes != nil && typ >= 0 && typ < len(s.objTypes.Configs) {
			if ot := s.objTypes.Configs[typ]; ot != nil && ot.DebugName != "" {
				return ot.DebugName
			}
		}
		return strconv.Itoa(typ)
	}

	return "_"
}

// tsTriggerForOpFire returns the TS-faithful OP* ServerTriggerType for the
// given target/targetOp pair, used only by defaultOp's debug chat
// (NodeDebug-gated).
//
// TS Player.ts:1093 emits ServerTriggerType[targetOp+7] where targetOp is
// the AP* trigger set by setInteraction; +7 maps AP* -> OP*. Goscape stores
// targetOp as an op-slot int (1..5) or one of the targetOp{Loc,Npc,Player,Obj}
// {T,U} sentinels (interaction.go:36-45). This helper bridges both namespaces.
//
// Sentinel matches dispatch by targetOp alone (TS L1086 — APNPCT/APPLAYERT/
// APLOCT/APOBJT all evaluate independent of target type). Numeric op-slots
// disambiguate via target type. Returns ServerTriggerType(-1) when target is
// nil or unrecognised, or targetOp is out-of-range — goscape defensive; TS
// would throw via `undefined.toLowerCase()` (DEVIATION-NAI-148-D-OPFIRE-FALLBACK).
func tsTriggerForOpFire(target entity, targetOp int) script.ServerTriggerType {
	switch targetOp {
	case targetOpLocT:
		return script.TriggerOpLocT
	case targetOpLocU:
		return script.TriggerOpLocU
	case targetOpNpcT:
		return script.TriggerOpNpcT
	case targetOpNpcU:
		return script.TriggerOpNpcU
	case targetOpPlayerT:
		return script.TriggerOpPlayerT
	case targetOpPlayerU:
		return script.TriggerOpPlayerU
	case targetOpObjT:
		return script.TriggerOpObjT
	case targetOpObjU:
		return script.TriggerOpObjU
	}
	if targetOp < 1 || targetOp > 5 {
		return script.ServerTriggerType(-1)
	}
	offset := script.ServerTriggerType(targetOp - 1)
	switch target.(type) {
	case *Npc:
		return script.TriggerOpNpc1 + offset
	case *entitypkg.Loc:
		return script.TriggerOpLoc1 + offset
	case *entitypkg.Obj:
		return script.TriggerOpObj1 + offset
	case *Player:
		return script.TriggerOpPlayer1 + offset
	}
	return script.ServerTriggerType(-1)
}

// inOperableDistance reports whether p is in contact range of target.
// Mirrors TS Player.inOperableDistance (Player.ts:1099-1111):
//   - Loc targets dispatch to pkg/pathfinder/reach.Reached for shape /
//     angle / forceapproach-aware reach (NAI-91).
//   - Obj targets dispatch to reach.Reached twice — locShape=-2
//     (reachedEntity) OR locShape=-1 (reachedObj). Same-tile pickup
//     succeeds via the locShape=-1 short-circuit at strategy.go:37
//     (NAI-152 B2). 1×1 Obj invariant: NewObj sets Width=Length=1
//     unconditionally (pkg/entity/obj.go:39).
//   - PathingEntity (Player, Npc) targets dispatch to reach.Reached with
//     locShape=-2 (reachedEntity) (NAI-173). reachRectangle1 has no
//     diagonal arm, so diagonally-adjacent entity targets reject —
//     TS-faithful semantic divergence from the pre-NAI-173 Chebyshev
//     fallback.
//
// target.level mismatch returns false (TS guard preserved at all arms).
//
// INVARIANT: pkg/entity/Loc.Width / Loc.Length store ABSOLUTE (un-rotated)
// dimensions — verified at modules/world/script_loc_ops.go:35-43 and
// pkg/gamemap/load.go:128. reach.Reached rotates internally via
// rotation.Rotate(locAngle, destWidth, destLength); no double-rotation.
func inOperableDistance(p *Player, target entity) bool {
	tx, tz, tlevel := target.Coords()
	if tlevel != p.level {
		return false
	}
	if loc, ok := target.(*entitypkg.Loc); ok {
		srv := p.client.server
		// goscape defensive: gamemap is always initialised by Server.Init in
		// production but may be nil in narrow unit tests that don't load map
		// data. Fall back to Chebyshev when absent so pre-NAI-91 tests that
		// don't exercise the shape-aware path continue to compile and run.
		if srv.gamemap == nil {
			return inOperableDistanceCheb(p.x, p.z, tx, tz)
		}
		flags := srv.gamemap.Pathfinder.Flags
		var fap int
		if cfg := srv.locTypeOrNil(loc.Type()); cfg != nil {
			fap = cfg.ForceApproach
		}
		return reach.Reached(flags, p.level, p.x, p.z, tx, tz,
			loc.Width, loc.Length, 1, loc.Angle(), loc.Shape(), fap)
	}
	if obj, ok := target.(*entitypkg.Obj); ok {
		// TS Player.ts:1110 — reachedEntity || reachedObj. Same-tile
		// pickup relies on the locShape=-1 short-circuit; reachedEntity
		// (locShape=-2) returns false on 1×1 same-tile because
		// ReachExclusiveRectangle's Collides() detects the src/dest
		// overlap and rejects (TS rsmod has identical semantics).
		srv := p.client.server
		if srv.gamemap == nil {
			return inOperableDistanceCheb(p.x, p.z, tx, tz)
		}
		flags := srv.gamemap.Pathfinder.Flags
		if reach.Reached(flags, p.level, p.x, p.z, tx, tz,
			obj.Width, obj.Length, p.Width(), 0, -2, 0) {
			return true
		}
		return reach.Reached(flags, p.level, p.x, p.z, tx, tz,
			obj.Width, obj.Length, p.Width(), 0, -1, 0)
	}
	if t, ok := target.(pathingEntity); ok {
		srv := p.client.server
		// goscape defensive: production sets gamemap in Server.Init; test
		// fixtures may construct a *Server without one. Fall through to
		// Chebyshev so those tests keep compiling.
		if srv.gamemap == nil {
			return inOperableDistanceCheb(p.x, p.z, tx, tz)
		}
		flags := srv.gamemap.Pathfinder.Flags
		// TS Player.ts:1104 — reachedEntity (locShape=-2, blockAccessFlags=0).
		// reach.Reached selects rectangleExclusiveStrategy → same-tile rejects
		// via Collides; orthogonal-adjacent passes when the src tile's
		// matching wall-flag is clear; diagonals reject (no rect1 diag arm).
		return reach.Reached(flags, p.level, p.x, p.z, tx, tz,
			t.Width(), t.Length(), p.Width(), 0, -2, 0)
	}
	// Defensive: target is neither *Loc nor *Obj nor pathingEntity (test
	// doubles only — production target is always one of those types).
	return inOperableDistanceCheb(p.x, p.z, tx, tz)
}

// inOperableDistanceCheb is the goscape-defensive Chebyshev≤1 fallback
// (excludes same-tile) used only by the nil-gamemap test-fixture paths in
// inOperableDistance and (*Npc).inOperableDistance. Production never
// reaches this since NAI-91 (Loc), NAI-152 B2 (Obj), and NAI-173
// (PathingEntity) cover all production target types via reach.Reached.
//
// (goscape defensive; TS skips this check.)
func inOperableDistanceCheb(px, pz, tx, tz int) bool {
	dx := px - tx
	if dx < 0 {
		dx = -dx
	}
	dz := pz - tz
	if dz < 0 {
		dz = -dz
	}
	if dx > 1 || dz > 1 {
		return false
	}
	return !(dx == 0 && dz == 0)
}

// inApproachDistance returns true when a 1x1 source at (px,pz) is within
// apRange tiles of the target footprint at (tx,tz) sized tw×tl. This is the
// RANGE half of TS PathingEntity.inApproachDistance; the LoS half is applied
// separately by (*Player).approachHasLineOfSight at the tryInteract call site
// (M1 closed the former DEVIATION S6l-D4 LoS omission).
// isPathingTarget gates the footprint-overlap bail per TS PathingEntity.ts:395:
// the "you are not within ap distance ... if you are underneath it" exclusion
// applies ONLY when the target is a PathingEntity (Player/Npc). For Loc/Obj
// targets TS skips the bail; a source standing on a Loc footprint or Obj tile
// is still in approach distance to fire its AP script (npc-ai-5 / pathing-5 /
// interaction-5).
//
// Distance is EDGE-aware (TS uses CoordGrid.distanceTo, not origin-corner
// Chebyshev). For a multi-tile target, origin distance > edge distance, so
// the old origin form made ranged/magic attackers approach (size-1) tiles
// too close before the AP could fire.
func inApproachDistance(px, pz, tx, tz, tw, tl, apRange int, isPathingTarget bool) bool {
	// No early-out on the range: TS is `CoordGrid.distanceTo(this, target) <=
	// range && isApproached(...)` (PathingEntity.ts:435 @1d25566c). A range
	// of 0 is satisfied at distance 0 — standing on a loc's footprint or an
	// obj's tile — and a negative range by nothing. goscape returned false
	// for every range <= 0.
	// TS PathingEntity.ts:395-398 — footprint-overlap bail gated on
	// PathingEntity target (see doc-comment above).
	if isPathingTarget && coordgrid.Intersects(px, pz, 1, 1, tx, tz, tw, tl) {
		return false
	}
	// TS PathingEntity.ts:404 — CoordGrid.distanceTo (edge-aware Chebyshev),
	// NOT origin-corner distance.
	return coordgrid.DistanceTo(px, pz, 1, 1, tx, tz, tw, tl) <= apRange
}

// approachHasLineOfSight is the player-side LoS half of TS
// PathingEntity.inApproachDistance (PathingEntity.ts:405, the else/non-Npc
// branch): isApproached(level, this.x, this.z, target.x, target.z, this.width,
// this.length, target.width, target.length), which forwards to
// rsmod.hasLineOfSight(..., CollisionFlag.PLAYER) (GameMap.ts:433-435).
//
// Unlike the NPC branch — where "LoS is always calculated backwards" so the
// source is the target and the dest is self ((*Npc).inApproachDistance) — the
// player branch casts FORWARD: source = self, dest = target. Go's
// HasLineOfSight collapses the source footprint to a scalar srcSize, lossless
// here because the player is always square 1×1 (p.Width()).
//
// A nil server/gamemap short-circuits to gate-pass, mirroring
// (*Npc).inApproachDistance's NAI-12 error handling so headless tests without a
// map are not gated.
func (p *Player) approachHasLineOfSight(tx, tz, tw, tl int) bool {
	if p.client == nil || p.client.server == nil || p.client.server.gamemap == nil {
		return true
	}
	return p.client.server.gamemap.Pathfinder.LineValidator.HasLineOfSight(
		p.level, p.x, p.z, tx, tz, p.Width(), tw, tl, collision.FlagBlockNpcAndPlayers)
}

// approachTargetSize returns the target's tile footprint for approach-distance
// math. Distinct from targetWidthLength (face-coord helper, returns 1×1 for
// NPCs) and approachEntitySize (LOS helper, doesn't handle Locs). A footprint
// is always at least 1×1 — a 0 dimension (e.g. an un-sized test-fixture NPC)
// is clamped so the edge-distance / intersect math stays well-formed.
func approachTargetSize(target entity) (width, length int) {
	switch t := target.(type) {
	case *Npc:
		width, length = int(t.size), int(t.size)
	case *entitypkg.Loc:
		width, length = t.Width, t.Length
	default: // *Player, *Obj — 1x1
		return 1, 1
	}
	if width < 1 {
		width = 1
	}
	if length < 1 {
		length = 1
	}
	return width, length
}

// effectiveApRange returns the approach-range in tiles the player's
// current target should be checked against by inApproachDistance.
// Always returns p.apRange (the mutable Player field, defaulted to 10
// in SetInteraction and settable via p_aprange per S6l), matching TS
// Player.tryInteract (Player.ts:1139) which reads this.apRange
// regardless of target type.
//
// Previously branched on *Npc targets to return npc.typ.AttackRange
// (the NPC's fixed combat reach); this broke ranged attacks against
// melee NPCs because the bow's apheld trigger's p_aprange(N) was
// silently overridden by the NPC's attackrange=1. Most visible
// through a fence (BlockRange=false scenery): walk-blocked adjacency
// + AttackRange=1 AP gate = projectile never fires. NAI-69 closure.
func effectiveApRange(p *Player) int {
	return p.apRange
}

// pathToPathingTarget mirrors TS Player.pathToPathingTarget at the rev-254
// pin (Engine-TS/src/engine/entity/Player.ts:1055-1085, rewritten by
// f0ccbe8a). Called once per tick from processInteraction's post-step branch
// when !interacted (TS L1275-1276).
//
// Dispatch:
//   - Loc/Obj (or nil) target: no-op (TS L1056-1058). Loc/Obj targets get
//     their initial path from MoveClick/scripts; tickloop never repaths.
//   - isLastWaypoint + followOp (APPLAYER3/OPPLAYER3): queueWaypoint to
//     target's followX/followZ (TS L1060-1063). Player-on-player chase
//     fast-path. TS declares followX/Z on the PathingEntity base class;
//     goscape declares them on *Player only — sufficient because isFollowOp's
//     *Player type assertion means *Npc targets cannot reach this arm in
//     either engine.
//   - !canAccess: no-op (TS L1065-1067).
//   - NAIVE strategy (TS L1067-1079 @dee467c8 — players are NAIVE whenever
//     NODE_CLIENT_ROUTEFINDER is on, per the ctor): under-target →
//     randomWalk; else isLastWaypoint → naivePathToTarget (upstream #100
//     deleted the allowRepath==BEFOREDEST precondition, the
//     "I can't reach that!" fix). The pre-rev-254 routefinder+intersects
//     FindNaivePath shortcut is retired by this branch.
//   - SMART (or other) strategy + isLastWaypoint: pathToTarget (TS L1082-1084).
func (p *Player) pathToPathingTarget() {
	t, ok := p.target.(pathingEntity)
	if !ok {
		// nil or Loc/Obj target — TS L1056-1058 no-op.
		return
	}
	if p.isLastWaypoint() && isFollowOp(p) {
		// Player-on-player chase: queue waypoint to target's last-step coord.
		// followOp implies target is *Player (per isFollowOp);
		// goscape's *Player has followX/followZ.
		if tp, ok := p.target.(*Player); ok {
			p.queueWaypoint(tp.followX, tp.followZ)
		}
		return
	}
	if !p.CanAccess() {
		// canAccess gate (TS L1065-1067). NAI-170.
		return
	}

	// Different mechanics for naive and smart paths (TS L1069-1084).
	if p.moveStrategy == MoveStrategyNaive {
		tx, tz, _ := t.Coords()
		underTarget := coordgrid.Intersects(p.x, p.z, p.Width(), p.Length(), tx, tz, t.Width(), t.Length())
		if underTarget {
			p.randomWalk()
			return
		}

		if p.isLastWaypoint() {
			p.naivePathToTarget()
		}
	} else if p.isLastWaypoint() {
		p.pathToTarget()
	}
}

// naivePathToTarget is the Player override of the naive chase repath —
// TS Player.naivePathToTarget (Player.ts:1087-1103, added by f0ccbe8a).
// Distinct from the Npc/base form: only repaths when there is no waypoint
// or the queued destination has drifted more than 1 tile from the target.
func (p *Player) naivePathToTarget() {
	if p.target == nil {
		return
	}
	angle := 0
	if loc, ok := p.target.(*entitypkg.Loc); ok {
		angle = loc.Angle()
	}

	// TS L1096 reads waypoints[0] (the stored final destination) before the
	// gate; the waypointIndex==-1 short-circuit below protects the stale read.
	wp := coordgrid.UnpackCoord(p.waypoints[0])
	tx, tz, _ := p.target.Coords()

	// If no waypoint, or waypoint is further than 1 tile from target, set
	// new dest (TS L1098-1102).
	if p.waypointIndex == -1 || absInt(tx-wp.X) > 1 || absInt(tz-wp.Z) > 1 {
		if p.client == nil || p.client.server == nil {
			return
		}
		pf := p.client.server.pathfinder()
		tw, tl := approachTargetSize(p.target)
		if pf == nil {
			// (goscape defensive; TS skips this check)
			p.queueWaypoint(tx, tz)
			return
		}
		// NOTE: TS passes the Loc angle in findNaivePath's extraFlag
		// parameter slot (Player.ts:1100) — mirrored verbatim.
		route := pf.FindNaivePath(p.level, p.x, p.z, tx, tz, p.Width(), p.Length(), tw, tl, angle, collision.TypeNormal)
		p.queueWaypoints(routeToPacked(route))
	}
}

// absInt is a plain int absolute value (Math.abs in the TS sites above).
func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// isLastWaypoint mirrors TS PathingEntity.isLastWaypoint
// (PathingEntity.ts:396-398; renamed from isLastOrNoWaypoint by f0ccbe8a):
// true when the player has consumed all but the final waypoint or has none
// queued.
func (p *Player) isLastWaypoint() bool {
	return p.waypointIndex <= 0
}

// pathToTarget queues waypoints from p.x/p.z to p.target via shape-aware
// findPath helpers. Mirrors TS PathingEntity.pathToTarget
// (PathingEntity.ts:457-508).
//
// Type-switches on p.target to select the appropriate FindPath* wrapper:
//   - *entitypkg.Loc:        FindPathToLoc with shape/angle/forceapproach.
//   - *Player / *Npc:        FindPathToEntity (shape=-2 entity sentinel),
//     FindNaivePath shortcut on NODE_CLIENT_ROUTEFINDER+intersect.
//   - *entitypkg.Obj same:   queueWaypoint (TS workaround for findPath returning (0,0)).
//   - *entitypkg.Obj diff:   FindPathPlain (TS plain findPath).
//
// NAIVE strategy: PathingEntity → FindNaivePath, others → single waypoint.
// No-strategy else: nomove guards + single waypoint.
//
// History: NAI-11 deferred the SMART branch with a stub queueing a single
// waypoint at target.Coords(). NAI-92 closed the deferral.
//
// Counterpart: (*Npc).pathToTarget (modules/world/npc_interaction.go) overrides
// this base dispatch with an unconditional intersect shortcut per Npc.ts:319-335.
func (p *Player) pathToTarget() {
	if p.target == nil {
		return
	}

	switch p.moveStrategy {
	case MoveStrategySmart:
		p.pathToTargetSmart()
	case MoveStrategyNaive:
		p.pathToTargetNaive()
	default:
		p.pathToTargetNoStrategy()
	}
}

// pathToTargetSmart dispatches by target type for the SMART strategy.
// Cross-reference: modules/world/npc_interaction.go pathToTargetSmart.
// Logic is duplicated rather than factored because of asymmetric server-
// access (Player: client.server, Npc: server). Risk register R2 mitigation.
func (p *Player) pathToTargetSmart() {
	srv := p.client.server
	pf := srv.pathfinder()
	tx, tz, _ := p.target.Coords()

	switch t := p.target.(type) {
	case *entitypkg.Loc:
		if pf == nil {
			// (goscape defensive; TS skips this check) — gamemap not
			// initialised in some test fixtures; queue a direct-step waypoint.
			p.queueWaypoint(tx, tz)
			return
		}
		var fap int
		// (goscape defensive; TS skips this check) — TS LocType.get(t.type)
		// throws on missing; goscape returns nil and we treat as forceapproach=0.
		if cfg := srv.locTypeOrNil(t.Type()); cfg != nil {
			fap = cfg.ForceApproach
		}
		route := pf.FindPathToLoc(p.level, p.x, p.z, tx, tz, p.Width(), t.Width, t.Length, t.Angle(), t.Shape(), fap)
		p.queueWaypoints(routeToPacked(route))

	case pathingEntity:
		// *Player or *Npc target. Mirrors TS PathingEntity.pathToTarget
		// PathingEntity branch at the rev-254 pin (PathingEntity.ts:463-464).
		// f0ccbe8a removed the NODE_CLIENT_ROUTEFINDER+intersects
		// FindNaivePath shortcut — the SMART arm is now a plain
		// FindPathToEntity (naive players never reach this arm; their
		// chase repath lives in pathToPathingTarget's NAIVE branch).
		if pf == nil {
			// (goscape defensive; TS skips this check)
			p.queueWaypoint(tx, tz)
			return
		}
		tw, tl := t.Width(), t.Length()
		route := pf.FindPathToEntity(p.level, p.x, p.z, tx, tz, p.Width(), tw, tl)
		p.queueWaypoints(routeToPacked(route))

	case *entitypkg.Obj:
		// TS PathingEntity.pathToTarget Obj arm (PathingEntity.ts:469-475).
		// Same-tile workaround: TS findPath returns (0,0) when src==dest, so
		// queue one waypoint at the target tile directly. Different-tile:
		// shape-blind FindPathPlain (TS plain findPath).
		if p.x == tx && p.z == tz {
			p.queueWaypoint(tx, tz)
		} else {
			if pf == nil {
				// (goscape defensive; TS skips this check)
				p.queueWaypoint(tx, tz)
				return
			}
			route := pf.FindPathPlain(p.level, p.x, p.z, tx, tz)
			p.queueWaypoints(routeToPacked(route))
		}

	default:
		// Unhandled target type (TS pathToTarget has no fallthrough default).
		// (goscape defensive; TS skips this check)
		if pf == nil {
			p.queueWaypoint(tx, tz)
			return
		}
		route := pf.FindPathPlain(p.level, p.x, p.z, tx, tz)
		p.queueWaypoints(routeToPacked(route))
	}
}

// pathToTargetNaive — NAIVE strategy. PathingEntity targets dispatch to
// naivePathToTarget (f0ccbe8a — was a direct FindNaivePath with the entity's
// blockWalkFlag/collisionStrategy); non-PathingEntity targets queue a single
// waypoint at the target tile. Mirrors TS PathingEntity.pathToTarget NAIVE
// arm at the rev-254 pin (PathingEntity.ts:473-489).
// Cross-reference: modules/world/npc_interaction.go pathToTargetNaive.
func (p *Player) pathToTargetNaive() {
	cs := p.getCollisionStrategy()
	if cs == nil {
		// nomove moverestrict returns nil = no walking allowed.
		return
	}
	extraFlag := p.blockWalkFlag()
	if extraFlag == collision.FlagNull {
		// nomove moverestrict returns NULL = no walking allowed. Note
		// Player.blockWalkFlag is unconditional FlagBlockPlayers in TS, so
		// this branch is structurally present but never fires for Player.
		return
	}

	if _, ok := p.target.(pathingEntity); ok {
		// TS PathingEntity.ts:485-486 — Player inherits its own override
		// (Player.ts:1087), which adds the waypoint-drift gate.
		p.naivePathToTarget()
	} else {
		tx, tz, _ := p.target.Coords()
		p.queueWaypoint(tx, tz)
	}
}

// pathToTargetNoStrategy is TS PathingEntity.pathToTarget's third else
// branch (PathingEntity.ts:494-507): runs the same nomove + blockwalk
// guards as NAIVE but always queues a single waypoint regardless of
// target type. Engaged by MoveStrategy values outside Smart/Naive
// (defensive future-proofing — goscape's enum only has Smart+Naive).
// Cross-reference: modules/world/npc_interaction.go pathToTargetNoStrategy.
func (p *Player) pathToTargetNoStrategy() {
	if p.getCollisionStrategy() == nil {
		return
	}
	if p.blockWalkFlag() == collision.FlagNull {
		return
	}
	tx, tz, _ := p.target.Coords()
	p.queueWaypoint(tx, tz)
}
