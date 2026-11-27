package world

import (
	"slices"
	"testing"
)

// TestAllocNpcSlot_NodeMaxNpcs: node_max_npcs is the size of the npc list, as
// TS sizes World.npcs from Environment.NODE_MAX_NPCS (World.ts:117,171
// @3c16994c). RUN on the pinned EntityList: `new NpcList(3)` hands out 1, 2,
// 0 and then throws "[EntityList] no space for new entities". The option
// used to be read by nothing: the list was 8191 whatever it said.
func TestAllocNpcSlot_NodeMaxNpcs(t *testing.T) {
	s := newTestServer(t)
	s.cfg.NodeMaxNPCs = 3
	var got []int
	for range 4 {
		nid := s.allocNpcSlot()
		got = append(got, nid)
		if nid >= 0 {
			s.registerNpcSlot(nid, &Npc{nid: nid})
		}
	}
	if want := []int{1, 2, 0, -1}; !slices.Equal(got, want) {
		t.Errorf("nids handed out: got %v, want %v", got, want)
	}

	// Not positive, or more than the 13-bit id space can carry: the default.
	for _, n := range []int{0, -5, 8192, 100000} {
		s := newTestServer(t)
		s.cfg.NodeMaxNPCs = n
		if got := s.npcSlots(); got != npcListSize {
			t.Errorf("node_max_npcs %d: list size %d, want %d", n, got, npcListSize)
		}
	}
}
