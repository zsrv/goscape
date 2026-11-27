package world

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// TestNodeMaxNPCsIsTheNpcListSize: world.node_max_npcs is TS NODE_MAX_NPCS,
// the size of the npc list (World.ts:118 `NPCS = Environment.NODE_MAX_NPCS`,
// :150 `new NpcList(World.NPCS)` @2e3bcf43): nids run from 0 to size-1 and
// the spawn after the last free one finds no space.
//
// The nid sequences are the output of RUNNING the pinned NpcList under bun
// for these sizes (next() then set(), size+1 times):
//
//	size 1: 0, then "[EntityList] no space for new entities"
//	size 3: 1, 2, 0, then the same throw
//	size 5: 1, 2, 3, 4, 0, then the same throw
//
// The option used to be declared and read by nothing: the list was 16383
// whatever it said.
func TestNodeMaxNPCsIsTheNpcListSize(t *testing.T) {
	for size, want := range map[int][]int{1: {0}, 3: {1, 2, 0}, 5: {1, 2, 3, 4, 0}} {
		typ := &objtype.NpcType{ID: 1, Size: 1}
		s := newServerForAddNpcAt(t, typ)
		s.cfg.NodeMaxNPCs = size
		w := worldVarsView{s: s}
		var got []int
		for range size {
			npc, err := w.AddNpcAt(0, 3200, 3300, 1, -1)
			if err != nil {
				t.Fatalf("size %d: spawn %d: %v", size, len(got)+1, err)
			}
			got = append(got, npc.(*Npc).nid)
		}
		if !slices.Equal(got, want) {
			t.Errorf("size %d: nids %v, TS %v", size, got, want)
		}
		if _, err := w.AddNpcAt(0, 3200, 3300, 1, -1); !errors.Is(err, errNpcsFull) {
			t.Errorf("size %d: spawn %d: err = %v, want errNpcsFull (TS throws: no space)", size, size+1, err)
		}
	}
}

// TestNodeMaxNPCsUnsetIsTheDefault: a Config built in code leaves the field
// zero; the list is then TS's default 16383.
func TestNodeMaxNPCsUnsetIsTheDefault(t *testing.T) {
	s := newServerForAddNpcAt(t, &objtype.NpcType{ID: 1, Size: 1})
	if got := s.maxNpcs(); got != npcListSize {
		t.Errorf("maxNpcs() with node_max_npcs unset = %d, want %d", got, npcListSize)
	}
}

// TestConfigValidate_NodeMaxNPCsRange: 16383 is the most the wire and rsbuf
// can address (it is the NPC_INFO terminator), so a larger list is refused at
// boot rather than handing that id out — deliberately stricter than TS,
// which takes any number.
func TestConfigValidate_NodeMaxNPCsRange(t *testing.T) {
	for n, ok := range map[int]bool{0: true, 1: true, 8191: true, 16383: true, 16384: false, -1: false} {
		cfg := Config{Enable: true, TCPListenPort: 43594, CachePath: "data/pack", NodeMaxNPCs: n}
		err := cfg.Validate()
		if ok && err != nil {
			t.Errorf("node_max_npcs %d: %v, want valid", n, err)
		}
		if !ok && (err == nil || !strings.Contains(err.Error(), "world.node-max-npcs")) {
			t.Errorf("node_max_npcs %d: err = %v, want a world.node-max-npcs error", n, err)
		}
	}
}
