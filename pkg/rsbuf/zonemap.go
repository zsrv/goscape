package rsbuf

import "iter"

// idSet is the set of entity ids a zone holds, iterated in the order the
// rsbuf crate this pin uses iterates it.
//
// Upstream (@2004scape/rsbuf 225.1.7, grid.rs:4-7) keeps each zone's pids and
// nids in an `IntSet<i32>` — a std HashSet with an identity hasher — and
// BuildArea walks that set to decide which players and npcs are introduced
// first (build.rs:196-211, 289-303). The walk stops at the tracking cap and
// the packet budget, and the order of the adds is on the wire, so the set's
// iteration order is observable. It is not insertion order: a hashbrown
// table is iterated by bucket, and with an identity hash an id's bucket is
// the id masked to the table size, probed forward on collision. idSet
// reproduces that table (insert, erase with its tombstone rule, growth and
// in-place rehash) so the order comes out the same; the parity test checks
// it against the wasm build, packet for packet.
//
// The details below are hashbrown's raw table as std uses it on wasm32:
// control-byte groups of 8, EMPTY 0xff, DELETED 0x80, triangular probing by
// group, 7/8 load factor, minimum 4 buckets. h2 (the stored hash fragment)
// is 0 for every id below 2^25, so a full bucket's control byte is 0.
type idSet struct {
	ctrl       []byte  // buckets + idSetGroup control bytes; nil until the first insert
	slots      []int32 // one id per bucket
	mask       int     // buckets - 1
	items      int
	growthLeft int
}

const (
	idSetGroup   = 8
	idSetEmpty   = 0xff
	idSetDeleted = 0x80
	idSetFull    = 0x00 // h2 of any id this package stores
)

func idSetCapacity(mask int) int {
	if mask < 8 {
		return mask
	}
	return (mask + 1) / 8 * 7
}

func idSetBuckets(capacity int) int {
	if capacity < 8 {
		if capacity < 4 {
			return 4
		}
		return 8
	}
	n := 1
	for n < capacity*8/7 {
		n <<= 1
	}
	return n
}

func (s *idSet) setCtrl(i int, v byte) {
	s.ctrl[i] = v
	s.ctrl[((i-idSetGroup)&s.mask)+idSetGroup] = v
}

// firstFree returns the offset in the group at pos of the first EMPTY or
// DELETED control byte, or -1.
func (s *idSet) firstFree(pos int) int {
	for i := range idSetGroup {
		if s.ctrl[pos+i]&0x80 != 0 {
			return i
		}
	}
	return -1
}

func (s *idSet) findInsertSlot(id int32) int {
	pos := int(uint32(id)) & s.mask
	stride := 0
	for {
		if bit := s.firstFree(pos); bit >= 0 {
			index := (pos + bit) & s.mask
			if s.ctrl[index]&0x80 == 0 {
				// A table smaller than a group: the match was in the
				// padding after the last bucket. Take the first free
				// bucket from the start instead.
				index = s.firstFree(0)
			}
			return index
		}
		stride += idSetGroup
		pos = (pos + stride) & s.mask
	}
}

func (s *idSet) find(id int32) int {
	if s.ctrl == nil {
		return -1
	}
	pos := int(uint32(id)) & s.mask
	stride := 0
	for {
		empty := false
		for i := range idSetGroup {
			c := s.ctrl[pos+i]
			if c == idSetFull {
				if index := (pos + i) & s.mask; s.slots[index] == id {
					return index
				}
			} else if c == idSetEmpty {
				empty = true
			}
		}
		if empty {
			return -1
		}
		stride += idSetGroup
		pos = (pos + stride) & s.mask
	}
}

func (s *idSet) resize(capacity int) {
	buckets := idSetBuckets(capacity)
	old := *s
	s.ctrl = make([]byte, buckets+idSetGroup)
	for i := range s.ctrl {
		s.ctrl[i] = idSetEmpty
	}
	s.slots = make([]int32, buckets)
	s.mask = buckets - 1
	s.growthLeft = idSetCapacity(s.mask) - old.items
	for i := range len(old.slots) {
		if old.ctrl[i]&0x80 == 0 {
			index := s.findInsertSlot(old.slots[i])
			s.setCtrl(index, idSetFull)
			s.slots[index] = old.slots[i]
		}
	}
}

func (s *idSet) rehashInPlace() {
	buckets := s.mask + 1
	for i := range buckets {
		if s.ctrl[i]&0x80 != 0 {
			s.ctrl[i] = idSetEmpty
		} else {
			s.ctrl[i] = idSetDeleted
		}
	}
	if buckets < idSetGroup {
		copy(s.ctrl[idSetGroup:idSetGroup+buckets], s.ctrl[:buckets])
	} else {
		copy(s.ctrl[buckets:], s.ctrl[:idSetGroup])
	}
	for i := range buckets {
		if s.ctrl[i] != idSetDeleted {
			continue
		}
		for {
			home := int(uint32(s.slots[i])) & s.mask
			newI := s.findInsertSlot(s.slots[i])
			if ((i-home)&s.mask)/idSetGroup == ((newI-home)&s.mask)/idSetGroup {
				s.setCtrl(i, idSetFull)
				break
			}
			prev := s.ctrl[newI]
			s.setCtrl(newI, idSetFull)
			if prev == idSetEmpty {
				s.setCtrl(i, idSetEmpty)
				s.slots[newI] = s.slots[i]
				break
			}
			s.slots[i], s.slots[newI] = s.slots[newI], s.slots[i]
		}
	}
	s.growthLeft = idSetCapacity(s.mask) - s.items
}

func (s *idSet) add(id int32) {
	// HashSet::insert reserves room for one more before it looks the key up.
	if s.growthLeft == 0 {
		full := 0
		if s.ctrl != nil {
			full = idSetCapacity(s.mask)
		}
		if s.items+1 <= full/2 {
			s.rehashInPlace()
		} else {
			s.resize(max(s.items+1, full+1))
		}
	}
	if s.find(id) >= 0 {
		return
	}
	index := s.findInsertSlot(id)
	if s.ctrl[index] == idSetEmpty {
		s.growthLeft--
	}
	s.setCtrl(index, idSetFull)
	s.slots[index] = id
	s.items++
}

func (s *idSet) remove(id int32) {
	index := s.find(id)
	if index < 0 {
		return
	}
	// A bucket can go back to EMPTY only if no probe sequence could have
	// passed over it as part of a full group; otherwise it becomes a
	// tombstone.
	before := (index - idSetGroup) & s.mask
	lead := 0
	for i := idSetGroup - 1; i >= 0 && s.ctrl[before+i] != idSetEmpty; i-- {
		lead++
	}
	trail := 0
	for i := 0; i < idSetGroup && s.ctrl[index+i] != idSetEmpty; i++ {
		trail++
	}
	if lead+trail >= idSetGroup {
		s.setCtrl(index, idSetDeleted)
	} else {
		s.setCtrl(index, idSetEmpty)
		s.growthLeft++
	}
	s.items--
}

func (s *idSet) has(id int32) bool { return s.find(id) >= 0 }

func (s *idSet) len() int { return s.items }

// all yields the ids in table order.
func (s *idSet) all() iter.Seq[int32] {
	return func(yield func(int32) bool) {
		for i := range len(s.slots) {
			if s.ctrl[i]&0x80 == 0 && !yield(s.slots[i]) {
				return
			}
		}
	}
}

// zone holds the player + npc id sets for a single 8x8-tile zone.
// Mirrors upstream Zone (@2004scape/rsbuf 225.1.7, grid.rs:4-37).
//
// Concurrency: tick-goroutine-owned. No internal synchronization.
type zone struct {
	players idSet // pids
	npcs    idSet // nids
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
