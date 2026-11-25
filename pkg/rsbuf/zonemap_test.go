package rsbuf

import (
	"slices"
	"testing"
)

func TestZoneMap_ZoneCreatesOnMiss(t *testing.T) {
	m := newZoneMap()
	z := m.Zone(50, 0, 50)
	if z == nil {
		t.Fatal("Zone returned nil for unknown coord")
	}
	if z.players.len() != 0 || z.npcs.len() != 0 {
		t.Errorf("new zone: players=%d, npcs=%d, want both 0", z.players.len(), z.npcs.len())
	}
}

func TestZoneMap_ZoneIsStable(t *testing.T) {
	m := newZoneMap()
	a := m.Zone(50, 0, 50)
	b := m.Zone(50, 0, 50)
	if a != b {
		t.Errorf("Zone for same coord returned different pointers: %p vs %p", a, b)
	}
}

func TestZoneMap_ZoneKeyedByZoneCoord(t *testing.T) {
	// All x=48..55 fall into the same zone (x>>3=6); zone differs only
	// when x crosses a zone boundary.
	m := newZoneMap()
	a := m.Zone(48, 0, 50)
	b := m.Zone(55, 0, 50) // same zone (55>>3=6)
	c := m.Zone(56, 0, 50) // different zone (56>>3=7)
	if a != b {
		t.Errorf("(48, 0, 50) and (55, 0, 50) should map to same zone")
	}
	if a == c {
		t.Errorf("(48, 0, 50) and (56, 0, 50) should map to different zones")
	}
}

func TestZoneMap_LevelDifferentiates(t *testing.T) {
	m := newZoneMap()
	a := m.Zone(50, 0, 50)
	b := m.Zone(50, 1, 50)
	if a == b {
		t.Errorf("zones at same (x,z) but different level returned same pointer")
	}
}

func TestZoneMap_AxisDifferentiates(t *testing.T) {
	// Confirm x and z are not transposed in packing.
	m := newZoneMap()
	a := m.Zone(8, 0, 0) // zone (1, 0, 0)
	b := m.Zone(0, 0, 8) // zone (0, 0, 1)
	if a == b {
		t.Errorf("(8,0,0) and (0,0,8) should map to different zones")
	}
}

func TestZone_PlayerNpcSetsIndependent(t *testing.T) {
	z := newZone()
	z.AddPlayer(5)
	z.AddNpc(5)
	if !z.players.has(5) {
		t.Error("AddPlayer(5): players[5] missing")
	}
	if !z.npcs.has(5) {
		t.Error("AddNpc(5): npcs[5] missing")
	}
	z.RemovePlayer(5)
	if z.players.has(5) {
		t.Error("RemovePlayer(5): players[5] still present")
	}
	if !z.npcs.has(5) {
		t.Error("RemovePlayer(5) leaked into npcs")
	}
}

func TestZone_RemoveAbsentIsNoop(t *testing.T) {
	z := newZone()
	z.RemovePlayer(99) // never added
	z.RemoveNpc(99)
	if z.players.len() != 0 || z.npcs.len() != 0 {
		t.Errorf("RemovePlayer/RemoveNpc(absent) populated empty sets")
	}
}

func TestZone_AddIdempotent(t *testing.T) {
	z := newZone()
	z.AddPlayer(7)
	z.AddPlayer(7)
	if z.players.len() != 1 {
		t.Errorf("double AddPlayer(7): len = %d, want 1", z.players.len())
	}
}

// TestIDSet_TableOrder pins the iteration order of a zone's id set to the
// hashbrown table the upstream crate uses (IntSet<i32>: identity hash, so an
// id's home bucket is the id masked to the table size). Every case here can
// be worked out by hand from that rule; the parity test checks the same code
// against the wasm build over thousands of inserts and removals.
func TestIDSet_TableOrder(t *testing.T) {
	collect := func(s *idSet) []int32 {
		var out []int32
		for id := range s.all() {
			out = append(out, id)
		}
		return out
	}
	check := func(name string, s *idSet, want ...int32) {
		t.Helper()
		if got := collect(s); !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}

	var s idSet
	check("empty", &s)

	// Up to three ids fit the first table (4 buckets): bucket = id & 3.
	s.add(7)
	s.add(5)
	s.add(2)
	check("4 buckets", &s, 5, 2, 7)

	// The fourth insert grows it to 8 buckets (capacity 7): bucket = id & 7.
	s.add(16)
	check("8 buckets", &s, 16, 2, 5, 7)

	// A collision probes forward: 9 wants bucket 1, 17 wants 1 and gets 3
	// (2 is taken by id 2).
	s.add(9)
	s.add(17)
	check("probe", &s, 16, 9, 2, 17, 5, 7)

	// Adding an id that is already present changes nothing.
	s.add(9)
	check("re-add", &s, 16, 9, 2, 17, 5, 7)

	// Remove and re-insert: the id returns to the first free bucket of its
	// probe sequence, not to the end.
	s.remove(9)
	check("remove", &s, 16, 2, 17, 5, 7)
	s.add(9)
	check("back", &s, 16, 9, 2, 17, 5, 7)
	if s.len() != 6 || !s.has(17) || s.has(3) {
		t.Errorf("len=%d has(17)=%v has(3)=%v, want 6, true, false", s.len(), s.has(17), s.has(3))
	}

	// The eighth distinct id grows the table to 16 buckets: bucket = id & 15,
	// re-inserted in the old table's order (so 17 now collides with nothing
	// but 16's neighbour: 16 -> 0, 17 -> 1, 9 -> 9).
	s.add(4)
	s.add(30)
	check("16 buckets", &s, 16, 17, 2, 4, 5, 7, 9, 30)
}
