package world

import (
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// What a hunting npc finds is listed as TS HuntIterator lists it: zones from
// high x to low x and from high z to low z, and within a zone the newest
// first. huntAll picks by a random number, so another order is another
// target.
func TestHuntListsCandidatesNewestFirst(t *testing.T) {
	// Two zones, west and east of each other, with two candidates each.
	const west, east, z = 3096, 3104, 3106

	setup := func(t *testing.T) (*Server, *Npc) {
		s := newServerForScriptTest(t)
		n := newNpcForLifecycleTest(t)
		n.server = s
		n.x, n.z, n.level = west, z, 0
		n.huntRange = 10
		return s, n
	}
	check := func(t *testing.T, got []entity, want ...entity) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("candidates: got %v, want %v", got, want)
		}
	}
	all := objtype.NewHuntType(0)
	all.CheckAfk = false

	t.Run("players", func(t *testing.T) {
		s, n := setup(t)
		w1 := addPlayerToServer(t, s, 1, west, z, 0)
		w2 := addPlayerToServer(t, s, 2, west+1, z, 0)
		e1 := addPlayerToServer(t, s, 3, east, z, 0)
		e2 := addPlayerToServer(t, s, 4, east+1, z, 0)
		check(t, n.huntPlayers(s, all), e2, e1, w2, w1)
	})
	t.Run("npcs", func(t *testing.T) {
		s, n := setup(t)
		w1 := addNpcToServerAt(t, s, 10, 1, -1, west, z, 0)
		w2 := addNpcToServerAt(t, s, 11, 1, -1, west+1, z, 0)
		e1 := addNpcToServerAt(t, s, 12, 1, -1, east, z, 0)
		e2 := addNpcToServerAt(t, s, 13, 1, -1, east+1, z, 0)
		check(t, n.huntNpcs(s, all), e2, e1, w2, w1)
	})
	t.Run("objs", func(t *testing.T) {
		s, n := setup(t)
		w1 := addObjToZone(t, s, 0, west, z, 1, -1)
		w2 := addObjToZone(t, s, 0, west+1, z, 1, -1)
		e1 := addObjToZone(t, s, 0, east, z, 1, -1)
		e2 := addObjToZone(t, s, 0, east+1, z, 1, -1)
		check(t, n.huntObjs(s, all), e2, e1, w2, w1)
	})
	t.Run("locs", func(t *testing.T) {
		s, n := setup(t)
		w1 := addLocToZone(t, s, 0, west, z, 1, -1)
		w2 := addLocToZone(t, s, 0, west+1, z, 1, -1)
		e1 := addLocToZone(t, s, 0, east, z, 1, -1)
		e2 := addLocToZone(t, s, 0, east+1, z, 1, -1)
		check(t, n.huntLocs(s, all), e2, e1, w2, w1)
	})
}
