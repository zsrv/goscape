package world

import (
	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
	"github.com/zsrv/goscape/pkg/util/random"
)

// processNpcHunt runs the per-tick hunt pass. Matches TS
// Npc.ts:158-171.
//
// Observer gate: calls s.rsbuf.GetNpcObservers(int32(n.nid)) — the counter
// maintained by pkg/rsbuf's NpcInfo encoder (subscription add/remove)
// and by processLogouts's bulk-decrement. Mirrors TS rsbuf.getNpcObservers
// public API.
//
// TS NobodyNear values:
//   - HuntNobodyNearKeepHunting: gate always passes
//   - HuntNobodyNearPauseHunt: gate passes iff observers > 0 OR
//     type == HuntModePlayer
//
// Note on mode bounds: SetHuntMode accepts any int (including
// out-of-range) to match TS. processNpcHunt validates bounds
// against s.huntTypes.Configs and silently no-ops on invalid.
func (s *Server) processNpcHunt(n *Npc) {
	if n.huntMode == -1 {
		return
	}
	if s.huntTypes == nil ||
		n.huntMode < 0 ||
		n.huntMode >= len(s.huntTypes.Configs) {
		return
	}
	hunt := s.huntTypes.Configs[n.huntMode]
	if hunt == nil {
		return
	}
	var observers int32
	if s.rsbuf != nil {
		observers = s.rsbuf.GetNpcObservers(int32(n.nid))
	}
	if hunt.NobodyNear == objtype.HuntNobodyNearPauseHunt &&
		observers <= 0 &&
		hunt.Type != objtype.HuntModePlayer {
		return
	}
	// Player-type hunts skip the huntAll dispatcher at the turn() level —
	// matches TS Npc.ts:164 "hunt && hunt.type !== HuntModeType.PLAYER".
	// HuntModePlayer is driven instead by the world-level pass
	// processNpcHuntPlayers (mirroring TS World.processWorld at
	// World.ts:577-589 @2e3bcf43), which runs before processNpcs each tick.
	// huntClock is still advanced here for player hunts (TS Npc.ts:169 is
	// outside the non-player guard), so the world pass's huntAll sees a
	// current clock. The already-resolved hunt is passed down — TS
	// Npc.ts:165 @2e3bcf43 `this.huntAll(hunt);` (the pin range changed
	// huntAll from no-arg re-derivation to caller-passed).
	if hunt.Type != objtype.HuntModePlayer {
		n.huntAll(s, hunt)
	}
	n.huntClock++
}

// processNpcHuntPlayers is the world-level player-hunt pass: every alive,
// observed NPC whose hunt config is HuntModePlayer acquires a player
// huntTarget this tick. Mirrors TS World.processWorld (World.ts:603-617).
//
// This must run BEFORE processNpcs so the huntTarget set here is converted
// into a real interaction by the same tick's consumeHuntTarget (TS order:
// processWorld → processNpcs). Without this pass aggressive NPCs (ogres,
// wilderness monsters) never initiate combat — they only react after being
// attacked, because the per-NPC turn() hunt (processNpcHunt) deliberately
// skips HuntModePlayer.
//
// Gate (TS World.ts:607-612): isActive (the base Entity flag, i.e. !dead)
// AND huntMode != -1 AND observers > 0 AND hunt.Type == HuntModePlayer.
// TS does NOT skip delayed NPCs here ("Hunts will process even if the
// npc is delayed during this portion", World.ts:608) — so this site
// must gate on the base `!n.dead` directly rather than calling
// Npc.IsValid (which mirrors the stricter TS Npc.isValid override that
// excludes delayed; see npc.go:453).
func (s *Server) processNpcHuntPlayers() {
	if s.rsbuf == nil || s.huntTypes == nil {
		return
	}
	// rev-274 perf gate (TS World.ts:576 @dee467c8): the whole npc-hunt-
	// players loop is wrapped in `if (this.getTotalPlayers() > 0)`. With no
	// players online there is nothing to hunt; skip the per-NPC scan entirely.
	if s.getTotalPlayers() == 0 {
		return
	}
	for _, n := range s.npcLoop {
		if n == nil || n.dead || n.huntMode == -1 {
			continue
		}
		if s.rsbuf.GetNpcObservers(int32(n.nid)) <= 0 {
			continue
		}
		if n.huntMode < 0 || n.huntMode >= len(s.huntTypes.Configs) {
			continue
		}
		hunt := s.huntTypes.Configs[n.huntMode]
		if hunt != nil && hunt.Type == objtype.HuntModePlayer {
			// The resolved hunt is passed down — TS World.ts:582-585
			// @2e3bcf43: `const hunt = HuntType.get(npc.huntMode); if (hunt
			// && hunt.type === HuntModeType.PLAYER) { npc.huntAll(hunt); }`.
			n.huntAll(s, hunt)
		}
	}
}

// huntAll dispatches to a hunted-type variant and sets huntTarget.
// Matches TS Npc.huntAll at Npc.ts:251-279 @2e3bcf43. Variants are stubs
// at NAI-7; NAI-8 fills huntPlayers; NAI-9 fills huntNpcs/huntObjs/huntLocs.
//
// rev-254 (pin range 43e02957..2e3bcf43): hunt is once again passed by
// the caller — TS `huntAll(hunt: HuntType): void` (the internal
// `HuntType.get(this.huntMode)` re-derivation was removed). Both callers
// (processNpcHunt and processNpcHuntPlayers) resolve hunt for their gate
// checks and hand it down. s is a Go-only plumbing param for the variant
// iterators.
//
// Go-defensive guard: nil hunt no-ops (TS would have thrown at the
// caller's HuntType.get on an invalid id).
func (n *Npc) huntAll(s *Server, hunt *objtype.HuntType) {
	n.huntTarget = nil

	if hunt == nil {
		return
	}

	if n.huntClock < hunt.Rate-1 {
		return
	}
	if hunt.Type == objtype.HuntModeOff || n.huntRange < 1 {
		return
	}
	var hunted []entity
	switch hunt.Type {
	case objtype.HuntModePlayer:
		hunted = n.huntPlayers(s, hunt)
	case objtype.HuntModeNpc:
		hunted = n.huntNpcs(s, hunt)
	case objtype.HuntModeObj:
		hunted = n.huntObjs(s, hunt)
	case objtype.HuntModeScenery:
		hunted = n.huntLocs(s, hunt)
	}
	if len(hunted) > 0 {
		n.huntTarget = hunted[random.IntN(len(hunted))]
	}
	// hunted aliases s.huntScratch (PERF-2): nil the entries now that the
	// pick is made so the scratch's spare capacity doesn't pin despawned
	// entities until the next hunt.
	clear(hunted)
}

// huntPlayers iterates players in zone-subscription within huntRange and returns
// players passing the filter chain. Matches TS Npc.huntPlayers at
// Engine-TS/.../Npc.ts:921-973.
//
// Spatial backend: pkg/zone.Zone.PlayersSafe (NAI-28). Iterates zones in
// zoneRadius via s.zoneMap.NearbyZones, type-asserts each PlayerLike to *Player.
//
// Filter coverage:
//   - Range + level match:     always
//   - checkNotBusy             (NAI-23, TS:931-933)
//   - checkAfk                 (NAI-8,  TS:935-937)
//   - CheckVis LoS/LoW         (NAI-12, TS per ScriptIterators.ts:88-94)
//   - checkNotTooStrong        (NAI-23, TS:939-941)
//   - Outer combat guard       (NAI-15, TS:942)
//   - checkNotCombat           (NAI-15, TS:943-945)
//   - checkNotCombatSelf       (NAI-16, TS:946-948)
//   - checkVars                (NAI-15, TS:950-957)
//   - checkInv                 (NAI-22, TS:959-969)
//
// All NAI-8 deferred filters now ported (NAI-23 closes checkNotBusy +
// checkNotTooStrong).
//
// CheckVis (NAI-12) preserves the TS player-as-source / NPC-as-dest
// argument swap quirk — see FIDELITY note at the gate below.
//
// NAI-8 dispatches NO scripts. TS huntPlayers is a config-driven
// filter pipeline, not a script runner.
func (n *Npc) huntPlayers(s *Server, hunt *objtype.HuntType) []entity {
	if s.zoneMap == nil {
		return nil
	}
	// TS HuntIterator zone-radius formula at ScriptIterators.ts:57:
	// radius = (1 + distance/8) | 0.
	zoneRadius := 1 + n.huntRange/8
	hunted := s.huntScratch[:0] // PERF-2: scratch reuse, see Server.huntScratch
	for zn := range s.zoneMap.NearbyZonesSeq(n.level, n.x, n.z, zoneRadius) {
		for pl := range zn.PlayersSafe(true) { // newest first, as TS getAllPlayersSafe(true)
			// Type-assertion guard for the PlayerLike cyclic-import boundary
			// (pkg/zone defines PlayerLike; modules/world/*Player satisfies it).
			// Production EnterPlayer only ever receives *Player, so ok=false is
			// currently unreachable — kept as forward-compatible safety.
			p, ok := pl.(*Player)
			if !ok {
				continue
			}
			// Level filter is redundant — NearbyZones is already level-filtered —
			// but kept for defensive symmetry with TS huntPlayers; harmless.
			if p.level != n.level {
				continue
			}
			dx := p.x - n.x
			if dx < 0 {
				dx = -dx
			}
			dz := p.z - n.z
			if dz < 0 {
				dz = -dz
			}
			if dx > n.huntRange || dz > n.huntRange {
				continue
			}
			// checkNotBusy (TS:931-933): skip players whose state cannot
			// accept a hunt interaction (delayed or main/chat modal open).
			if hunt.CheckNotBusy && p.Busy() {
				continue
			}
			// checkAfk (TS:935-937): filter players who've gone AFK
			// (1000-tick same-zone threshold).
			if hunt.CheckAfk && p.IsZonesAfk() {
				continue
			}
			// CheckVis gate — TS ScriptIterators.ts:88-94.
			// FIDELITY: TS huntPlayers swaps src/dest vs other three variants —
			// player-as-source (p.x, p.z) → NPC-as-dest (n.x, n.z). Preserve
			// the asymmetry verbatim. See NAI-12 spec § Architecture.
			// gamemap==nil short-circuits to gate-pass; see NAI-12 spec § error handling.
			if hunt.CheckVis == objtype.HuntVisLineOfSight && s.gamemap != nil &&
				!s.gamemap.Pathfinder.LineValidator.HasLineOfSight(
					n.level, p.x, p.z, n.x, n.z, 1, 1, 1, 0) {
				continue
			}
			if hunt.CheckVis == objtype.HuntVisLineOfWalk && s.gamemap != nil &&
				!s.gamemap.Pathfinder.LineValidator.HasLineOfWalk(
					n.level, p.x, p.z, n.x, n.z, 1, 1, 1, 0) {
				continue
			}
			// checkNotTooStrong (TS:939-941): skip players whose combatLevel
			// is more than 2x the NPC's vislevel when they are OUTSIDE the
			// wilderness (the wilderness disables this protection). Filter
			// only applies when CheckNotTooStrong is OutsideWilderness;
			// Off → filter skipped.
			if hunt.CheckNotTooStrong == objtype.HuntCheckNotTooStrongOutsideWilderness &&
				!p.IsInWilderness() &&
				p.combatLevel > n.typ.VisLevel*2 {
				continue
			}

			// Outer combat guard — TS:942. Only when the candidate is not the
			// NPC's current target AND not in a multi-combat zone.
			// FIDELITY: when s.gamemap is nil, IsMulti can't be called — treat
			// as not-multi, so the guard APPLIES and the combat filter fires.
			// This nil-short-circuit direction is the OPPOSITE of CheckVis's
			// in the same file (CheckVis's nil → filter skipped; here nil →
			// filter runs). Do NOT "simplify" to
			// `s.gamemap != nil && !s.gamemap.IsMulti(...)` — that inverts the
			// guard's nil behavior and flips TestHuntPlayersCombatGuard's
			// `gamemap-nil-applies-guard` sub-case red.
			applyCombatGuard := entity(p) != n.target &&
				(s.gamemap == nil || !s.gamemap.IsMulti(p.x, p.z, p.level))
			if applyCombatGuard {
				// checkNotCombat (TS:943-945): skip players whose last-combat
				// varp was written within the past 8 ticks.
				if hunt.CheckNotCombat != -1 &&
					int(p.Varp(hunt.CheckNotCombat))+8 > s.currentTick {
					continue
				}
				// checkNotCombatSelf (TS:946-948): skip candidate if this NPC's
				// own combat-tracker varn was written within the past 8 ticks.
				// Symmetric to checkNotCombat above, but reads the NPC side
				// (n.NpcVarN) instead of the player side (p.Varp).
				if hunt.CheckNotCombatSelf != -1 &&
					int(n.NpcVarN(hunt.CheckNotCombatSelf))+8 > s.currentTick {
					continue
				}
			}

			// checkVars (TS:950-957): AND-chain of varp/operator/value predicates.
			// Nil/empty CheckVars → no-op (ranging nil slice yields zero iterations,
			// matching TS empty-`every` → true semantics).
			passCheckVars := true
			for _, cv := range hunt.CheckVars {
				if cv.VarID == -1 {
					// TS:953 `checkVar.varId === -1 ||` short-circuit.
					continue
				}
				if !hunt.CheckHuntCondition(int(p.Varp(cv.VarID)), cv.Condition, cv.Val) {
					passCheckVars = false
					break
				}
			}
			if !passCheckVars {
				continue
			}

			// checkInv (TS Npc.ts:1034-1046 @1d25566c): if CheckInv is set,
			// compute quantity per the CheckObj, CheckObjParam or CheckObjCat
			// branch — in that order, first one set wins — then evaluate
			// CheckHuntCondition. With none of the three set the quantity is
			// 0 and the inventory is never looked up.
			//
			// The inventory is Player.getInventory's (Player.ts:1467-1491),
			// which invLookupView.Get ports: a shared inv is the world's, and
			// one the player has not touched yet is created on the spot —
			// stock included — and stays in player.invs (so it reaches the
			// save when its scope is perm).
			//
			// PORTING-EXCEPTION (hunt-inv-throw): for an inv id with no
			// InvType getInventory returns null and invTotal / invTotalParam /
			// invTotalCat throw. Nothing between here and World.cycle catches
			// it (the player hunt runs in processWorld, World.ts:577-590), so
			// cycle's catch removes every player and calls process.exit(1).
			// goscape does not take the server down for a bad hunt config: the
			// quantity stays 0 and the condition decides.
			if hunt.CheckInv != -1 {
				quantity := 0
				if hunt.CheckObj != -1 || hunt.CheckObjParam != -1 || hunt.CheckObjCat != -1 {
					if pInv := (invLookupView{s: s}).Get(p, hunt.CheckInv); pInv != nil {
						if hunt.CheckObj != -1 {
							quantity = pInv.GetItemCount(hunt.CheckObj)
						} else if hunt.CheckObjParam != -1 {
							quantity = invTotalParam(pInv, hunt.CheckObjParam,
								s.objTypes, s.paramTypes)
						} else {
							quantity = invTotalCat(pInv, hunt.CheckObjCat, s.objTypes)
						}
					}
				}
				if !hunt.CheckHuntCondition(quantity,
					hunt.CheckInvCondition, hunt.CheckInvVal) {
					continue
				}
			}

			hunted = append(hunted, p)
		}
	}
	s.huntScratch = hunted
	return hunted
}

// invTotalParam is TS Player._invTotalParam with stack=false
// (Player.ts:1718-1744) for the hunt, which has no ScriptState: the sum of
// ObjType.Params[param] over every slot holding an item with a known obj id,
// the param's DefaultInt standing in where the obj has no int value for it
// (ParamHelper.getIntParam: a string value counts as absent).
//
// PORTING-EXCEPTION (hunt-inv-throw): TS reads `paramType.id` inside the slot
// loop, so a param id with no ParamType is a TypeError as soon as one slot
// holds a known obj — and from the hunt that ends the process (see
// huntPlayers). Here an unknown param totals 0, as it does in TS over an
// inventory with nothing countable in it.
func invTotalParam(inv *inventory.Inventory, param int,
	objs *objtype.ObjTypeConfigs, params *objtype.ParamTypeConfigs) int {
	if inv == nil || objs == nil || params == nil {
		return 0
	}
	if param < 0 || param >= len(params.Configs) {
		return 0
	}
	pt := params.Configs[param]
	if pt == nil {
		return 0
	}
	total := 0
	for _, it := range inv.Items {
		if it == nil || it.Id < 0 {
			continue
		}
		if it.Id >= len(objs.Configs) {
			continue
		}
		ot := objs.Configs[it.Id]
		if ot == nil {
			continue
		}
		if v, ok := ot.Params[uint32(param)]; ok {
			if iv, ok := v.(uint32); ok {
				// NAI-122 in-scope-stretch: sign-extend through int32.
				// See paramLookup in pkg/script/handlers_config.go.
				total += int(int32(iv))
				continue
			}
		}
		total += int(pt.DefaultInt)
	}
	return total
}

// invTotalCat sums the stack counts of every item in inv whose ObjType
// category is `category`. Mirrors TS Player.invTotalCat (Player.ts:1709-1716):
//
//	container.itemsFiltered.filter(obj => ObjType.get(obj.id).category == category)
//	    .reduce((count, obj) => count + obj.count, 0)
//
// The same computation as the INV_TOTALCAT script handler
// (pkg/script/handlers_inv.go), for the hunt path which has no ScriptState.
//
// PORTING-EXCEPTION (hunt-inv-throw): an item whose id has no ObjType makes
// TS throw (`.category` of undefined), which from the hunt ends the process
// (see huntPlayers). Here such an item is not counted.
func invTotalCat(inv *inventory.Inventory, category int, objs *objtype.ObjTypeConfigs) int {
	if inv == nil || objs == nil {
		return 0
	}
	total := 0
	for _, it := range inv.Items {
		if it == nil || it.Id < 0 || it.Id >= len(objs.Configs) {
			continue
		}
		ot := objs.Configs[it.Id]
		if ot == nil {
			continue
		}
		if ot.Category == category {
			total += it.Count
		}
	}
	return total
}

// consumeHuntTarget converts a hunt-phase result (n.huntTarget) into
// interaction state. Matches TS Npc.consumeHuntTarget at
// Engine-TS/.../Npc.ts:893-925 @2e3bcf43.
//
// Control flow:
//   - Entry guards: huntTarget non-nil, huntMode in bounds, hunt config
//     non-nil, hunt.Type != HuntModeOff. Any guard fires → no-op.
//     The hunt-config nil guard is the Go analog of the 93b6e557
//     undefined-guard at TS Npc.ts:897 @2e3bcf43: `if (!this.huntTarget
//     || typeof hunt === 'undefined' || hunt.type === HuntModeType.OFF)`.
//   - Branch on hunt.FindNewMode:
//     QUEUE1..QUEUE20 → fire TriggerAiQueueN directly via runNpcScript.
//     else           → n.SetInteraction(InteractionScript, huntTarget,
//     FindNewMode, -1). Closes the full setInteraction side-effect set
//     (apRange, apRangeCalled, targetSubject, focus, faceEntity+masks,
//     targetX/Z, isValid pre-check) atomically.
//   - Common tail (both branches): n.huntTarget = nil, n.huntClock = 0.
//   - If !hunt.FindKeepHunting: n.huntMode = -1.
//
// The NAI-10 DEVIATION block (listing apRange/targetSubject/focus/etc.
// as deferred) is closed by the NAI-11 migration — see Npc.SetInteraction
// for the full side-effect contract.
func (s *Server) consumeHuntTarget(n *Npc) {
	if n.huntTarget == nil {
		return
	}
	if s.huntTypes == nil ||
		n.huntMode < 0 ||
		n.huntMode >= len(s.huntTypes.Configs) {
		return
	}
	hunt := s.huntTypes.Configs[n.huntMode]
	if hunt == nil || hunt.Type == objtype.HuntModeOff {
		return
	}
	if hunt.FindNewMode >= objtype.NPCModeQueue1 &&
		hunt.FindNewMode <= objtype.NPCModeQueue20 {
		// QUEUE1..QUEUE20 branch: fire TriggerAiQueueN directly (not
		// enqueued). target/targetOp NOT written — the script owns
		// subsequent state. Matches TS Npc.ts:896-903.
		if n.typ != nil && s.scriptProvider != nil {
			trigger := script.TriggerAiQueue1 +
				script.ServerTriggerType(hunt.FindNewMode-objtype.NPCModeQueue1)
			sf := s.scriptProvider.GetByTrigger(trigger, n.typeId, n.typ.Category)
			s.runNpcScript(sf, n, nil, trigger, nil, nil)
		}
	} else {
		// Interaction branch: full SetInteraction port closes the NAI-10
		// setInteraction-deferral set (7 fields) atomically.
		n.SetInteraction(InteractionScript, n.huntTarget, hunt.FindNewMode, -1)
	}

	// Common tail: clear huntTarget and reset huntClock.
	n.huntTarget = nil
	n.huntClock = 0

	// Stop-hunting clause: once an NPC finds a huntTarget, it won't
	// hunt again until its interactions are cleared — unless the hunt
	// config explicitly opts into keep-hunting. Matches TS Npc.ts:913-918.
	if !hunt.FindKeepHunting {
		n.huntMode = -1
	}
}
