package world

import (
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// serverNpcLookup implements script.NpcLookup by linearly iterating
// s.npcs (S7f-D2 — direct-scan vs TS's NpcIterator(DISTANCE)-then-closest
// shape at NpcOps.ts:347-380). huntvis filtering on FindClosest* is
// active via huntvisGate (closes NAI-33-D1 / S7f-D1).
type serverNpcLookup struct{ s *Server }

// Compile-time assertion: serverNpcLookup must satisfy script.NpcLookup.
var _ script.NpcLookup = serverNpcLookup{}

// FindClosestNpcByType is NPC_FIND: the NPC of type typeID nearest to
// (level, x, z) among those the TS NpcIterator yields in DISTANCE mode.
// Mirrors TS NpcOps.ts:336-366 @e1dea19f:
//
//	const npcs = new NpcIterator(World.currentTick, level, x, z, distance, huntvis, NpcIteratorType.DISTANCE);
//	for (const npc of npcs) {
//	    if (npc && npc.type === npcType.id) {
//	        const npcDistance = CoordGrid.euclideanSquaredDistance(position, npc);
//	        if (npcDistance <= closestDistance) { closestNpc = npc; closestDistance = npcDistance; }
//	    }
//	}
//
// The candidates and their ORDER come from script.NpcIterator, the port of
// that TS iterator: zones from (maxX, maxZ) downwards, each zone's NPCs in
// reverse list order, only NPCs that pass isValid() (Zone.getAllNpcsSafe —
// active and not delayed), within `distance` (distanceToSW) and passing the
// huntvis line check. The `<=` makes the LAST candidate at the minimum
// distance win, so the order decides ties.
//
// This used to scan the server's NPC array instead. That array still holds
// NPCs that are dead and waiting to respawn and ones in npc_delay, so
// npc_find could bind active_npc to an NPC that is not in the world; ties
// went to the highest nid rather than the last in zone order.
func (l serverNpcLookup) FindClosestNpcByType(level, x, z, dist, typeID, huntvis int) script.ActiveNpc {
	return l.findClosestNpc(level, x, z, dist, huntvis, func(n script.ActiveNpc) bool {
		return n.NpcType() == typeID
	})
}

// FindClosestNpcByCategory is NPC_FINDCAT: FindClosestNpcByType with the
// filter `NpcType.get(npc.type).category === npcCategory` (TS
// NpcOps.ts:369-401).
func (l serverNpcLookup) FindClosestNpcByCategory(level, x, z, dist, cat, huntvis int) script.ActiveNpc {
	if l.s.npcTypes == nil {
		return nil
	}
	return l.findClosestNpc(level, x, z, dist, huntvis, func(n script.ActiveNpc) bool {
		id := n.NpcType()
		if id < 0 || id >= len(l.s.npcTypes.Configs) {
			return false
		}
		nt := l.s.npcTypes.Configs[id]
		return nt != nil && nt.Category == cat
	})
}

// findClosestNpc is the shared NPC_FIND / NPC_FINDCAT body: walk the
// DISTANCE-mode NpcIterator and keep the last candidate with the smallest
// squared euclidean distance.
func (l serverNpcLookup) findClosestNpc(level, x, z, dist, huntvis int, want func(script.ActiveNpc) bool) script.ActiveNpc {
	it := script.NewDistanceNpcIterator(l, l.s.scriptLineValidator(), l.s.currentTick,
		level, x, z, dist, huntvis, -1)
	var closest script.ActiveNpc
	bestDist := 1<<53 - 1 // Number.MAX_SAFE_INTEGER
	// Created and drained right here, so it cannot be stale and Drain cannot
	// fail; the whole scan runs inside the one instruction.
	_ = it.Drain(l.s.currentTick, func(n script.ActiveNpc) bool {
		if !want(n) {
			return true
		}
		dx, dz := n.NpcX()-x, n.NpcZ()-z
		if d := dx*dx + dz*dz; d <= bestDist {
			closest = n
			bestDist = d
		}
		return true
	})
	return closest
}

// FindNpcByUID resolves a packed NPC UID to the live NPC at that slot
// only when the NPC's typeId matches the high-16-bit `expectedType`
// embedded in the UID. Mirrors TS NpcOps.ts:26-40:
//
//	const slot = npcUid & 0xffff;
//	const expectedType = (npcUid >> 16) & 0xffff;
//	const npc = World.getNpc(slot);
//	if (!npc || npc.type !== expectedType) { ... return null }
//
// NAI-120 Bundle 2A.
func (l serverNpcLookup) FindNpcByUID(uid int) script.ActiveNpc {
	slot := uid & 0xffff
	expectedType := (uid >> 16) & 0xffff
	if slot < 0 || slot >= len(l.s.npcs) {
		return nil
	}
	n := l.s.npcs[slot]
	if n == nil || n.typeId != expectedType {
		return nil
	}
	return n
}

// huntvisGate applies the HuntVisOff/LineOfSight/LineOfWalk filter
// using the server's scriptLineValidator. Nil-validator → pessimistic
// allow, matching the pkg/script iterator convention at
// npc_iterator.go:138-141 (npcVisibleViaLineOfSight).
//
// Arg tuple (1, 1, 1, 0) and iterator-as-src ordering mirror TS
// NpcIterator DISTANCE-mode at ScriptIterators.ts:348/351 — NOT the
// player-iterator-reversed shape at line 216 (see PlayerIterator
// passesFilter for that variant). Closes NAI-33-D1 / S7f-D1 for the
// FindClosestNpc* family.
func (l serverNpcLookup) huntvisGate(level, srcX, srcZ, dstX, dstZ, huntvis int) bool {
	switch huntvis {
	case objtype.HuntVisOff:
		return true
	case objtype.HuntVisLineOfSight:
		lv := l.s.scriptLineValidator()
		if lv == nil {
			return true
		}
		return lv.HasLineOfSight(level, srcX, srcZ, dstX, dstZ, 1, 1, 1, 0)
	case objtype.HuntVisLineOfWalk:
		lv := l.s.scriptLineValidator()
		if lv == nil {
			return true
		}
		return lv.HasLineOfWalk(level, srcX, srcZ, dstX, dstZ, 1, 1, 1, 0)
	}
	return true
}

// ZoneNpcs returns all valid NPCs in the zone at (level, zoneX, zoneZ).
// Mirrors TS Zone.getAllNpcsSafe(true) consumed by NpcIterator
// (ScriptIterators.ts:330,341). Zone resolution via pkg/zone.ZoneMap.Get
// which masks the world coords to zone bounds internally. nil zoneMap
// (defense) and nil zone (off-grid) both return nil. NpcsSafe filters
// non-IsValid entries (zone.go:439). reverse=true mirrors TS
// getAllNpcsSafe(true) traversal order.
func (l serverNpcLookup) ZoneNpcs(level, zoneX, zoneZ int) []script.ActiveNpc {
	if l.s.zoneMap == nil {
		return nil
	}
	z := l.s.zoneMap.Get(level, zoneX, zoneZ)
	if z == nil {
		return nil
	}
	out := make([]script.ActiveNpc, 0, z.NpcsCount())
	for n := range z.NpcsSafe(true) {
		out = append(out, n.(script.ActiveNpc)) // *Npc satisfies both pkg/zone.NpcLike and pkg/script.ActiveNpc (assertion at npc_script.go)
	}
	return out
}
