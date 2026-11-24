package world

import (
	"runtime/debug"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/script"
)

// turn runs once per tick from processNpcs.
func (n *Npc) turn(s *Server) {
	// === Script-lifecycle prefix (NAI-2..NAI-4) ===
	// Matches TS Npc.ts:112 "if (this.isActive)" guard.
	if !n.dead {
		// Delayed expiration. Matches TS Npc.ts:113.
		if n.delayed && s.currentTick >= n.delayedUntil {
			n.delayed = false
		}
		// Resume suspended script. Matches TS Npc.ts:116-118.
		if !n.delayed && n.activeScript != nil &&
			n.activeScript.Execution == script.NpcSuspended {
			state := n.activeScript
			state.Execution = script.Running
			s.resumeOrFinishNpc(state, n)
		}
	}

	// === Events block (NAI-5 — matches TS Npc.ts:121-151) ===
	if !n.delayed {
		n.lifecycleTick--
		if n.lifecycleTick == 0 {
			s.fireNpcLifecycle(n)
		}
	}

	// === isValid gate (NAI-5 — matches TS Npc.ts:154) ===
	// TS does not end the turn after a lifecycle transition: it falls through
	// to this check, so an NPC that has just respawned or reverted (active,
	// not delayed) runs its hunt/regen/timer/queue/movement in the SAME turn,
	// while one that has just despawned stops here. goscape used to return
	// straight after any transition, which put those clocks one tick behind
	// TS after every respawn and revert.
	if n.dead || n.delayed {
		return
	}

	// === Hunt + consume + regen + timer + queue (NAI-7..10, NAI-6, NAI-4, NAI-3) ===
	s.processNpcHunt(n)    // NAI-7 — matches TS Npc.ts:158-171
	s.consumeHuntTarget(n) // NAI-10 — matches TS Npc.ts:174
	s.processNpcRegen(n)   // NAI-6 — matches TS Npc.ts:176
	s.processNpcTimer(n)
	s.processNpcQueue(n)

	// === Movement / interaction (NAI-11) ===
	n.processMovementInteraction(s)

	// "// Update target facing" — TS Npc.ts:183-184 @2e3bcf43 (ee28c1aa):
	// setFaceEntity() runs after processMovementInteraction, deriving
	// faceEntity from the (possibly just-cleared/just-set) target.
	n.setFaceEntity()

	// PORTING-EXCEPTION (M3, npc-validateDistanceWalked): TS Npc.ts:186 calls
	// validateDistanceWalked() here, which sets this.jump. But rsbuf.computeNpc
	// (World.ts:1047-1073) passes npc.tele and never npc.jump — the NpcInfo
	// protocol has no jump bit — so the NPC call is a no-op on the wire (note
	// TS's own "Dev note: Is this necessary?"). goscape's Npc therefore has no
	// jump field and intentionally omits the call. The player side (real wire
	// effect via computePlayer) is ported in processValidateDistanceWalked. See
	// docs/PORTING.md / fix-tracker M3.
}

// fireNpcLifecycle runs the once-per-cycle lifecycle transition (respawn /
// type-revert / despawn) under a recover that retries next tick on panic,
// mirroring TS Npc.ts:122-150 (try { … } catch { … this.setLifeCycle(1) }).
//
// Returns fired=true when a transition was attempted (respawn, revert or
// despawn); the caller does not act on it — the turn continues either way,
// as in TS — it is there for tests.
//
// On panic the transition is logged and lifecycleTick is re-armed to 1 (TS
// setLifeCycle(1) — retry next tick) instead of letting the panic bubble to
// recoverNpc, which would evict the NPC via removeNpc(n,-1). This is the
// INNER of TS's two recovery layers: inner retry (Npc.ts:144-150) pre-empts
// outer evict (World.ts:681-690 → goscape recoverNpc). ARCH-1.
func (s *Server) fireNpcLifecycle(n *Npc) (fired bool) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("panic in npc lifecycle transition (retrying next tick)",
				"nid", n.nid,
				"typeId", n.typeId,
				"lifecycle", n.lifecycle,
				"err", r,
				"stack", string(debug.Stack()))
			n.lifecycleTick = 1 // TS setLifeCycle(1): retry next tick
			fired = true
		}
	}()
	switch n.lifecycle {
	case NpcLifecycleRespawn:
		if n.dead {
			// Respawn NPC (npc_del) — TS Npc.ts:124-127:
			//   if (!this.isActive) { World.addNpc(this, -1, false); }
			// addNpc does all of it: moves to (startX, startZ), re-activates,
			// enters the zone, plants collision at the start tile, runs
			// resetEntity(true) and queues ai_spawn. It never consults
			// resetOnRevert. goscape used to move the NPC by hand and then
			// call revertType(), which is wrong twice over: on the default
			// path it ran removeNpc on a tile the NPC had not planted flags
			// on (clearing collision another NPC may own there) before
			// adding it back, and for an NPC that died while KEEPALL-morphed
			// (resetOnRevert=false) it only flipped the type — no collision,
			// no resetEntity (hitpoints stayed 0), no ai_spawn.
			//
			// TS addNpc assigns only x and z: the NPC respawns on the level
			// it died on, so n.level is left alone here as well.
			_ = s.addNpc(n, -1, false) // err only on slot-full; firstSpawn=false skips alloc
		} else {
			// Revert NPC (npc_changetype) — TS Npc.ts:128-131.
			n.revertType()
		}
		return true
	case NpcLifecycleDespawn:
		if !n.dead {
			s.removeNpc(n, -1)
			if s.scriptProvider != nil && n.typ != nil {
				sf := s.scriptProvider.GetByTrigger(
					script.TriggerAiDespawn, n.typeId, n.typ.Category)
				if sf != nil {
					s.npcEventQueue = append(s.npcEventQueue,
						NpcEventRequest{
							Type:   NpcEventDespawn,
							Script: sf,
							Npc:    n,
						})
				}
			}
		}
		return true
	}
	return false
}

// QueueWaypoint clears any existing path and sets a single destination.
// Exported for use by pkg/script's ActiveNpc adapter (NAI-36).
// Mirrors TS PathingEntity.queueWaypoint (PathingEntity.ts:255-259) — the
// allowRepath reset is from f0ccbe8a.
func (n *Npc) QueueWaypoint(x, z int) {
	n.waypoints[0] = coordgrid.PackCoord(n.level, x, z)
	n.waypointIndex = 0
	n.allowRepath = AllowRepathBeforeDest
}

// queueWaypoints replaces the current path with the given packed coords.
// Mirrors TS PathingEntity.queueWaypoints (Engine-TS PathingEntity.ts:248-254);
// cross-reference (*Player).queueWaypoints (modules/world/movement.go).
//
// Reverses the input on copy so that internal storage is [dest, …, first_step].
// validateAndAdvanceStep reads waypoints[waypointIndex] starting at n-1 (= first_step) and
// decrements toward 0 (= dest). Truncation drops far-from-dest entries when
// input exceeds the waypoint buffer cap (TS-faithful).
//
// Unexported because external script-VM callers use QueueWaypoint
// (single-step) only.
//
// Empty input clears the path (index stays -1) but still resets allowRepath
// — TS runs setAllowRepath unconditionally (PathingEntity.ts:272, f0ccbe8a).
func (n *Npc) queueWaypoints(packed []int) {
	index := -1
	for input, output := len(packed)-1, 0; input >= 0 && output < len(n.waypoints); input, output = input-1, output+1 {
		n.waypoints[output] = packed[input]
		index++
	}
	n.waypointIndex = index
	n.allowRepath = AllowRepathBeforeDest
}

// Kill is a test-only helper that marks the NPC dead and schedules respawn.
func (n *Npc) Kill() {
	n.dead = true
	n.lifecycleTick = n.respawnRate
	if n.lifecycleTick <= 0 {
		n.lifecycleTick = 50
	}
}
