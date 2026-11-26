package world

import (
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/coordgrid"
)

// TestRebuildZones_ActiveZoneOrderIsInsertionOrder pins the order in which
// a player's active zones are delivered: TS iterates a Set
// (NetworkPlayer.updateZones, NetworkPlayer.ts:333 @9aadcec4), i.e. the
// order BuildArea.rebuildZones added them — x ascending, then z ascending
// (BuildArea.ts:31-55 @9aadcec4).
func TestRebuildZones_ActiveZoneOrderIsInsertionOrder(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.x, p.z, p.level = 3200, 3200, 0
	p.originX, p.originZ = 3200, 3200
	p.buildArea.rebuildZones()

	got := p.buildArea.activeZoneList()
	if len(got) != 49 || len(got) != len(p.buildArea.activeZones) {
		t.Fatalf("active zones: got %d in the list, %d in the set, want 49", len(got), len(p.buildArea.activeZones))
	}
	// Recompute the expected order the way the TS loops run.
	var want []int
	cx, cz := p.x>>3, p.z>>3
	for x := cx - 3; x <= cx+3; x++ {
		for z := cz - 3; z <= cz+3; z++ {
			want = append(want, coordgrid.ZoneIndex(x<<3, z<<3, p.level))
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("active zone order differs from the x-then-z insertion order\n got %v\nwant %v", got[:6], want[:6])
	}
	// A second rebuild starts over rather than appending.
	p.buildArea.rebuildZones()
	if n := len(p.buildArea.activeZoneList()); n != 49 {
		t.Errorf("after a second rebuild the list has %d entries, want 49", n)
	}
}
