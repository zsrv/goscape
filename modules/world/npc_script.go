package world

import (
	applog "github.com/goscape/goscape-services/pkg/util/log"
	"github.com/zsrv/goscape/pkg/coordgrid"
	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// Compile-time check: *Npc satisfies script.ActiveNpc.
var _ script.ActiveNpc = (*Npc)(nil)

// NpcType returns the NPC's type id.
func (n *Npc) NpcType() int { return n.typeId }

// NpcX returns the current world x coord.
func (n *Npc) NpcX() int { return n.x }

// NpcZ returns the current world z coord.
func (n *Npc) NpcZ() int { return n.z }

// NpcLevel returns the current plane/level.
func (n *Npc) NpcLevel() int { return n.level }

// NpcUID returns the packed (typeId<<16)|nid identifier.
func (n *Npc) NpcUID() int { return n.uid }

// NpcCategory returns the NPC's category, or -1 if its NpcType is nil.
func (n *Npc) NpcCategory() int {
	if n.typ == nil {
		return -1
	}
	return n.typ.Category
}

// NpcWidth returns the NPC's tile-footprint width. Delegates to the
// existing Width() method (npc.go:236) which returns n.size. NAI-120
// size-aware NPC_RANGE port.
func (n *Npc) NpcWidth() int { return n.Width() }

// NpcLength returns the NPC's tile-footprint length. Delegates to the
// existing Length() method (npc.go:239) which returns n.size. NAI-120
// size-aware NPC_RANGE port.
func (n *Npc) NpcLength() int { return n.Length() }

// LastMovement returns n.lastMovement, satisfying script.ActiveNpc.
// Used by NPC_ARRIVEDELAY (handlers_npc.go). The field is written by
// (*Npc).updateMovement at npc_interaction.go:334 to currentTick + 1
// after any tick the NPC stepped.
func (n *Npc) LastMovement() int { return n.lastMovement }

// Respawnrate returns the NPC type's respawnrate config field
// (uint16 widened to int). Read by NPC_DEL — passed as the duration
// arg to script.WorldVars.RemoveNpc. Mirrors TS
// check(state.activeNpc.type, NpcTypeValid).respawnrate at NpcOps.ts:79.
func (n *Npc) Respawnrate() int { return int(n.typ.RespawnRate) }

// NpcStat returns the current (boosted) stat level for the given stat id.
// Reads n.levels[stat] — seeded from typ.Stats at NewNpc time and maintained
// by ChangeType / Damage / processNpcRegen.
func (n *Npc) NpcStat(stat int) int {
	// DEVIATION NAI-17-D2: defensive bounds check — TS returns undefined
	// on OOB which coerces to NaN downstream; Go would panic, so we
	// clamp to 0.
	if stat < 0 || stat >= objtype.NpcStatCount {
		return 0
	}
	return n.levels[stat]
}

// NpcBaseStat returns the base stat level for the given stat id.
func (n *Npc) NpcBaseStat(stat int) int {
	// DEVIATION NAI-17-D2: see NpcStat above.
	if stat < 0 || stat >= objtype.NpcStatCount {
		return 0
	}
	return n.baseLevels[stat]
}

// AddHeroPoints implements script.ActiveNpc. Credits amount to playerUID on
// the NPC's hero-point ledger. amount < 1 is a no-op (delegated to
// HeroPoints.AddHero). Mirrors TS Npc.heroPoints.addHero(...) at
// NpcOps.ts:479. NAI-120 Bundle 2D.
func (n *Npc) AddHeroPoints(playerUID, amount int) {
	if n.server != nil && n.server.cfg.NodeDebug && applog.TraceEnabled(n.server.log) {
		applog.Trace(n.server.log, "nai128.heropoints.add",
			"npc", n.uid,
			"typeId", n.typeId,
			"playerUID", playerUID,
			"amount", amount,
		)
	}
	n.heroPoints.AddHero(playerUID, amount)
}

// HeroPointsClear resets the NPC's hero-point contributor ledger.
// Implements script.ActiveNpc.HeroPointsClear. Mirrors TS
// npc.heroPoints.clear() at NpcOps.ts:255 (NPC_STATHEAL HP-full branch).
// NAI-162 B1.
func (n *Npc) HeroPointsClear() {
	n.heroPoints.Clear()
}

// TopContributor implements script.ActiveNpc. Returns the playerUID
// with the largest HeroPoints credit, or 0 if the ledger is empty.
// Mirrors TS state.activeNpc.heroPoints.findHero() at NpcOps.ts:115
// (TS returns hash64 -1n on empty; goscape uses 0).
func (n *Npc) TopContributor() int {
	return n.heroPoints.TopContributor()
}

// SetNpcStat writes the NPC's current (boosted) stat. OOB drops silently.
// NAI-120 Bundle 2C.
func (n *Npc) SetNpcStat(stat, level int) {
	if stat < 0 || stat >= objtype.NpcStatCount {
		return
	}
	// `npc.levels[stat] = value` (NpcOps.ts NPC_STATHEAL / _STATADD /
	// _STATSUB @1d25566c), and Npc.levels is a Uint16Array (Npc.ts:50): the
	// element takes its value modulo 65536. NPC_STATHEAL and NPC_STATADD
	// clamp the top only, so a negative constant larger than the current
	// level assigns a negative number and the level wraps to 65xxx.
	n.levels[stat] = int(uint16(level))
}

// NpcVarN reads the per-NPC var at id. Returns 0 for out-of-range ids
// (including any id never written to).
func (n *Npc) NpcVarN(id int) int32 {
	if id < 0 || id >= len(n.varns) {
		return 0
	}
	return n.varns[id]
}

// SetNpcVarN writes val to the per-NPC var at id. Negative ids are
// dropped silently.
//
// Lazy-grow path is reserved for raw &Npc{} test fixtures (e.g.
// npc_hunt_test.go's combat-window setup) that bypass Server.addNpc.
// In production, every NPC enters the world via addNpc →
// resetEntityForRespawn (T3), which sizes n.varns to
// len(server.varnTypes.Configs); a script can only address declared
// varn ids, so id < len(n.varns) holds and the grow branch is
// dormant.
//
// CAVEAT: a script reaching this with id >= len(n.varns) would
// desync n.varns (grown to id+1) from n.varnsString (registry-sized)
// until the next resetEntityForRespawn re-allocates both. This is
// not reachable via declared registry ids — it would require a script
// authoring bug or compiled-script corruption.
func (n *Npc) SetNpcVarN(id int, val int32) {
	if id < 0 {
		return
	}
	if id >= len(n.varns) {
		next := make([]int32, id+1)
		copy(next, n.varns)
		n.varns = next
	}
	n.varns[id] = val
}

// NpcVarNString implements script.ActiveNpc.NpcVarNString. Returns the
// STRING-typed per-NPC var at id, or "" on OOB / unsized slice.
func (n *Npc) NpcVarNString(id int) string {
	if id < 0 || id >= len(n.varnsString) {
		return ""
	}
	return n.varnsString[id]
}

// SetNpcVarNString implements script.ActiveNpc.SetNpcVarNString. OOB
// silently dropped (slice sized to varnTypes.Configs at spawn).
func (n *Npc) SetNpcVarNString(id int, val string) {
	if id < 0 || id >= len(n.varnsString) {
		return
	}
	n.varnsString[id] = val
}

// Teleport moves the NPC to (x, z, level), refreshes its zone
// subscription if the zone changed, and flags the client for a tele
// transition (no walk-anim interpolation). Mirrors TS
// PathingEntity.teleport at PathingEntity.ts:267-298.
//
// Used by NPC_TELE script handler (pkg/script/handlers_npc.go) and by
// AI teleport sites — wanderMode home-tele (npc_interaction.go ~:95)
// and patrolMode waypoint-tele (~:121).
//
// DEVIATION NAI-34 vs TS PathingEntity.teleport — closure status:
//
// CLOSED:
//   - D1 (level clamp to [0, 3]) — NAI-36-T7, both entities.
//   - D2 (unallocated-zone reject via IsZoneAllocated) — NAI-36-T7,
//     both entities.
//   - D5-Player (level-change → moveSpeed=INSTANT + jump=true) —
//     NAI-36-T7.
//   - D5-NPC (level-change → moveSpeed=INSTANT + jump=true) — rev-274.
//     The NpcInfo add-leaf gained a jump bit (crate 66911610), so npc.jump
//     is now a live wire field; the player D5 branch is mirrored in
//     Npc.Teleport.
//   - D3-Player + D3-NPC (focus call from PathingEntity.ts:286-289) —
//     NAI-65, both entities.
//   - D4-Player (lastStepX = x-1; lastStepZ = z from
//     PathingEntity.ts:291-292) — NAI-65.
//
// RESIDUAL (permanent dead-API skips per NAI-66):
//   - D4-NPC: no lastStepX/Z fields on Npc. TS PathingEntity sets
//     these on Npc via inheritance, but no TS reader consumes them
//     on NPC instances (Player.ts:1201-1202 is the only TS reader,
//     scoped to Player only). Closure: requires upstream-TS NPC
//     consumer to materialise — until then, dead-API per
//     dead_api_polish.md.
//
// (D5-NPC was a residual dead-API skip until rev-274: the rsbuf NPC
// add-leaf gained a jump bit, materialising the encoder consumer.
// D5-NPC is now CLOSED — see the CLOSED list above and Npc.Teleport.)
//
// The remaining residual (D4-NPC) is a documented permanent dead-API
// skip, not a blocked-on-future-work item.
//
// Body order (focus, refresh, tele=true) matches TS
// PathingEntity.ts:286-293.
func (n *Npc) Teleport(x, z, level int) {
	// D1: clamp level to [0, 3] per PathingEntity.ts:268-271.
	if level < 0 {
		level = 0
	} else if level > 3 {
		level = 3
	}
	// D2: reject teleports to unallocated zones per PathingEntity.ts:273-278.
	if n.server != nil && !n.server.IsZoneAllocated(level, x, z) {
		return
	}

	prevX, prevZ, prevLevel := n.x, n.z, n.level
	n.x, n.z, n.level = x, z, level

	// NAI-65 D3-NPC: focus call from TS PathingEntity.ts:286-289.
	// Npc width=length=size (square; from typ.Size at NewNpc).
	dir := coordgrid.Face(prevX, prevZ, x, z)
	moveX := coordgrid.MoveX(n.x, dir)
	moveZ := coordgrid.MoveZ(n.z, dir)
	n.focus(coordgrid.Fine(moveX, n.size), coordgrid.Fine(moveZ, n.size), false)

	// Full zone presence (collision-follow + zone swap) per TS
	// PathingEntity.ts:293 → refreshZonePresence(:163-188).
	refreshNpcZonePresence(n.server, n, prevX, prevZ, prevLevel)
	n.tele = true

	// D5-NPC (rev-274): level-change → INSTANT + jump per
	// PathingEntity.ts:295-298. Previously a documented dead-API skip
	// (no NPC encoder read npc.jump); the rev-274 NpcInfo add-leaf jump
	// bit (crate 66911610) materialised the consumer, so the player D5
	// branch is now mirrored for NPCs.
	if prevLevel != level {
		n.moveSpeed = MoveSpeedInstant
		n.jump = true
	}
}

// TeleJump teleports and makes the move an instant one, on the same level too:
// whoever sees the NPC has it appear there. TS PathingEntity.teleJump
// (PathingEntity.ts:281-285), as Player.TeleJump: the two writes are made even
// if the destination was refused.
func (n *Npc) TeleJump(x, z, level int) {
	n.Teleport(x, z, level)
	n.moveSpeed = MoveSpeedInstant
	n.jump = true
}

// PlaySpotAnim schedules a spotanim on the NPC for this tick at the given
// height with the given client-side delay. Delegates to n.SpotAnim which
// sets the spotanimID/Height/Delay fields and OR-merges NpcMaskSpotAnim.
// NAI-120 Bundle 2C.
func (n *Npc) PlaySpotAnim(id, height, delay int) {
	n.SpotAnim(id, height, delay)
}

// TargetOp returns n.targetOp. ActiveNpc interface adapter for NPC_GETMODE
// (NAI-36).
func (n *Npc) TargetOp() int {
	return n.targetOp
}

// HasWaypoints reports whether the NPC has waypoints queued. Mirrors TS
// PathingEntity.hasWaypoints (waypointIndex !== -1); cross-reference
// (*Player).HasWaypoints (player_script.go). ActiveNpc-interface adapter
// for NPC_DESTINATION (rev-274).
func (n *Npc) HasWaypoints() bool {
	return n.waypointIndex != -1
}

// WaypointDestination returns the raw packed coord stored at
// waypoints[0] — the route's FINAL destination tile (the queue is stored
// reversed: [dest, …, first_step]). ActiveNpc-interface adapter for
// NPC_DESTINATION (TS NpcOps.ts:575-581 @dee467c8, which pushes
// waypoints[0]). Only meaningful while HasWaypoints() is true; see the
// interface doc for the QueueWaypoint level-nibble note.
func (n *Npc) WaypointDestination() int {
	return n.waypoints[0]
}

// ClearInteraction is the ActiveNpc-interface adapter for n.clearInteraction
// (NAI-36). Production caller is the NPC_SETMODE script handler.
func (n *Npc) ClearInteraction() {
	n.clearInteraction()
}

// ResetDefaults is the ActiveNpc-interface adapter for n.resetDefaults
// (NAI-36). Production caller is the NPC_SETMODE script handler (NULL
// mode + no-target fallthrough).
func (n *Npc) ResetDefaults() {
	n.resetDefaults()
}

// ClearPatrol is the ActiveNpc-interface adapter for n.clearPatrol
// (NAI-36). Production caller is the NPC_SETMODE script handler when
// the new mode is PATROL.
func (n *Npc) ClearPatrol() {
	n.clearPatrol()
}

// SetTargetOp sets n.targetOp directly (no interaction binding).
// ActiveNpc-interface adapter used by NPC_SETMODE for both clear-target
// and target-binding branches (NAI-36).
func (n *Npc) SetTargetOp(mode int) {
	n.targetOp = mode
}

// SetInteractionScript binds the NPC's interaction to target via
// InteractionScript with mode as the targetOp/op argument. Type-switches
// the script-side script.Active* interface value to the underlying
// world-side concrete entity, then delegates to n.SetInteraction. Mirrors
// TS Npc.setInteraction(Interaction.SCRIPT, target, mode) at
// NpcOps.ts:225-228.
//
// The 4-arg signature passes com=-1 as the TS-faithful "no com" sentinel
// (TS calls setInteraction with only 3 args; goscape carries the
// targetSubject.com snapshot as a fourth arg with -1 sentinel matching
// the TS `com ? com : -1` coercion at SetInteraction body).
//
// Passing nil is a defensive no-op: the caller (NPC_SETMODE handler)
// already routes null targets through resetDefaults instead.
func (n *Npc) SetInteractionScript(target any, mode int) {
	var ent entity
	switch t := target.(type) {
	case *Player:
		ent = t
	case *Npc:
		ent = t
	case *entitypkg.Loc:
		ent = t
	case *entitypkg.Obj:
		ent = t
	default:
		// Should not happen — script-side resolution narrows to one of
		// the four concrete world-side types via interface dispatch.
		// If the type-switch misses, no-op rather than panic so
		// production stays alive.
		return
	}
	n.SetInteraction(InteractionScript, ent, mode, -1)
}

// buildNpcScriptState initialises a ScriptState for an NPC-anchored
// script run. Pure — no side effects on server state — so callers can
// test the target-dispatch logic in isolation.
//
// NAI-11: target may be nil (AI_TIMER/DESPAWN/QUEUE* paths), or a
// concrete value satisfying one of the Active* interfaces. The
// type-switch wires the matching ScriptState field and pointer flag.
// Check order matters: ActivePlayer first (most specific), ActiveNpc
// last (so a Player target doesn't accidentally fall into the
// OtherActiveNpc branch via interface promotion). This mirrors the TS
// ScriptRunner.init target-dispatch at Engine-TS/.../ScriptRunner.ts:84-116.
func (s *Server) buildNpcScriptState(
	sf *script.ScriptFile,
	npc script.ActiveNpc,
	target any,
	trigger script.ServerTriggerType,
	intArgs []int,
	stringArgs []string,
) *script.ScriptState {
	state := script.Init(sf, nil, false, intArgs, stringArgs)
	state.Trigger = trigger
	state.NodeDebug = s.cfg.NodeDebug
	state.Log = s.log
	state.ActiveNpc = npc
	state.OwnerNpc = npc
	state.Pointers |= script.PtrActiveNpc
	state.Provider = s.scriptProvider
	state.World = s.worldVars
	state.Configs = s.configsView
	state.Inv = s.invLookup
	state.LocOps = s.locOps
	state.Npcs = s.npcLookup
	// NPC-anchored scripts need PlayerLookup to resolve UIDs via finduid /
	// p_finduid. Without it, content-driven NPC retaliation breaks:
	// [ai_queue1,_] gosub(npc_default_retaliate) calls finduid on the
	// stored %npc_aggressive_player UID; nil PlayerLookup makes finduid
	// short-circuit to 0 and the proc returns before npc_setmode(opplayer2)
	// runs. Mirrors buildPlayerScriptState at modules/world/script.go:62.
	state.PlayerLookup = s
	state.LineValidator = s.scriptLineValidator()

	switch t := target.(type) {
	case nil:
		// No secondary pointer.
	case script.ActivePlayer:
		// TS: self=Npc, target=Player → _activePlayer = target, PtrActivePlayer.
		state.Self = t
		state.Pointers |= script.PtrActivePlayer
	case script.ActiveLoc:
		state.ActiveLoc = t
		state.Pointers |= script.PtrActiveLoc
	case script.ActiveObj:
		state.ActiveObj = t
		state.Pointers |= script.PtrActiveObj
	case script.ActiveNpc:
		state.OtherActiveNpc = t
		state.Pointers |= script.PtrOtherActiveNpc
	}

	return state
}

// runNpcScript initialises a ScriptState anchored on npc (not a
// player) and routes the result via resumeOrFinishNpc. Safe to call
// with a nil scriptFile (no-op) so callers don't have to nil-check
// the trigger lookup. Mirrors runScript at modules/world/script.go:14.
//
// NAI-11: target is the interaction target for AI_*PLAYER / AI_*NPC /
// AI_*LOC / AI_*OBJ triggers. Pass nil for AI_TIMER and DESPAWN paths
// (no secondary entity). QUEUE* paths bypass runNpcScript entirely
// post-NAI-123 — processNpcQueue expands the call so it can write
// state.LastInt before resumeOrFinishNpc. The type-switch in
// buildNpcScriptState wires the matching ScriptState field and pointer
// flag; ActivePlayer is checked first so a *Player target never
// accidentally falls into the OtherActiveNpc branch.
//
// If the script suspends (Execution == NpcSuspended), the state is
// stored on the NPC and Npc.turn() resumes it when the NPC's delay
// expires via the prefix block added in NAI-2.
func (s *Server) runNpcScript(
	sf *script.ScriptFile,
	npc script.ActiveNpc,
	target any,
	trigger script.ServerTriggerType,
	intArgs []int,
	stringArgs []string,
) {
	if sf == nil {
		return
	}
	state := s.buildNpcScriptState(sf, npc, target, trigger, intArgs, stringArgs)
	s.resumeOrFinishNpc(state, npc)
}

// runNpcScriptOnce runs sf on npc and is done with it, paused or not. TS runs
// two kinds of script so, with ScriptRunner.execute and without
// Npc.executeScript around it: the one a walk trigger starts and the one a
// hunt starts by findnewmode=queueN. If such a script delays the npc, the
// npc is delayed, and the rest of the script never runs.
func (s *Server) runNpcScriptOnce(sf *script.ScriptFile, npc script.ActiveNpc, trigger script.ServerTriggerType, intArgs []int) {
	if sf == nil {
		return
	}
	state := s.buildNpcScriptState(sf, npc, nil, trigger, intArgs, nil)
	if err := s.executeScript(state, nil); err != nil {
		s.logScriptExecuteError("npc script execute error", state, err)
		s.reportScriptError(state, err, nil, npc)
	}
	script.Release(state)
}

// resumeOrFinishNpc is the shared post-Execute handler for both fresh
// NPC-anchored runs (from runNpcScript) and resumed runs (from
// Npc.turn()). Mirrors resumeOrFinish at modules/world/script.go:30
// but routes via the ActiveNpc interface instead of ActivePlayer.
func (s *Server) resumeOrFinishNpc(state *script.ScriptState, npc script.ActiveNpc) {
	if err := s.executeScript(state, nil); err != nil {
		s.logScriptExecuteError("npc script execute error", state, err)
		s.reportScriptError(state, err, nil, npc)
		// NAI-55: fall through. Symmetric to resumeOrFinish; routes
		// Aborted via (*Npc).OnScriptFinishedOrAborted (NPCs have no
		// modals, so the method is just the match-guard). Mirrors TS
		// Npc.executeScript tail at Npc.ts:226-228.
	}
	switch state.Execution {
	case script.Finished, script.Aborted:
		// NAI-54: TS Npc.ts:226-228 — only nulls activeScript when
		// state matches.
		npc.OnScriptFinishedOrAborted(state)
		// PERF-3: terminal — identity guard done; recycle stack buffers.
		script.Release(state)
	case script.NpcSuspended:
		// TS Npc.executeScript (Npc.ts:228-229): `script.activeNpc.activeScript
		// = script` — the operand-resolved npc of the suspending instruction
		// (`.npc_delay` parks it on the secondary npc).
		if holder := state.SuspendNpc(); holder != nil {
			holder.StoreActiveScript(state)
		} else {
			npc.StoreActiveScript(state)
		}
	case script.WorldSuspended:
		// NAI-37 / NAI-156: npc-bound script suspended to world queue.
		// Symmetric to resumeOrFinish (player path, NAI-155).
		//
		// TS Npc.executeScript only queues it here. Another script that is
		// paused on the npc is not touched.
		npc.ClearActiveScript(state)
		delay := state.PopInt()
		s.EnqueueWorldScript(state, delay)
	default:
		// Suspended / PauseButton / CountDialog — a player-suspend state in
		// an NPC-anchored script that carries an active player.
		// buildNpcScriptState binds an ActivePlayer target → state.Self (an
		// ai_opplayer / ai_applayer trigger). TS Npc.executeScript
		// (Npc.ts:225-226 @c86cfd23):
		//   } else { script.activePlayer.activeScript = script; }
		// stores the continuation ON THE ACTIVE PLAYER (state.Self), so the
		// player's tick loop resumes it — mirrored here for TS fidelity
		// rather than dropping it (the old default arm cleared + warned).
		//
		// The pinned content does this in a dozen scripts: an ai_timer /
		// ai_queue / ai_opplayer script takes the player with p_finduid —
		// which is what grants an NPC's script protected access — and then
		// p_delays or opens a dialogue ([ai_timer,nora_t_hagg],
		// [ai_opplayer2,gujuo], the fight arena's ai_queue3 scripts, ...;
		// pkg/script TestPointerFlow_ReferenceContent lists the 55
		// instructions that follow such a suspension). The player's tick loop
		// resumes the continuation with protected access restored
		// (resumeSuspended). (TS's protect-cleanup tail at Npc.ts:232-239
		// runs after this switch — see the ProtectedActivePlayer release
		// below.)
		if holder := state.SuspendPlayer(); holder != nil {
			holder.StoreActiveScript(state)
		} else {
			// TS would null-deref (script.activePlayer is null); clear
			// defensively. Genuinely unreachable.
			s.logScript.Warn("npc script suspended with no active player to hold the continuation; dropping",
				"script", state.Script.Name, "execution", state.Execution)
			npc.ClearActiveScript(state)
		}
	}

	// TS Npc.executeScript tail (Npc.ts:232-239 @c86cfd23): release protected
	// access held on the active player(s) and remove the pointer(s), so a
	// later script / interaction isn't blocked by a stale protect flag. Runs
	// for every outcome (finished / aborted / suspended). Unlike the player
	// dispatcher — which clears only the protagonist's own protect, the
	// protagonist BEING the active player — an NPC-anchored script's active
	// player(s) are SECONDARY (ai_opplayer / ai_applayer targets), released
	// here. The pointer is removed only when the active player is present
	// (TS gates each block on `&& script._activePlayer[2]`). The pointer is
	// there whenever the script took a player with p_finduid.
	releaseProtected(state)
}

// processNpcTimer fires the ai_timer trigger script when timerClock
// reaches timerInterval. Matches TS Npc.processTimers at
// Engine-TS/.../Npc.ts:527-536.
//
// Behaviour:
//   - An npc that was delayed at the start of its turn does not get
//     here. One that became so since, by a script of its own hunt, does,
//     and its timer goes on.
//   - No-op when timerInterval <= 0 (unset or explicitly disabled
//     via SetTimer with a non-positive value).
//   - timerClock increments once per call when conditions pass.
//   - timerClock resets to 0 ONLY after a successful script fire.
//     If no ai_timer trigger script is registered for the NPC's
//     type, timerClock stays at threshold and retries every tick —
//     matches TS's "script may be registered later" semantics.
func (s *Server) processNpcTimer(n *Npc) {
	if n.timerInterval <= 0 {
		return
	}
	n.timerClock++
	if n.timerClock < n.timerInterval {
		return
	}
	if n.typ == nil || s.scriptProvider == nil {
		return
	}
	sf := s.scriptProvider.GetByTrigger(script.TriggerAiTimer, n.typeId, n.typ.Category)
	if sf == nil {
		return
	}
	s.runNpcScript(sf, n, nil, script.TriggerAiTimer, nil, nil)
	n.timerClock = 0
}

// processNpcRegen ticks the regen clock UP against a cached interval and,
// at each expiry, converges every levels[i] one step toward baseLevels[i].
// Matches TS Npc.processRegen at Engine-TS/src/engine/entity/Npc.ts:511-531
// @2e3bcf43 (dbfb82be "fix: NPC stat regen (#74)" rewrote the 244 countdown):
//
//	private processRegen() {
//	    if (++this.regenClock >= this.regenInterval) {
//	        // Every time we regen, let's reload regen interval from NPC type
//	        // This seems to match NPC behavior for when they change type, the
//	        // regenrate doesn't update until a regen happens
//	        // See: Vorkath in OSRS
//	        const type = NpcType.get(this.type);
//	        this.regenInterval = type.regenrate;
//	        this.regenClock = 0;
//	        // Regen the stats
//	        ...converge levels toward baseLevels...
//	    }
//	}
//
// Contract changes vs 244:
//   - Clock counts UP (pre-incremented, >= interval), not down.
//   - regenInterval is a CACHED snapshot refreshed from NpcType only at
//     each proc — a changeType mid-interval keeps the OLD period until
//     the next regen happens, then adopts the new type's regenrate.
//   - Both clock and interval init 0 → first-turn-alive proc (1 >= 0).
//   - regenrate 0 no longer disables regen: interval caches 0, so the
//     stats converge EVERY tick (TS has no zero-guard at the pin).
func (s *Server) processNpcRegen(n *Npc) {
	n.regenClock++
	if n.regenClock < n.regenInterval {
		return
	}
	// goscape defensive (TS NpcType.get would throw on a missing type).
	if n.typ == nil {
		return
	}
	n.regenInterval = n.typ.RegenRate
	n.regenClock = 0
	// NAI-17: iterate all 6 stats, converging levels[i] toward
	// baseLevels[i]. Mirrors TS Npc.ts:521-529 (unchanged logic).
	for i := range objtype.NpcStatCount {
		switch {
		case n.levels[i] < n.baseLevels[i]:
			n.levels[i]++
		case n.levels[i] > n.baseLevels[i]:
			n.levels[i]--
		}
	}
}

// processNpcQueue walks the NPC's queue, decrementing delays and
// firing ready entries as fresh NPC-anchored script runs. Iterates
// by index so a request appended mid-pass (via a fired script calling
// EnqueueScriptForTrigger again) is visible in the same iteration —
// preserves TS's "speedup quirk" at Npc.ts:538-560.
//
// Delay only decrements when the NPC is not delayed (TS Npc.ts:544-547
// "purposely only decrements the delay when the npc is not delayed").
// Removal happens BEFORE firing (TS request.unlink() precedes the script).
//
// NAI-123: req.LastInt is copied into state.LastInt before execution,
// mirroring TS Npc.ts:554-555 (state.lastInt = request.lastInt). The
// queued arg is NOT a positional script arg (TS request.args is always
// [] at the only enqueue site Npc.ts:242); ai_queueN scripts read it
// via the last_int opcode → state.LastInt.
func (s *Server) processNpcQueue(n *Npc) {
	if n.typ == nil {
		return
	}
	// TS Npc.processQueue (Npc.ts:561-564) opens with `if (!this.isActive)
	// return;`. turn() has already checked isValid() before the timers ran,
	// but an ai_timer script earlier in this same turn can npc_del the npc;
	// its queue must not be decremented or fired after that.
	if n.dead {
		return
	}
	// TS `for (const request of this.queue.all())` — LinkList cursor
	// semantics (linkListWalk): an ai_queue entry queued by the last entry's
	// script is not processed until the next turn, so a self-requeueing
	// ai_queue script does not fire a turn early.
	all := func(*script.NpcQueueRequest) bool { return true }
	seq := func(r *script.NpcQueueRequest) *uint64 { return &r.Seq }
	linkListWalk(&n.queue, seq, all, func(req *script.NpcQueueRequest, _ bool) {
		// "purposely only decrements the delay when the npc is not delayed"
		if !n.delayed {
			req.Delay--
		}
		if n.delayed || req.Delay > 0 {
			return
		}
		trigger := req.Trigger
		lastIntArg := req.LastInt
		// TS request.unlink() before the script runs; req is dead after this.
		linkListRemove(&n.queue, seq, req.Seq)
		if s.scriptProvider == nil {
			return
		}
		sf := s.scriptProvider.GetByTrigger(trigger, n.typeId, n.typ.Category)
		if sf == nil {
			return
		}
		if s.cfg.NodeDebug && applog.TraceEnabled(s.logScript) {
			applog.Trace(s.logScript, "nai128.npc.queuefire",
				"npc", n.uid,
				"typeId", n.typeId,
				"trigger", int(trigger),
				"sf", sf.Name,
				"lastInt", lastIntArg,
			)
		}
		state := s.buildNpcScriptState(sf, n, nil, trigger, nil, nil)
		state.LastInt = lastIntArg
		s.resumeOrFinishNpc(state, n)
	})
}
