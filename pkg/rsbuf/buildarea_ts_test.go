package rsbuf

import (
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/coordgrid"
)

// The expected values in this file were produced by running the BuildArea of
// Engine-TS's later in-tree rsbuf (src/network/rsbuf/build.ts at the 274
// pin) under bun on the same inputs; this pin, e1dea19f, has that code only
// as the @2004scape/rsbuf crate. TestTSParity checks the same code against
// the crate's own wasm build over whole simulated ticks; these are the
// small, readable cases.

// TestBuildArea_Resize_TS feeds resize the tracked-player count it would
// see on successive ticks. want is TS's (viewDistance, lastResize) after
// each call.
func TestBuildArea_Resize_TS(t *testing.T) {
	steps := []struct{ tracked, viewDistance, lastResize int }{
		// At the cap: one tile tighter every tick.
		{250, 14, 0},
		{250, 13, 0},
		{250, 12, 0},
		// Room again: nothing for nine ticks, then one tile wider per tick.
		{249, 12, 1},
		{249, 12, 2},
		{249, 12, 3},
		{249, 12, 4},
		{249, 12, 5},
		{249, 12, 6},
		{249, 12, 7},
		{249, 12, 8},
		{249, 12, 9},
		{249, 13, 10},
		{249, 14, 11},
		{249, 15, 12},
		// Back at the preferred distance: the counter starts over.
		{249, 15, 0},
		{249, 15, 1},
		// Full again.
		{250, 14, 0},
		{100, 14, 1},
		{100, 14, 2},
		{100, 14, 3},
		{100, 14, 4},
		{100, 14, 5},
		{100, 14, 6},
		{100, 14, 7},
		{100, 14, 8},
		{100, 14, 9},
		{100, 15, 10},
		{100, 15, 0},
		{100, 15, 1},
	}

	b := newBuildArea()
	for i, step := range steps {
		b.Players.Clear()
		for pid := range step.tracked {
			b.Players.Insert(int32(pid + 1))
		}
		b.resize()
		if b.ViewDistance != step.viewDistance || b.lastResize != step.lastResize {
			t.Fatalf("step %d (tracked %d): viewDistance=%d lastResize=%d, TS has %d and %d",
				i, step.tracked, b.ViewDistance, b.lastResize, step.viewDistance, step.lastResize)
		}
	}
}

// TestBuildArea_Resize_FloorAndForce: the view never shrinks below one
// tile, and a forced view distance is left alone.
func TestBuildArea_Resize_FloorAndForce(t *testing.T) {
	b := newBuildArea()
	for pid := range preferredPlayers {
		b.Players.Insert(int32(pid + 1))
	}
	for range 20 {
		b.resize()
	}
	if b.ViewDistance != 1 || b.lastResize != 0 {
		t.Errorf("after 20 full ticks: viewDistance=%d lastResize=%d, TS has 1 and 0", b.ViewDistance, b.lastResize)
	}

	b.ForceViewDistance = true
	b.ViewDistance = 9
	b.resize()
	if b.ViewDistance != 9 || b.lastResize != 0 {
		t.Errorf("forced: viewDistance=%d lastResize=%d, TS has 9 and 0", b.ViewDistance, b.lastResize)
	}
}

// nearbyFixture places sixteen players (pids 2..17) around an observer
// (pid 1) standing at (3200, 0, 3200), registered in both the zone map and
// the tile grid in pid order.
func nearbyFixture() (players *[2048]*Player, grid map[uint32][]int32, zm *zoneMap) {
	offsets := [][2]int{
		{14, 14}, {0, -14}, {-14, 0}, {-13, 5}, {3, 0}, {0, 0}, {-1, -1}, {1, 1},
		{0, 1}, {2, -2}, {-6, 6}, {13, -13}, {14, -13}, {15, 0}, {0, 2}, {-2, 0},
	}
	players = new([2048]*Player)
	grid = map[uint32][]int32{}
	zm = newZoneMap()
	players[1] = newPlayer(1)
	players[1].Coord = coordgrid.PackCoord(0, 3200, 3200)
	for i, off := range offsets {
		pid := int32(i + 2)
		x, z := 3200+off[0], 3200+off[1]
		p := newPlayer(pid)
		p.Coord = coordgrid.PackCoord(0, x, z)
		players[pid] = p
		grid[uint32(p.Coord)] = append(grid[uint32(p.Coord)], pid)
		zm.Zone(x, 0, z).AddPlayer(pid)
	}
	return players, grid, zm
}

// TestBuildArea_GetNearbyPlayers_Order_TS pins which players a search
// returns and in what order, at the full view distance (zone walk) and at
// shrunken ones (nearest first).
func TestBuildArea_GetNearbyPlayers_Order_TS(t *testing.T) {
	players, grid, zm := nearbyFixture()

	tests := []struct {
		name         string
		viewDistance int
		want         []int32
	}{
		// Zone by zone, west to east then south to north; pid 15 at +15
		// is in range here. Inside a zone the order is the zone set's
		// table order, not insertion order: the observer's own zone holds
		// pids 6, 7, 9, 10 and 16 in an 8-bucket table, where they sit at
		// id & 7 — 16, 9, 10, 6, 7.
		{"zones at 15", 15, []int32{4, 5, 8, 12, 17, 3, 11, 16, 9, 10, 6, 7, 13, 14, 15, 2}},
		// Spiral out from the observer's own tile. Pids 3 and 4 stand at
		// exactly -14 on one axis, which the spiral never visits.
		{"nearest at 14", 14, []int32{7, 9, 10, 8, 16, 17, 11, 6, 12, 5, 13, 14, 2}},
		{"nearest at 2", 2, []int32{7, 9, 10, 8, 16}},
		// Pid 8 at (-1, -1) is within one tile but on the unvisited edge.
		{"nearest at 1", 1, []int32{7, 9, 10}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBuildArea()
			b.ViewDistance = tt.viewDistance
			got := b.GetNearbyPlayers(players, grid, zm, 1, 3200, 0, 3200)
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, TS has %v", got, tt.want)
			}
		})
	}
}

// TestBuildArea_ZoneOrderIsTableOrder: a player that leaves a zone and comes
// back takes the same bucket again, so it is visited where it was before —
// unlike an insertion-ordered set, which would move it to the end. (The
// in-tree TS rsbuf of later pins keeps a JS Set per zone and does move it.)
func TestBuildArea_ZoneOrderIsTableOrder(t *testing.T) {
	players, grid, zm := nearbyFixture()
	zm.Zone(3200, 0, 3200).RemovePlayer(6)
	zm.Zone(3200, 0, 3200).AddPlayer(6)

	b := newBuildArea()
	got := b.GetNearbyPlayers(players, grid, zm, 1, 3200, 0, 3200)
	want := []int32{4, 5, 8, 12, 17, 3, 11, 16, 9, 10, 6, 7, 13, 14, 15, 2}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestBuildArea_RebuildPlayers_TS: a rebuild drops the tracked set and
// resets the view distance, starting one tile short when the new location
// already holds a full set of players.
func TestBuildArea_RebuildPlayers_TS(t *testing.T) {
	for _, tt := range []struct{ neighbours, viewDistance int }{
		{249, 15},
		{250, 14},
	} {
		players := new([2048]*Player)
		grid := map[uint32][]int32{}
		for i := range tt.neighbours {
			pid := int32(i + 2)
			p := newPlayer(pid)
			p.Coord = coordgrid.PackCoord(0, 3200+i%5, 3200+(i/5)%5)
			players[pid] = p
			grid[uint32(p.Coord)] = append(grid[uint32(p.Coord)], pid)
		}

		b := newBuildArea()
		b.Players.Insert(5)
		b.ViewDistance = 3
		b.lastResize = 7
		b.rebuildPlayers(players, grid, 1, 3200, 0, 3200)

		if b.ViewDistance != tt.viewDistance || b.lastResize != 0 || b.Players.Len() != 0 {
			t.Errorf("%d neighbours: viewDistance=%d lastResize=%d tracked=%d, TS has %d, 0 and 0",
				tt.neighbours, b.ViewDistance, b.lastResize, b.Players.Len(), tt.viewDistance)
		}
	}
}
