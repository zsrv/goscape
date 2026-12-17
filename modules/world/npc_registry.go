package world

import (
	"cmp"
	"errors"
	"slices"

	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/rsbuf"
	"github.com/zsrv/goscape/pkg/script"
)

// errNpcsFull: every npc slot is taken. For NPC_ADD the text is what the
// script's error says — the throw of World.getNextNid()
// (EntityList.next, EntityList.ts:34 @3c16994c).
var errNpcsFull = errors.New("[EntityList] no space for new entities")

// spawnBootNpc is the single-spawn step for the boot-time NPC pass. It
// mirrors TS GameMap.loadNpcs (GameMap.ts:131-134 @3c16994c):
//
//	const npc: Npc = new Npc(..., World.getNextNid(), npcType.id, ...);
//	if ((npcType.members && this.members) || !npcType.members) {
//	    World.addNpc(npc, -1);
//	}
//
// The Npc is constructed, with the next nid, ABOVE the members gate. That
// does not use the nid up: World.getNextNid is EntityList.next, a pure
// search, and an id only becomes taken when World.addNpc stores the npc
// (EntityList.set). A members-only NPC skipped on a non-members world is
// never stored, so the spawn after it gets the same nid — the F2P nid
// sequence has NO gaps. (goscape used to burn a nid per skipped NPC, because
// its old allocator advanced a cursor on every call; that was not TS
// behaviour. Checked by running this pin's EntityList.ts: next, next without
// set, next gives 1, 2, 2.)
//
// Contract:
//   - typ nil-check must be done by the caller BEFORE calling (TS
//     printFatalError+continue at :126-129 fires before `new Npc`).
//   - Returns (nil, errNpcsFull) when the registry is full; callers must
//     break the spawn loop on a non-nil error. TS getNextNid throws there,
//     before the gate, so the order of the two checks is kept.
//   - Returns (nil, nil) when the members gate rejects the NPC (no nid
//     consumed, no Npc registered); callers should continue.
//   - Returns (n, nil) on success: NPC is registered and ready.
//
// [gamemap-2]
func (s *Server) spawnBootNpc(typ *objtype.NpcType, typeID, x, z, level int, worldMembers bool) (*Npc, error) {
	// The nid is looked up BEFORE the members gate, as in TS (GameMap.ts:131
	// @3c16994c), so a full registry is reported even for an NPC the gate
	// would have skipped. Looking it up reserves nothing.
	nid := s.allocNpcSlot()
	if nid < 0 {
		return nil, errNpcsFull
	}
	if !shouldSpawnNpc(typ, worldMembers) {
		return nil, nil
	}
	n := NewNpc(nid, typeID, x, z, level, typ)
	// NewNpc(nid, ...) already set n.nid and n.uid correctly — unlike the
	// addNpc production callers which construct NewNpc(0, ...) and rely on
	// addNpc to overwrite nid/uid after slot allocation (NAI-150). No
	// overwrite needed here.
	n.server = s
	s.registerNpcSlot(nid, n)
	s.insertNpcLoop(n)
	if s.rsbuf != nil {
		s.rsbuf.AddNpc(int32(n.nid), int32(n.typeId))
	}
	// Delegate post-registration setup (position restore, zone enter,
	// collision, resetEntityForRespawn, AI_SPAWN trigger) to addNpc with
	// firstSpawn=false — which applies all shared tail logic without
	// re-allocating a slot.
	_ = s.addNpc(n, -1, false)
	return n, nil
}

// npcListSize is the default — and the largest usable — number of NPC ids,
// 0..npcListSize-1. TS Environment.NODE_MAX_NPCS (util/Environment.ts:60
// @3c16994c) defaults to 8191, the size of World.npcs (`new
// NpcList(World.NPCS)`, World.ts:117,171), so the highest nid is 8190. It is one less than the 13-bit id space on purpose:
// 8191 is the NPC_INFO "no more NPCs" terminator (rsbuf.NpcTerminator; the
// rsbuf crate this pin uses writes `pbit(13, 8191)`) and must never be a
// live nid.
const npcListSize = 8191

// npcSlots is the size of this world's npc list: node_max_npcs, as TS sizes
// World.npcs from Environment.NODE_MAX_NPCS (World.ts:117,171 @3c16994c).
// RUN on the pinned EntityList: `new NpcList(3)` hands out 1, 2, 0 and then
// throws "no space for new entities". A value that is not positive falls
// back to the default, and one above 8191 is capped — TS would take it as it
// is and hand out nids the 13-bit nid fields cannot carry (goscape-only
// guard, the same as node_max_players; see npcListSize).
func (s *Server) npcSlots() int {
	if n := s.cfg.NodeMaxNPCs; n > 0 && n <= npcListSize {
		return n
	}
	return npcListSize
}

// allocNpcSlot returns the next free nid, or -1 if every id is taken. Port of
// TS EntityList.next (entity/EntityList.ts:22-35) for NpcList (indexPadding 0):
//
//	for (index = lastUsedIndex + 1; index < length; index++) if free → return
//	for (index = indexPadding;      index < start;  index++) if free → return
//	throw 'no space'
//
// so ids are handed out upwards from the one after the most recently
// REGISTERED id, wrapping round to 0. lastUsedIndex starts at 0, which makes
// the first id 1; id 0 is only reached after the search wraps.
//
// goscape used to hand out 1..8191: it could allocate the terminator value —
// after enough cumulative spawns on a long-running world one NPC got nid
// 8191, which a client reads as end-of-list, dropping that NPC and every add
// after it in the packet — and it never used id 0.
func (s *Server) allocNpcSlot() int {
	size := s.npcSlots()
	start := s.lastUsedNpcSlot + 1
	for i := start; i < size; i++ {
		if s.npcs[i] == nil {
			return i
		}
	}
	for i := 0; i < start && i < size; i++ {
		if s.npcs[i] == nil {
			return i
		}
	}
	return -1
}

// registerNpcSlot records n under nid. TS EntityList.set: storing the entity
// is what moves lastUsedIndex (`this.lastUsedIndex = id`).
func (s *Server) registerNpcSlot(nid int, n *Npc) {
	s.npcs[nid] = n
	s.lastUsedNpcSlot = nid
}

// addNpc registers n in the world. Mirrors TS World.addNpc at
// World.ts:1258-1294.
//
// firstSpawn=true: allocate a slot, register in s.npcs + s.npcLoop
// (the original goscape behavior). firstSpawn=false: skip those —
// used by revertType's respawn cycle (NPC keeps its slot).
//
// Always: tele to (startX, startZ), clear dead flag, toggle collision
// flags on per n.typ.BlockWalk, run resetEntityForRespawn (stats
// reseed + waypoint/queue clear + tele/mask flag), reset animation,
// and (if duration > -1) write n.lifecycleTick.
//
// Caller responsible for synchronisation (called during NewServer or
// under playersMu).
func (s *Server) addNpc(n *Npc, duration int, firstSpawn bool) error {
	if firstSpawn {
		nid := s.allocNpcSlot()
		if nid < 0 {
			return errNpcsFull
		}
		n.nid = nid
		// NAI-150 stretch: refresh uid against the freshly-allocated nid.
		// Production spawn site (server.go:312) constructs NewNpc(0, ...);
		// without this line every spawned NPC retains slot=0 in uid,
		// breaking PROJANIM_NPC and FindNpcByUID for the entire NPC set.
		n.uid = (n.typeId << 16) | n.nid
		n.server = s
		s.registerNpcSlot(nid, n)
		s.insertNpcLoop(n)
		// TS World.addNpc at World.ts:1259-1262 calls rsbuf.addNpc
		// ONLY inside the firstSpawn branch (paired with this.npcs.set).
		// A RESPAWN NPC keeps its rsbuf registration across death/respawn
		// — the despawn-only rsbuf.removeNpc symmetry is preserved in
		// removeNpc below. Pre-fix goscape called AddNpc on every addNpc
		// call (including revertType respawns), re-registering an already-
		// registered slot per tick. Closes world-ops-3 (2026-05-28
		// fresh-audit MED) — paired with the removeNpc DESPAWN-gating
		// edit below for the symmetric lifecycle contract.
		if s.rsbuf != nil {
			s.rsbuf.AddNpc(int32(n.nid), int32(n.typeId))
		}
	}
	n.x = n.startX
	n.z = n.startZ
	n.dead = false
	// Zone enter — mirrors TS World.addNpc at World.ts:1268-1269.
	if s.zoneMap != nil {
		z := s.zoneMap.Get(n.level, n.x, n.z)
		n.zoneListElement = z.EnterNpc(n)
	}
	if s.gamemap != nil {
		switch n.blockWalk {
		case objtype.BlockWalkNPC:
			s.gamemap.ChangeNPCCollision(n.size, n.x, n.z, n.level, true)
		case objtype.BlockWalkAll:
			s.gamemap.ChangeNPCCollision(n.size, n.x, n.z, n.level, true)
			s.gamemap.ChangePlayerCollision(n.size, n.x, n.z, n.level, true)
		}
	}
	s.resetEntityForRespawn(n)
	// TS World.addNpc (World.ts:1320) repeats `npc.playAnimation(-1, 0)` after
	// resetEntity(true); resetEntityForRespawn has just done exactly that
	// (anim -1, delay 0, ANIM mask), so there is nothing further to set.
	// AI_SPAWN trigger queue (matches TS World.ts:1284-1289). Fires
	// unconditionally — for both firstSpawn=true (server boot) and
	// firstSpawn=false (revertType respawn). NPCs without a registered
	// AI_SPAWN script never enter the queue (the script != nil guard).
	// processNpcEventQueue dispatches early in the tick — before
	// processInteractions — per NAI-122 (TS World.ts:356 vs 376).
	// Mirrors the existing AI_DESPAWN producer pattern at npc_ai.go:47-58.
	if s.scriptProvider != nil && n.typ != nil {
		sf := s.scriptProvider.GetByTrigger(
			script.TriggerAiSpawn, n.typeId, n.typ.Category)
		if sf != nil {
			s.npcEventQueue = append(s.npcEventQueue,
				NpcEventRequest{
					Type:   NpcEventSpawn,
					Script: sf,
					Npc:    n,
				})
		}
	}
	if duration > -1 {
		n.lifecycleTick = duration
	}
	return nil
}

// resetEntityForRespawn applies the TS Npc.resetEntity(true) reseed
// (TS Npc.ts:280-317, respawn=true branch) factored out so addNpc and
// revertType (NAI-19 Task 5e) share one definition.
//
// Resets typeId/uid to baseType (with fresh n.typ lookup), reseeds
// all 6 stats from n.typ.Stats, clears heroPoints (TS Npc.ts:292) +
// queue/waypoints, sets tele + the ANIM mask (anim reset), resets hunt fields.
// Does NOT touch n.x/n.z (the caller handles position) or collision
// flags (the caller handles those via gamemap).
func (s *Server) resetEntityForRespawn(n *Npc) {
	// TS Npc.resetEntity(true) at Npc.ts:284 — restore default-south
	// face-angle. Reads n.x, n.z, n.size; none are mutated by the
	// rest of this function so the call order is safe at the top.
	n.unfocus()

	// TS Npc.resetEntity(true) (Npc.ts:284-286): `this.type = this.baseType;
	// this.uid = ...`. It does NOT raise CHANGE_TYPE: a respawn/heavy revert
	// re-adds the NPC to observers through the tele path, and the add leaf
	// already carries the type. Raising the mask as well made the low-def
	// mask block replay a change-type on top of the re-add.
	if n.typeId != n.baseType {
		n.typeId = n.baseType
		n.uid = (n.typeId << 16) | n.nid
		if newTyp := n.lookupType(n.baseType); newTyp != nil {
			n.typ = newTyp
		}
	}
	// TS Npc.ts:288 — `this.playAnimation(-1, 0)`, "reset animation or last
	// anim has a chance to appear on respawn". With anim -1 playAnimation
	// always assigns and raises the ANIM mask (Npc.ts:456-466); the mask is
	// what tells an observer's client to stop the previous animation.
	n.animID = -1
	n.animDelay = 0
	n.masks |= rsbuf.NpcMaskAnim
	if n.typ != nil {
		for i := range min(objtype.NpcStatCount, len(n.typ.Stats)) {
			v := int(n.typ.Stats[i])
			n.levels[i] = v
			n.baseLevels[i] = v
		}
	}
	// TS Npc.ts:292 — clear heroPoints contributor ledger on respawn.
	// The Npc struct is reused across respawn cycles; old contributors
	// would otherwise linger into the next life. NAI-120 Bundle 2D
	// follow-up.
	n.heroPoints.Clear()
	n.queue = nil
	n.waypointIndex = -1
	n.tele = true
	n.huntClock = 0
	n.huntTarget = nil
	if n.typ != nil {
		n.huntRange = int(n.typ.HuntRange)
		n.huntMode = n.typ.HuntMode
	}

	// TS Npc.resetEntity(true) varn re-seed loop (Npc.ts:296-306).
	// Per-type defaults: STRING → "" (TS uses undefined; goscape uses
	// zero-value string per DEVIATION-NAI-121-D2); INT → 0; everything
	// else → -1. Defensive (DEVIATION-NAI-121-D3): if s.varnTypes is nil
	// (test path) the loop is a no-op and reads fall back to slice
	// defaults. (goscape defensive; TS skips this check.)
	if s.varnTypes != nil {
		if len(n.varns) != len(s.varnTypes.Configs) {
			n.varns = make([]int32, len(s.varnTypes.Configs))
			n.varnsString = make([]string, len(s.varnTypes.Configs))
		}
		for i, vt := range s.varnTypes.Configs {
			switch vt.Type {
			case objtype.ScriptVarTypeString:
				n.varnsString[i] = ""
			case objtype.ScriptVarTypeInt:
				n.varns[i] = 0
			default:
				n.varns[i] = -1
			}
		}
	}

	// TS Npc.resetEntity(true) at Npc.ts:307 @3c16994c calls resetDefaults()
	// after the varsString fill. resetDefaults (Npc.ts:411-425) clears the
	// interaction state (target/targetOp/apRange/apRangeCalled/targetSubject/
	// faceEntity) and re-seeds targetOp/huntMode/huntrange/huntClock/
	// huntTarget/timerInterval from the type. (n *Npc).resetDefaults() is the full port,
	// so nothing needs re-applying inline. 2026-05-28 fresh-audit row
	// npc-core-1.
	n.resetDefaults()
}

// removeNpc marks n as logically absent from the world. Mirrors TS
// World.removeNpc at World.ts:1296-1319.
//
// Per TS: scales `duration` by player count, runs zone.leave (now wired),
// flips isActive=false (n.dead=true in goscape), toggles
// collision flags off per n.typ.BlockWalk, and branches on lifecycle:
//   - DESPAWN: rsbuf.RemoveNpc, release the registry slot, take the npc
//     out of s.npcLoop (removeNpcLoop) and run n.Cleanup(), as TS does.
//   - RESPAWN+duration>-1: writes n.lifecycleTick = scaledDuration.
func (s *Server) removeNpc(n *Npc, duration int) {
	// Zone leave — mirrors TS World.removeNpc at World.ts:1297-1299.
	if s.zoneMap != nil && n.zoneListElement != nil {
		z := s.zoneMap.Get(n.level, n.x, n.z)
		z.LeaveNpc(n, n.zoneListElement)
		n.zoneListElement = nil
	}
	n.dead = true
	if s.gamemap != nil {
		switch n.blockWalk {
		case objtype.BlockWalkNPC:
			s.gamemap.ChangeNPCCollision(n.size, n.x, n.z, n.level, false)
		case objtype.BlockWalkAll:
			s.gamemap.ChangeNPCCollision(n.size, n.x, n.z, n.level, false)
			s.gamemap.ChangePlayerCollision(n.size, n.x, n.z, n.level, false)
		}
	}
	if n.lifecycle == NpcLifecycleDespawn {
		// NAI-19: TS World.ts:1312-1315 — rsbuf.removeNpc fires ONLY in
		// the DESPAWN branch (paired with this.npcs.remove +
		// npc.cleanup()). A RESPAWN NPC keeps its rsbuf registration
		// across death/respawn; pre-fix goscape called RemoveNpc
		// unconditionally before this branch, so a respawning NPC was
		// unregistered then re-registered every cycle. world-ops-3
		// (2026-05-28 fresh-audit MED) — paired with the addNpc
		// firstSpawn-gating edit above. Release the registry slot, leave
		// s.npcLoop and run Cleanup. Order matters: both before Cleanup,
		// because Cleanup sets n.nid = -1.
		if s.rsbuf != nil {
			s.rsbuf.RemoveNpc(int32(n.nid))
		}
		s.npcs[n.nid] = nil
		s.removeNpcLoop(n)
		n.Cleanup()
	} else if n.lifecycle == NpcLifecycleRespawn && duration > -1 {
		n.lifecycleTick = s.scaleByPlayerCount(duration)
	}
}

// insertNpcLoop adds n to s.npcLoop at its place in ascending-nid order.
//
// TS iterates `this.npcs` — an EntityList — with
//
//	*[Symbol.iterator]() { for (const index of this.ids) { ... yield this[index]; } }
//
// (EntityList.ts:37-47 @3c16994c): `ids` is indexed by nid, so every loop
// over the world's npcs runs in ascending nid order, not in the order the
// npcs were added. goscape appended, which matches only until the first
// freed slot is reused. Keeping the slice sorted gives every reader the TS
// order; processNpcs additionally walks it live (see there).
//
// Every npc in the slice holds its slot (removeNpcLoop takes a DESPAWN npc
// out the moment it is removed), so the nids in it are distinct and sorted.
func (s *Server) insertNpcLoop(n *Npc) {
	i, _ := s.npcLoopIndex(n.nid)
	s.npcLoop = slices.Insert(s.npcLoop, i, n)
}

// npcLoopIndex is where the npc with this nid is in s.npcLoop, or where it
// would be inserted.
func (s *Server) npcLoopIndex(nid int) (int, bool) {
	return slices.BinarySearchFunc(s.npcLoop, nid, func(e *Npc, nid int) int {
		return cmp.Compare(e.nid, nid)
	})
}

// removeNpcLoop takes n out of s.npcLoop. TS World.removeNpc does
// `this.npcs.remove(npc.nid)` for a DESPAWN npc: from that statement on no
// loop over the world's npcs yields it, the one in progress included
// (EntityList's iterator reads `ids` as it goes).
//
// goscape left the npc in the slice until the end of the tick. It was then
// still handed its turn, which did nothing; but Cleanup had set its nid to
// -1, and a slice with a -1 in the middle is not sorted: an npc added later
// in the same tick with a lower nid than the removed one could be inserted
// behind npcs with higher nids, and stayed there. From then on the world's
// npcs took their turns in another order than TS's.
//
// Call it before Cleanup, while n still has its nid.
func (s *Server) removeNpcLoop(n *Npc) {
	i, found := s.npcLoopIndex(n.nid)
	if !found || s.npcLoop[i] != n {
		if i = slices.Index(s.npcLoop, n); i < 0 {
			return
		}
	}
	s.npcLoop = slices.Delete(s.npcLoop, i, i+1)
}
