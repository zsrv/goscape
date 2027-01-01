package world

import (
	"slices"

	"github.com/zsrv/goscape/pkg/objtype"
)

// huntNpcs iterates NPCs in zone-subscription within huntRange and returns
// those passing type + category + distance filters. Matches TS
// Npc.huntNpcs at Engine-TS/.../Npc.ts:975-977, which delegates to
// HuntIterator's NPC branch at ScriptIterators.ts:98-120.
//
// Spatial backend: pkg/zone.Zone.NpcsSafe (NAI-28). Iterates zones in
// zoneRadius via s.zoneMap.NearbyZones, type-asserts each NpcLike to *Npc.
//
// Filter coverage (NAI-9):
//   - Range: Chebyshev distance <= n.huntRange
//   - Level match: NearbyZones is level-filtered internally
//   - CheckNpc: type-ID filter (-1 == allow all)
//   - CheckCategory: NpcType.Category filter (-1 == allow all)
//
// CheckVis (NAI-12): LoS/LoW gate wired per TS
// ScriptIterators.ts:113-118 — see gate at the filter chain below.
//
// Does NOT exclude self (TS doesn't either — NPC can appear in its
// own zone's NPC list and pass all filters). Preserves TS quirk.
func (n *Npc) huntNpcs(s *Server, hunt *objtype.HuntType) []entity {
	if s.zoneMap == nil || s.npcTypes == nil {
		return nil
	}
	zoneRadius := 1 + n.huntRange/8
	hunted := s.huntScratch[:0] // PERF-2: scratch reuse, see Server.huntScratch
	for zn := range s.zoneMap.NearbyZonesSeq(n.level, n.x, n.z, zoneRadius) {
		for nl := range zn.NpcsSafe(true) { // newest first, as TS getAllNpcsSafe(true)
			// Type-assertion guard for the NpcLike cyclic-import boundary
			// (pkg/zone defines NpcLike; modules/world/*Npc satisfies it).
			// Production EnterNpc only ever receives *Npc, so ok=false is
			// currently unreachable — kept as forward-compatible safety.
			other, ok := nl.(*Npc)
			if !ok {
				continue
			}
			if hunt.CheckNpc != -1 && other.typeId != hunt.CheckNpc {
				continue
			}
			if hunt.CheckCategory != -1 {
				if other.typeId < 0 || other.typeId >= len(s.npcTypes.Configs) {
					continue
				}
				ot := s.npcTypes.Configs[other.typeId]
				if ot == nil || ot.Category != hunt.CheckCategory {
					continue
				}
			}
			dx := other.x - n.x
			if dx < 0 {
				dx = -dx
			}
			dz := other.z - n.z
			if dz < 0 {
				dz = -dz
			}
			if dx > n.huntRange || dz > n.huntRange {
				continue
			}
			// CheckVis gate — TS ScriptIterators.ts:113-118.
			// gamemap==nil short-circuits to gate-pass; see NAI-12 spec § error handling.
			if hunt.CheckVis == objtype.HuntVisLineOfSight && s.gamemap != nil &&
				!s.gamemap.Pathfinder.LineValidator.HasLineOfSight(
					n.level, n.x, n.z, other.x, other.z, 1, 1, 1, 0) {
				continue
			}
			if hunt.CheckVis == objtype.HuntVisLineOfWalk && s.gamemap != nil &&
				!s.gamemap.Pathfinder.LineValidator.HasLineOfWalk(
					n.level, n.x, n.z, other.x, other.z, 1, 1, 1, 0) {
				continue
			}
			hunted = append(hunted, other)
		}
	}
	s.huntScratch = hunted
	return hunted
}

// huntObjs iterates dynamic objs in zone-radius and returns those
// passing the filter chain. Matches TS Npc.huntObjs at
// Engine-TS/.../Npc.ts:979-981 (HuntIterator OBJ branch at
// ScriptIterators.ts:121-144).
//
// goscape Zone.Objs contains only LifecycleDespawn (dynamic) objs
// by construction (pkg/zone/zone.go:221). Matches TS comment
// "scripting only cares about dynamic objs??" at
// ScriptIterators.ts:122.
//
// isValid gate (npc-hunt-2): mirrors TS Zone.getAllObjsSafe (Zone.ts:
// 411-417) which yields only obj.isValid()==true objs. Obj.isValid
// (Obj.ts:52-62) is false when count<1 or when the base !isActive
// check (Entity.ts:32-34) fails. The reveal/hash64 arm is not
// exercised here — huntObjs passes no hash64. goscape's Zone.Objs is
// a raw slice (no ObjsSafe iterator helper), so the gate is inline.
//
// Filter coverage (NAI-9):
//   - isValid: IsActive && Count>=1
//   - Range: Chebyshev distance <= n.huntRange
//   - CheckObj: obj.Type filter (-1 == allow all)
//   - CheckCategory: ObjType.Category filter (-1 == allow all)
//
// CheckVis (NAI-12): LoS/LoW gate wired per TS
// ScriptIterators.ts:137-142 — see gate at the filter chain below.
func (n *Npc) huntObjs(s *Server, hunt *objtype.HuntType) []entity {
	if s.zoneMap == nil || s.objTypes == nil {
		return nil
	}
	zoneRadius := 1 + n.huntRange/8
	hunted := s.huntScratch[:0] // PERF-2: scratch reuse, see Server.huntScratch
	for zn := range s.zoneMap.NearbyZonesSeq(n.level, n.x, n.z, zoneRadius) {
		for _, o := range slices.Backward(zn.Objs) { // newest first, as TS getAllObjsSafe(true)
			if o == nil {
				continue
			}
			// isValid gate — TS Zone.getAllObjsSafe via Obj.isValid
			// (Obj.ts:52-62 → Entity.ts:32-34).
			if !o.IsActive || o.Count < 1 {
				continue
			}
			if hunt.CheckObj != -1 && o.Type != hunt.CheckObj {
				continue
			}
			if hunt.CheckCategory != -1 {
				if o.Type < 0 || o.Type >= len(s.objTypes.Configs) {
					continue
				}
				ot := s.objTypes.Configs[o.Type]
				if ot == nil || ot.Category != hunt.CheckCategory {
					continue
				}
			}
			dx := o.X - n.x
			if dx < 0 {
				dx = -dx
			}
			dz := o.Z - n.z
			if dz < 0 {
				dz = -dz
			}
			if dx > n.huntRange || dz > n.huntRange {
				continue
			}
			// CheckVis gate — TS ScriptIterators.ts:137-142.
			// gamemap==nil short-circuits to gate-pass; see NAI-12 spec § error handling.
			if hunt.CheckVis == objtype.HuntVisLineOfSight && s.gamemap != nil &&
				!s.gamemap.Pathfinder.LineValidator.HasLineOfSight(
					n.level, n.x, n.z, o.X, o.Z, 1, 1, 1, 0) {
				continue
			}
			if hunt.CheckVis == objtype.HuntVisLineOfWalk && s.gamemap != nil &&
				!s.gamemap.Pathfinder.LineValidator.HasLineOfWalk(
					n.level, n.x, n.z, o.X, o.Z, 1, 1, 1, 0) {
				continue
			}
			hunted = append(hunted, o)
		}
	}
	s.huntScratch = hunted
	return hunted
}

// huntLocs iterates locs in zone-radius and returns those passing
// the filter chain. Matches TS Npc.huntLocs at
// Engine-TS/.../Npc.ts:983-985 (HuntIterator SCENERY branch at
// ScriptIterators.ts:145-167).
//
// Zone.Locs contains both static (Forever) and dynamic (Despawn)
// locs — matches TS getAllLocsSafe(true). The "static" label follows
// pkg/entity/lifecycle.go:8, where LifecycleForever is documented as
// "statics — never despawn" (pkg/zone's AddStaticLoc docstring uses
// "Respawn" for the same concept — a pre-existing terminology drift
// that NAI-9 doesn't attempt to resolve).
//
// Multi-tile locs use SW corner for distance (l.X/l.Z ARE the SW
// corner by goscape entity.Entity convention, matching TS which
// passes {x: loc.x, z: loc.z} to distanceToSW).
//
// isValid gate (npc-hunt-3): mirrors TS Zone.getAllLocsSafe (Zone.ts:
// 459-465) which yields only loc.isValid()==true locs. Loc inherits
// the base Entity.isValid predicate (Entity.ts:32-34) which returns
// isActive. goscape's Zone.Locs is a raw slice (no LocsSafe iterator
// helper), so the gate is inline.
//
// Filter coverage (NAI-9):
//   - isValid: IsActive
//   - Range: Chebyshev distance <= n.huntRange
//   - CheckLoc: loc.Type() filter (-1 == allow all)
//   - CheckCategory: LocType.Category filter (-1 == allow all)
//
// CheckVis (NAI-12): LoS/LoW gate wired per TS
// ScriptIterators.ts:160-165 — see gate at the filter chain below.
func (n *Npc) huntLocs(s *Server, hunt *objtype.HuntType) []entity {
	if s.zoneMap == nil || s.locTypes == nil {
		return nil
	}
	zoneRadius := 1 + n.huntRange/8
	hunted := s.huntScratch[:0] // PERF-2: scratch reuse, see Server.huntScratch
	for zn := range s.zoneMap.NearbyZonesSeq(n.level, n.x, n.z, zoneRadius) {
		for _, l := range slices.Backward(zn.Locs) { // newest first, as TS getAllLocsSafe(true)
			if l == nil {
				continue
			}
			// isValid gate — TS Zone.getAllLocsSafe via Loc.isValid
			// (Entity.ts:32-34).
			if !l.IsActive {
				continue
			}
			if hunt.CheckLoc != -1 && l.Type() != hunt.CheckLoc {
				continue
			}
			if hunt.CheckCategory != -1 {
				if l.Type() < 0 || l.Type() >= len(s.locTypes.Configs) {
					continue
				}
				lt := s.locTypes.Configs[l.Type()]
				if lt == nil || lt.Category != hunt.CheckCategory {
					continue
				}
			}
			dx := l.X - n.x
			if dx < 0 {
				dx = -dx
			}
			dz := l.Z - n.z
			if dz < 0 {
				dz = -dz
			}
			if dx > n.huntRange || dz > n.huntRange {
				continue
			}
			// CheckVis gate — TS ScriptIterators.ts:160-165.
			// gamemap==nil short-circuits to gate-pass; see NAI-12 spec § error handling.
			// FIDELITY: TS passes {loc.x, loc.z} (1×1), not multi-tile width/length;
			// goscape preserves that quirk.
			if hunt.CheckVis == objtype.HuntVisLineOfSight && s.gamemap != nil &&
				!s.gamemap.Pathfinder.LineValidator.HasLineOfSight(
					n.level, n.x, n.z, l.X, l.Z, 1, 1, 1, 0) {
				continue
			}
			if hunt.CheckVis == objtype.HuntVisLineOfWalk && s.gamemap != nil &&
				!s.gamemap.Pathfinder.LineValidator.HasLineOfWalk(
					n.level, n.x, n.z, l.X, l.Z, 1, 1, 1, 0) {
				continue
			}
			hunted = append(hunted, l)
		}
	}
	s.huntScratch = hunted
	return hunted
}
