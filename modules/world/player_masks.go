package world

import (
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/rsbuf"
)

func (p *Player) Say(msg []byte) {
	p.sayText = msg
	p.masks |= rsbuf.MaskSay
}

func (p *Player) Chat(colour, effect, rights int, msg []byte) {
	p.chatColour = colour
	p.chatEffect = effect
	p.chatRights = rights
	p.chatBytes = msg
	p.masks |= rsbuf.MaskChat
}

func (p *Player) SpotAnim(id, height, delay int) {
	p.spotanimID = id
	p.spotanimHeight = height
	p.spotanimDelay = delay
	p.masks |= rsbuf.MaskSpotAnim
}

func (p *Player) ExactMove(sX, sZ, eX, eZ, begin, finish, dir int) {
	p.exactStartX = sX
	p.exactStartZ = sZ
	p.exactEndX = eX
	p.exactEndZ = eZ
	p.exactBegin = begin
	p.exactFinish = finish
	p.exactDir = dir
	p.masks |= rsbuf.MaskExactMove

	// TS Player.exactMove (Player.ts:2115-2120 @2e3bcf43) then puts the
	// player on the end tile:
	//
	//	// todo: interpolate over time? instant teleport? verify with true tile on osrs
	//	this.x = endX;
	//	this.z = endZ;
	//	this.lastStepX = this.x - 1;
	//	this.lastStepZ = this.z;
	//	this.tele = true;
	//
	// goscape set the mask fields and stopped, so the client slid the player
	// to the end of the move while the server still had them at the start:
	// the next step, interaction or zone update was computed from the wrong
	// tile. At this pin it is a bare coordinate write, NOT teleport() — no
	// level change, no focus, and no refreshZonePresence, so the zone the
	// player is listed in and their collision tile are left as they were
	// until the next movement refreshes them, as in TS here. (The 274 pin
	// replaced these five lines with `this.teleport(endX, endZ, this.level)`.)
	p.x = eX
	p.z = eZ
	p.lastStepX = p.x - 1
	p.lastStepZ = p.z
	p.tele = true
}

func (p *Player) FaceCoord(x, z int) {
	p.faceSquareX = x*2 + 1
	p.faceSquareZ = z*2 + 1
	p.masks |= rsbuf.MaskFaceCoord
}

// UnsetMapFlag is the script-facing form of TS Player.unsetMapFlag
// (Player.ts:2251-2254 @2e3bcf43):
//
//	this.clearWaypoints();
//	this.write(new UnsetMapFlag());
//
// called by P_EXACTMOVE (PlayerOps.ts:900). It must clear the waypoint queue
// as well as send the packet: this used to send the packet only, so an
// exact-move issued while waypoints were still queued (from a queue or timer
// script — op/ap scripts have already cleared them) left the player walking
// the old path from the exact-move's end tile. NAI-160 T4.
func (p *Player) UnsetMapFlag() {
	p.unsetMapFlag()
}

// ResetMasks clears mask bits + ephemeral per-tick state. Mirrors TS
// PathingEntity.resetPathingEntity (PathingEntity.ts:577-615) plus the
// Player-only fields TS resets in Player.resetEntity (Player.ts:454-467,
// non-respawn branch).
//
// Persistent-by-design (TS resets, goscape preserves):
//   - levels[Hitpoints] / baseLevels[Hitpoints] (S6e promotion to
//     persistent via the skill arrays).
//
// faceSquareX/Z ARE reset each tick below (D1), matching TS
// PathingEntity.ts:608-609. The earlier "non-symptomatic persistence"
// claim was wrong: the rsbuf low-def force-emits FACE_COORD reading
// effectiveFaceCoord(), so a persisted square leaked to newly-visible
// observers after the entity walked away. effectiveFaceCoord() falls back
// to faceAngle (kept current by unfocus-on-spawn + M2's per-step focus).
//
// walkDir/runDir, lastTickX/Z + lastLevel and stepsTaken ARE reset here, as
// in TS resetPathingEntity (PathingEntity.ts:589-598 @2e3bcf43). They used to
// be written at the top of resolveMovement instead, which is only equivalent
// if resolveMovement runs for every player every tick with nothing moving the
// player before it. Neither holds: a teleport from a queue, timer or op
// script earlier in the turn was then invisible to validateDistanceWalked
// (lastTick was re-read AFTER the teleport), and TS skips updateMovement
// altogether on a tick whose pre-step interaction succeeds.
//
// Handled-elsewhere (NOT in ResetMasks; equivalent goscape paths):
//   - socialProtect/reportAbuseProtect — reset in tick.go:538-539 (NAI-72).
//
// interacted/apRangeCalled ARE reset each tick below (interaction-6),
// mirroring TS PathingEntity.ts:587-588 and the NPC sibling at
// npc_masks.go:277. The apRangeCalled half is load-bearing: it has
// production readers at interaction.go:431 (`else if interacted &&
// !p.apRangeCalled` → auto-clear) and interaction.go:572 (`if
// p.nextTarget == nil && p.apRangeCalled` → NAI-69 same-tick retry).
// Without this reset, a stale-true apRangeCalled carried from a prior
// tick's p_aprange call suppressed the auto-clear on the next tick that
// fired via the OP path (which, unlike the AP path, never resets
// apRangeCalled), leaving the player stuck on a target an extra tick.
// The interacted reset is TS-parity cosmetic — the field has no
// goscape control-flow reader (processInteraction uses a fresh local
// `interacted` at interaction.go:344); but resetting matches TS
// structure and the NPC sibling pattern.
//
// Also clears one-shot movement intents (tele, jump) so a single-tick
// teleport emission doesn't repeat next tick.
//
// The trailing setFaceEntity() call mirrors TS PathingEntity.ts:626
// @2e3bcf43 (ee28c1aa replaced the old `if (!this.target && faceEntity
// !== -1)` clear at L611-614): both engines arm the entitymask bit at
// TICK END (Go's ResetMasks via tick.go processCleanup; TS's
// resetPathingEntity via World.processCleanup which itself runs after
// processClientsOut). The armed mask is consumed by the NEXT tick's
// info-pass in both engines — identical timing, identical observable
// behavior. Closes NAI-91's "player keeps facing NPC after walking
// away" smoke residual.
//
// (Investigated 2026-06-01: the prior comment claimed a "1-tick lag
// deviation vs TS which fires at tick start" but TS resetPathingEntity
// is called from processCleanup at tick end — not tick start — so no
// lag exists. See docs/PORTING-CLOSED.md NAI-91 closure row.)
func (p *Player) ResetMasks() {
	p.masks = 0
	// TS PathingEntity.resetPathingEntity (PathingEntity.ts:589-598).
	p.walkDir = -1
	p.runDir = -1
	p.tele = false
	p.jump = false
	p.lastTickX = p.x
	p.lastTickZ = p.z
	p.lastLevel = p.level
	p.stepsTaken = 0
	// interaction-6: mirror TS PathingEntity.ts:587-588 + NPC sibling
	// at npc_masks.go:277. See doc-block above for rationale.
	p.interacted = false
	p.apRangeCalled = false
	// Mirrors TS PathingEntity.resetPathingEntity at PathingEntity.ts:578.
	// Cleared at tick-end so the next tick's bridge sees a non-Instant
	// moveSpeed (rsbuf already consumed any same-tick teleport block
	// earlier in the cycle via Tele()/Jump() readers).
	p.moveSpeed = p.defaultMoveSpeed()
	p.sayText = nil
	p.chatBytes = nil
	p.chatColour = -1
	p.chatEffect = -1
	p.chatRights = -1
	p.damageAmt = -1
	p.damageType = -1
	// rev-244: TS PathingEntity.ts:608-610 resets hitmark2Damage/Type → -1
	// and hitmarkSlot → 0 each tick.
	p.damage2Amt = -1
	p.damage2Type = -1
	p.hitmarkSlot = 0
	// Reset the primary animation slot at tick end (TS PathingEntity.ts:598-601).
	// processInfo already emitted any MaskAnim earlier this tick, so clearing
	// here lets the next tick's PlayAnim set a fresh animation; without it the
	// priority guard rejects an equal-priority repeat and the anim (emote, bow
	// draw, bury-bones) plays only once per session.
	p.animID = -1
	p.animDelay = -1
	p.spotanimID = -1
	p.spotanimHeight = -1
	p.spotanimDelay = -1
	// D1: reset faceSquare each tick (TS PathingEntity.ts:608-609). FACE_COORD is
	// a one-tick event: processInfo already read FaceSquareX()/Z() (→
	// effectiveFaceCoord) for this tick's payload, so clearing here makes
	// effectiveFaceCoord fall back to faceAngle next tick. Without this a square
	// set by FaceSquare/setInteraction(engine) the player then walks away from
	// would render stale to every newly-visible observer (the rsbuf low-def
	// force-emits FACE_COORD). faceAngle stays valid: unfocus() on spawn sets it
	// south, and M2's per-step focus keeps it pointing where the player walks.
	p.faceSquareX = -1
	p.faceSquareZ = -1
	p.exactStartX = -1
	p.exactStartZ = -1
	p.exactEndX = -1
	p.exactEndZ = -1
	p.exactBegin = -1
	p.exactFinish = -1
	p.exactDir = -1
	// ee28c1aa @2e3bcf43: the old `if (!this.target && this.faceEntity !==
	// -1)` block at the resetPathingEntity tail was replaced by
	// `this.setFaceEntity();` (TS PathingEntity.ts:626) — facing is now
	// re-derived from the CURRENT target every tick end: live Player/Npc
	// target refreshes, nil/Loc/Obj target clears. See face_entity.go.
	p.setFaceEntity()
	// TS Player.ts:460 — this.protect = false in resetEntity. Defensive
	// tick-end clear of the Player-level protect gate. A suspended
	// protected script's resume cycle next tick re-establishes the gate
	// via runScript entry; during the wait window the player is ungated,
	// matching TS observable behavior. NAI-111-D1.
	p.protect = false
}

// Damage applies `amount` damage of `dmgType` to the player this tick.
// HP clamp is unchanged: levels[Hitpoints] decrements by amount (clamped at 0);
// on overkill the emitted amount clamps to the pre-hit HP. Negative amount
// coerces to 0 defensively (deviation from TS — see prior doc).
//
// rev-244: implements the hitmarkSlot alternation from TS Player.ts:1880-1889
// (Player.ts:1871-1890, 244). hitmarkSlot%2==0 → first slot (damageAmt/damageType
// + MaskDamage); hitmarkSlot%2==1 → second slot (damage2Amt/damage2Type +
// MaskDamage2). hitmarkSlot increments always. Slot resets to 0 each tick
// in ResetMasks (PathingEntity.ts:610). This means slot 0 → DAMAGE, slot 1 →
// DAMAGE2, slot 2 → overwrites DAMAGE again, per TS parity.
//
// This is a pure output op — no death / auto-retaliate / aggro logic.
func (p *Player) Damage(amount, dmgType int) {
	if amount < 0 {
		amount = 0
	}
	current := int(p.levels[objtype.PlayerStatHitpoints])
	clamped := min(amount, current)
	next := max(current-amount, 0)
	p.levels[objtype.PlayerStatHitpoints] = uint8(next)
	// rev-244: TS Player.ts:1880-1889 hitmarkSlot alternation.
	if p.hitmarkSlot%2 == 1 {
		// second slot → DAMAGE2
		p.damage2Amt = clamped
		p.damage2Type = dmgType
		p.masks |= rsbuf.MaskDamage2
	} else {
		// first slot → DAMAGE
		p.damageAmt = clamped
		p.damageType = dmgType
		p.masks |= rsbuf.MaskDamage
	}
	p.hitmarkSlot++
}

// ResetHP restores levels[Hitpoints] to baseLevels[Hitpoints] — the
// player's "full HP" state. Boost/drain effects on Hitpoints are wiped
// (RS2 convention: respawn fills to base, not boosted-max).
//
// No direct TS counterpart — TS performs HP refill inline within
// content-driven death/respawn scripts. This Go-side helper exists so
// the eventual content-driven respawn opcode wiring has a single reusable
// seam; currently has no production callers (test-only invocation pins
// the body shape).
func (p *Player) ResetHP() {
	p.levels[objtype.PlayerStatHitpoints] = p.baseLevels[objtype.PlayerStatHitpoints]
}

// HeadIcons / SetHeadIcons expose the headicons field for the
// HEADICONS_GET / HEADICONS_SET RuneScript handlers. Mirrors TS direct
// read/write at PlayerOps.ts:980-986. The encoder at
// modules/world/appearance.go:65 (`buf.P1(uint8(p.headicons))`) does
// byte-truncation downstream, matching TS Player.ts:1314
// `stream.p1(this.headicons)`. NAI-160 T2/T3.
func (p *Player) HeadIcons() int { return p.headicons }

// SetHeadIcons writes the validated head-icon bitmask. NumberNotNull
// gating is the handler's responsibility (handleHeadIconsSet at
// pkg/script/handlers_player.go).
func (p *Player) SetHeadIcons(v int) { p.headicons = v }
