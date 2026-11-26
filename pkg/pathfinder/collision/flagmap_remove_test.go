package collision

import "testing"

// TestRemoveOnUnallocatedZone_TS: removing a flag from a tile whose zone
// has never been allocated allocates the zone and leaves the tile open.
// The expected values are what this pin's collision map gives — the
// @2004scape/rsmod-pathfinder 5.0.4 wasm package Engine-TS e1dea19f depends
// on, run under bun: taking the roof or the floor flag off a tile of an
// unallocated zone leaves the zone allocated and no bit set on the tile or
// its neighbour. Engine-TS's later in-tree CollisionEngine
// (engine/routefinder/CollisionEngine.ts, after this pin) gives the same for
// every call below, including the raw remove the package does not export.
//
// goscape used to read the tile first, got FlagNull for the missing zone,
// and stored FlagNull&^mask: 0x7ffffffd after removing FlagWallNorth.
func TestRemoveOnUnallocatedZone_TS(t *testing.T) {
	m := NewFlagMap()

	if got := m.Get(3200, 3200, 0); got != FlagNull {
		t.Fatalf("unallocated tile: Get = %#x, TS has %#x", got, FlagNull)
	}

	m.Remove(3200, 3200, 0, FlagWallNorth)
	if got := m.Get(3200, 3200, 0); got != 0 {
		t.Errorf("after Remove(FlagWallNorth) on an unallocated zone: Get = %#x, TS has 0x0", got)
	}
	if !m.IsZoneAllocated(3200, 3200, 0) {
		t.Error("Remove should allocate the zone, as TS does")
	}
	if got := m.Get(3201, 3200, 0); got != 0 {
		t.Errorf("neighbouring tile in the new zone: Get = %#x, TS has 0x0", got)
	}
	if m.IsFlagged(3200, 3200, 0, FlagLoc) {
		t.Error("the tile must not read as flagged for FlagLoc; TS has false")
	}

	// The ordinary case still works on the zone it allocated.
	m.Add(3200, 3200, 0, FlagLoc|FlagWallNorth)
	m.Remove(3200, 3200, 0, FlagWallNorth)
	if got := m.Get(3200, 3200, 0); got != FlagLoc {
		t.Errorf("Add(FlagLoc|FlagWallNorth) then Remove(FlagWallNorth): Get = %#x, TS has %#x", got, FlagLoc)
	}

	// The roof bit is outside FlagNull; removing it from nothing is 0 too.
	m.Remove(3300, 3300, 1, FlagRoof)
	if got := m.Get(3300, 3300, 1); got != 0 {
		t.Errorf("Remove(FlagRoof) on an unallocated zone: Get = %#x, TS has 0x0", got)
	}
}
