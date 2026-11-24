package rsbuf

import "slices"

// idSet is an insertion-ordered set of entity ids. It reproduces the
// iteration contract of the JS Set TS keeps per zone (rsbuf/grid.ts:2-3
// @1d25566c): add appends unless the id is already present, delete keeps
// the order of the rest, and iteration visits ids in the order they were
// added. That order is observable: BuildArea walks a zone's set to decide
// which players and npcs are introduced first (rsbuf/build.ts:152,230),
// and the walk stops at the tracking cap and the packet budget. A Go map
// here made that choice random.
type idSet struct {
	ids []int32
}

func (s *idSet) add(id int32) {
	if !slices.Contains(s.ids, id) {
		s.ids = append(s.ids, id)
	}
}

func (s *idSet) remove(id int32) {
	if i := slices.Index(s.ids, id); i >= 0 {
		s.ids = slices.Delete(s.ids, i, i+1)
	}
}

func (s *idSet) has(id int32) bool { return slices.Contains(s.ids, id) }

func (s *idSet) len() int { return len(s.ids) }

// zone holds the player + npc id sets for a single 8x8-tile zone.
// Mirrors TS rsbuf Zone (rsbuf/grid.ts:1-20 @1d25566c).
//
// Concurrency: tick-goroutine-owned. No internal synchronization.
type zone struct {
	players idSet // pids, in insertion order
	npcs    idSet // nids, in insertion order
}

func newZone() *zone { return &zone{} }

// AddPlayer registers pid in this zone. Idempotent.
func (z *zone) AddPlayer(pid int32) { z.players.add(pid) }

// RemovePlayer unregisters pid from this zone. No-op if absent.
func (z *zone) RemovePlayer(pid int32) { z.players.remove(pid) }

// AddNpc registers nid in this zone. Idempotent.
func (z *zone) AddNpc(nid int32) { z.npcs.add(nid) }

// RemoveNpc unregisters nid from this zone. No-op if absent.
func (z *zone) RemoveNpc(nid int32) { z.npcs.remove(nid) }

// zoneMap is the rsbuf-internal spatial index keyed by packed zone
// index. Mirrors upstream grid.rs ZoneMap (src/grid.rs:39-75).
//
// Coord packing (matches upstream grid.rs:54-58 ZoneMap::zone_index
// AND goscape's pkg/coordgrid.ZoneIndex):
//
//	((x >> 3) & 0x7ff) | (((z >> 3) & 0x7ff) << 11) | ((level & 0x3) << 22)
//
// Concurrency: tick-goroutine-owned.
type zoneMap struct {
	zones map[uint32]*zone
}

func newZoneMap() *zoneMap {
	return &zoneMap{
		zones: map[uint32]*zone{},
	}
}

// Zone returns the zone at (x, level, z), creating an empty zone on miss
// and caching it in the map. Mirrors upstream ZoneMap::zone at
// grid.rs:69-74.
//
// Argument order matches goscape's pkg/coordgrid convention (level
// before z) rather than upstream's (x, y, z). The packed key is
// identical.
func (m *zoneMap) Zone(x, level, z int) *zone {
	key := zoneKey(x, level, z)
	if zn := m.zones[key]; zn != nil {
		return zn
	}
	zn := newZone()
	m.zones[key] = zn
	return zn
}

// zoneKey returns the packed zone index. Equivalent to
// pkg/coordgrid.ZoneIndex(x, z, level) but pinned here for
// upstream-side-by-side review against grid.rs:54-58.
func zoneKey(x, level, z int) uint32 {
	return uint32((x>>3)&0x7ff) | uint32((z>>3)&0x7ff)<<11 | uint32(level&0x3)<<22
}
