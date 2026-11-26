package world

import (
	"bytes"
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/rsbuf"
)

// TestRebuildZones_ActiveZoneOrderIsInsertionOrder pins the order in which
// a player's active zones are delivered: TS iterates a Set
// (NetworkPlayer.updateZones, NetworkPlayer.ts:316 @2e3bcf43), i.e. the
// order BuildArea.rebuildZones added them — x ascending, then z ascending
// (BuildArea.ts:31-55).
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

// TestUpdateZones_DeliversInActiveZoneOrder pins that the order reaches the
// wire: a player whose 49 active zones are all new to the client is sent
// one UPDATE_ZONE_FULL_FOLLOWS per zone, in the order TS's
// `for (const zoneIndex of activeZones)` visits them (NetworkPlayer.ts:316
// @2e3bcf43). With the map ranged directly the sequence was different on
// every run.
func TestUpdateZones_DeliversInActiveZoneOrder(t *testing.T) {
	s := newZoneTestServer(t)
	w := loginZoneWatcher(t, s, 1, 5, 3200, 3200)

	var want [][]byte
	for _, idx := range w.buildArea.activeZoneList() {
		z := s.zoneMap.GetByIndex(idx)
		buf := packet.NewPacket(nil)
		rsbuf.EncodeZoneFullFollows(buf, z.X, z.Z, w.originX, w.originZ)
		want = append(want, buf.Bytes())
	}
	if len(want) != 49 {
		t.Fatalf("active zones: %d, want 49", len(want))
	}

	w.updateZones()
	_ = w.client.bufw.Flush()
	var got [][]byte
	for _, pk := range decodeGameStream(t, w.out.Bytes(), [4]uint32{uint32(w.slot), 2, 3, 4}) {
		if pk.name != "UPDATE_ZONE_FULL_FOLLOWS" {
			t.Fatalf("unexpected packet %s", pk.name)
		}
		got = append(got, pk.payload)
	}
	if !slices.EqualFunc(got, want, bytes.Equal) {
		t.Errorf("zones were delivered in another order than the active-zone list\n got %v\nwant %v", got[:min(6, len(got))], want[:6])
	}
}
