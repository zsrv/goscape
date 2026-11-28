package world

import (
	entitypkg "github.com/zsrv/goscape/pkg/entity"
)

// processPostDecode runs the per-tick post-decode block at TS
// Engine-TS/src/engine/World.ts:611-641. Called from end of processIn,
// before processInputTracking (matching TS L611-646 ordering).
//
// Activates the NAI-144 moveClickRequest gate at movement.go:64 by
// porting the L624-628 setter. Folds in the NAI-77 walktrigger
// fallback (L635-641), retiring processWalkTriggerFallbacks; this
// also closes NAI-77-D-WALKTRIGGER-FALLBACK-PHASE-CHOICE by shifting
// the fallback from after-processPathing to before-processPathing
// (TS-faithful slot).
//
// It reports whether the reference's block ended in a `continue`. There are
// two (World.ts:644-647 and :660-663 @3c16994c), and a `continue` leaves the
// whole iteration of the player loop: the steps AFTER this block —
// processInputTracking (World.ts:676) and the public-chat log — do not run
// for that player on that tick.
func (p *Player) processPostDecode() (skippedRest bool) {
	// TS L611: isClientConnected(player) && player.decodeIn()
	if !p.decodedThisTick {
		return false
	}
	// TS L613: userPath.length > 0 || opcalled
	if len(p.userPath) == 0 && !p.opcalled {
		return false
	}

	// (goscape defensive; TS skips this check) — server may be nil in
	// fixtures that don't wire p.client.server. Bail safely.
	if p.client == nil || p.client.server == nil {
		return false
	}

	// TS L614-617: delayed → unsetMapFlag and `continue`.
	if p.delayed {
		p.unsetMapFlag()
		return true
	}

	// TS L619-622: faceEntity reset for non-PathingEntity targets.
	if p.faceEntity != -1 {
		switch p.target.(type) {
		case nil, *entitypkg.Loc, *entitypkg.Obj:
			p.faceEntity = -1
			p.masks |= p.entitymask
		}
	}

	// TS L624-628: moveClickRequest setter. Activates the gate at
	// modules/world/movement.go:64 (NAI-144 — previously inert at HEAD).
	if !p.Busy() && p.opcalled {
		p.moveClickRequest = false
	} else {
		p.moveClickRequest = true
	}

	s := p.client.server

	// TS World.ts:641, 659-662 @3c16994c: pathToTarget when op-driven and
	// not following a player —
	//
	//	const followingPlayer = player.targetOp === ServerTriggerType.APPLAYER3 ||
	//	    player.targetOp === ServerTriggerType.OPPLAYER3;
	//
	// TS's targetOp is a trigger type, so it names the kind of target as
	// well as the op: op 3 on an npc, loc or obj is OPNPC3 / OPLOC3 / OPOBJ3
	// and is not "following a player". goscape stores the raw op slot for
	// every kind of target, so `targetOp == 3` alone was also true for
	// those, and the third op of an npc, loc or obj skipped the
	// pathToTarget below (with the default PLAYERPACKET walktrigger setting
	// nothing else paths the player this tick). isFollowOp adds the target
	// test.
	followingPlayer := isFollowOp(p)
	if !followingPlayer && p.opcalled &&
		(len(p.userPath) == 0 || !s.cfg.NodeClientRoutefinder) {
		p.pathToTarget()
		return true // `continue`
	}

	// TS L635-641: non-PLAYERPACKET re-path + PLAYERSETUP walktrigger.
	// Folded from NAI-77 processWalkTriggerFallbacks; restores the
	// TS-faithful pre-processPathing slot, closing
	// NAI-77-D-WALKTRIGGER-FALLBACK-PHASE-CHOICE.
	if s.cfg.NodeWalktriggerSetting != WalkTriggerSettingPlayerpacket {
		p.pathToMoveClick(p.userPath, !s.cfg.NodeClientRoutefinder)
		if s.cfg.NodeWalktriggerSetting == WalkTriggerSettingPlayersetup &&
			!p.opcalled && p.hasWaypoints() {
			p.processWalktrigger()
		}
	}
	return false
}
