package world

import (
	"errors"
	"slices"
	"testing"

	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/script"
)

// These tests run the script iterators over REAL zones through the
// production cursors (script_zone_cursor.go). The expected sequences are the
// ones the pinned TS produces under bun for the same steps — see
// pkg/script/script_iterator_live_test.go for the harness description; the
// scenario names match.

var (
	_ script.NpcLookup    = serverNpcLookup{}
	_ script.PlayerLookup = (*Server)(nil)
	_ script.LocOps       = (*serverLocOps)(nil)
	_ script.WorldVars    = worldVarsView{}
)

const cursorTick = 100

// pullNames drains it (at tick now) into a list of names, ending with "0" on
// exhaustion or "THROW" on the stale error.
func pullNames[T comparable](next func(now int) (T, bool, error), names map[T]string, now int) []string {
	var out []string
	for range 16 {
		v, ok, err := next(now)
		switch {
		case errors.Is(err, script.ErrOldIterator):
			return append(out, "THROW")
		case !ok:
			return append(out, "0")
		}
		out = append(out, names[v])
	}
	return out
}

func TestZoneNpcCursor_LiveWalk(t *testing.T) {
	type world struct {
		s     *Server
		npcs  map[string]*Npc
		names map[script.ActiveNpc]string
	}
	build := func(t *testing.T, names ...string) *world {
		w := &world{s: setupLookupServer(t), npcs: map[string]*Npc{}, names: map[script.ActiveNpc]string{}}
		for i, name := range names {
			n := setupNpc(t, w.s, 3200+i, 3200, 0) // one zone, entered in order
			w.npcs[name] = n
			w.names[n] = name
		}
		return w
	}
	iterator := func(w *world) func(int) (script.ActiveNpc, bool, error) {
		return script.NewZoneNpcIterator(w.s.npcLookup, cursorTick, 0, 3200, 3200).Next
	}

	t.Run("order is reverse insertion", func(t *testing.T) {
		w := build(t, "a", "b", "c")
		if got, want := pullNames(iterator(w), w.names, cursorTick), []string{"c", "b", "a", "0"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("a not-yet-reached npc is delayed: skipped", func(t *testing.T) {
		w := build(t, "a", "b", "c", "d")
		next := iterator(w)
		first, _, _ := next(cursorTick)
		w.npcs["a"].delayed = true
		got := append([]string{w.names[first]}, pullNames(next, w.names, cursorTick)...)
		if want := []string{"d", "c", "b", "0"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("the npc just returned is removed: the walk carries on", func(t *testing.T) {
		w := build(t, "a", "b", "c")
		next := iterator(w)
		first, _, _ := next(cursorTick)
		w.s.removeNpc(w.npcs["c"], 50)
		got := append([]string{w.names[first]}, pullNames(next, w.names, cursorTick)...)
		if want := []string{"c", "b", "a", "0"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("the NEXT npc is removed: the walk ends", func(t *testing.T) {
		w := build(t, "a", "b", "c")
		next := iterator(w)
		first, _, _ := next(cursorTick)
		w.s.removeNpc(w.npcs["b"], 50)
		got := append([]string{w.names[first]}, pullNames(next, w.names, cursorTick)...)
		if want := []string{"c", "0"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("an npc further on is removed: skipped", func(t *testing.T) {
		w := build(t, "a", "b", "c")
		next := iterator(w)
		first, _, _ := next(cursorTick)
		w.s.removeNpc(w.npcs["a"], 50)
		got := append([]string{w.names[first]}, pullNames(next, w.names, cursorTick)...)
		if want := []string{"c", "b", "0"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("an npc is added during the loop: not visited", func(t *testing.T) {
		w := build(t, "a", "b")
		next := iterator(w)
		first, _, _ := next(cursorTick)
		z := setupNpc(t, w.s, 3205, 3200, 0)
		w.names[z] = "z"
		got := append([]string{w.names[first]}, pullNames(next, w.names, cursorTick)...)
		if want := []string{"b", "a", "0"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("zone read on the first pull, not at construction", func(t *testing.T) {
		w := build(t)
		next := iterator(w)
		a := setupNpc(t, w.s, 3200, 3200, 0)
		w.names[a] = "a"
		if got, want := pullNames(next, w.names, cursorTick), []string{"a", "0"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("stale only when an npc is left", func(t *testing.T) {
		w := build(t, "a", "b")
		next := iterator(w)
		first, _, _ := next(cursorTick)
		if got, want := append([]string{w.names[first]}, pullNames(next, w.names, cursorTick+1)...), []string{"b", "THROW"}; !slices.Equal(got, want) {
			t.Errorf("element left: got %v, want %v", got, want)
		}

		w = build(t, "a", "b")
		next = iterator(w)
		first, _, _ = next(cursorTick)
		w.s.removeNpc(w.npcs["a"], 50)
		if got, want := append([]string{w.names[first]}, pullNames(next, w.names, cursorTick+1)...), []string{"b", "0"}; !slices.Equal(got, want) {
			t.Errorf("nothing left: got %v, want %v", got, want)
		}
	})
}

func TestZonePlayerCursor_LiveWalk(t *testing.T) {
	s := newServerForScriptTest(t)
	names := map[script.ActivePlayer]string{}
	players := map[string]*Player{}
	for i, name := range []string{"a", "b", "c", "d"} {
		p := addPlayerToServer(t, s, i+1, 3200+i, 3200, 0)
		players[name] = p
		names[p] = name
	}
	it := script.NewHuntAllPlayerIterator(s, nil, cursorTick, 0, 3200, 3200, 7, 0)
	first, _, _ := it.Next(cursorTick)
	players["b"].loggingOut = true // not yet reached: skipped when reached
	// "c" is the saved cursor; taking "a" out of the zone only shortens the list.
	players["a"].zoneListElement.Unlink()
	got := append([]string{names[first]}, pullNames(it.Next, names, cursorTick)...)
	if want := []string{"d", "c", "0"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestZoneObjCursor_LiveWalk(t *testing.T) {
	type world struct {
		s     *Server
		objs  map[string]*entitypkg.Obj
		names map[script.ActiveObj]string
	}
	build := func(t *testing.T, names ...string) *world {
		w := &world{s: newZoneTestServer(t), objs: map[string]*entitypkg.Obj{}, names: map[script.ActiveObj]string{}}
		for i, name := range names {
			o := entitypkg.NewObj(0, 3200+i, 3200, entitypkg.LifecycleDespawn, 42, 1)
			w.s.AddObj(o, -1, 100, 0)
			w.objs[name] = o
			w.names[o] = name
		}
		return w
	}
	iterator := func(w *world) func(int) (script.ActiveObj, bool, error) {
		return script.NewZoneObjIterator(worldVarsView{s: w.s}, cursorTick, 0, 3200, 3200).Next
	}
	run := func(t *testing.T, names []string, mutate func(w *world), want []string) {
		t.Helper()
		w := build(t, names...)
		next := iterator(w)
		first, _, _ := next(cursorTick)
		mutate(w)
		if got := append([]string{w.names[first]}, pullNames(next, w.names, cursorTick)...); !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	}

	t.Run("order is reverse insertion", func(t *testing.T) {
		run(t, []string{"a", "b", "c"}, func(*world) {}, []string{"c", "b", "a", "0"})
	})
	t.Run("a not-yet-reached obj goes invalid: skipped", func(t *testing.T) {
		run(t, []string{"a", "b", "c", "d"}, func(w *world) { w.objs["a"].Count = 0 }, []string{"d", "c", "b", "0"})
	})
	t.Run("the obj just returned is removed: the walk carries on", func(t *testing.T) {
		run(t, []string{"a", "b", "c"}, func(w *world) { w.s.RemoveObj(w.objs["c"], 0) }, []string{"c", "b", "a", "0"})
	})
	t.Run("the NEXT obj is removed: the walk ends", func(t *testing.T) {
		run(t, []string{"a", "b", "c"}, func(w *world) { w.s.RemoveObj(w.objs["b"], 0) }, []string{"c", "0"})
	})
	t.Run("an obj further on is removed: skipped", func(t *testing.T) {
		run(t, []string{"a", "b", "c"}, func(w *world) { w.s.RemoveObj(w.objs["a"], 0) }, []string{"c", "b", "0"})
	})
	t.Run("an obj is added during the loop: not visited", func(t *testing.T) {
		run(t, []string{"a", "b"}, func(w *world) {
			w.s.AddObj(entitypkg.NewObj(0, 3203, 3200, entitypkg.LifecycleDespawn, 42, 1), -1, 100, 0)
		}, []string{"b", "a", "0"})
	})
	t.Run("stale only when an obj is left", func(t *testing.T) {
		w := build(t, "a", "b")
		next := iterator(w)
		first, _, _ := next(cursorTick)
		if got, want := append([]string{w.names[first]}, pullNames(next, w.names, cursorTick+1)...), []string{"b", "THROW"}; !slices.Equal(got, want) {
			t.Errorf("element left: got %v, want %v", got, want)
		}
		w = build(t, "a", "b")
		next = iterator(w)
		first, _, _ = next(cursorTick)
		w.s.RemoveObj(w.objs["a"], 0)
		if got, want := append([]string{w.names[first]}, pullNames(next, w.names, cursorTick+1)...), []string{"b", "0"}; !slices.Equal(got, want) {
			t.Errorf("nothing left: got %v, want %v", got, want)
		}
	})
}

func TestZoneLocCursor_LiveWalk(t *testing.T) {
	type world struct {
		s     *Server
		locs  map[string]*entitypkg.Loc
		names map[script.ActiveLoc]string
	}
	// Dynamic locs: Zone.addLoc appends them and Zone.removeLoc unlinks them,
	// in goscape as in TS.
	build := func(t *testing.T, names ...string) *world {
		w := &world{s: newLocTurnTestServer(t), locs: map[string]*entitypkg.Loc{}, names: map[script.ActiveLoc]string{}}
		for i, name := range names {
			l := entitypkg.NewLoc(0, 3200+i, 3200, 1, 1, entitypkg.LifecycleDespawn, 101, 10, 0)
			w.s.AddLoc(l, 100)
			w.locs[name] = l
			w.names[l] = name
		}
		return w
	}
	run := func(t *testing.T, names []string, mutate func(w *world), want []string) {
		t.Helper()
		w := build(t, names...)
		next := script.NewZoneLocIterator(&serverLocOps{s: w.s}, cursorTick, 0, 3200, 3200).Next
		first, _, _ := next(cursorTick)
		mutate(w)
		if got := append([]string{w.names[first]}, pullNames(next, w.names, cursorTick)...); !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	}

	t.Run("order is reverse insertion", func(t *testing.T) {
		run(t, []string{"a", "b", "c"}, func(*world) {}, []string{"c", "b", "a", "0"})
	})
	t.Run("a not-yet-reached loc goes inactive: skipped", func(t *testing.T) {
		run(t, []string{"a", "b", "c", "d"}, func(w *world) { w.locs["a"].IsActive = false }, []string{"d", "c", "b", "0"})
	})
	t.Run("the loc just returned is removed: the walk carries on", func(t *testing.T) {
		run(t, []string{"a", "b", "c"}, func(w *world) { w.s.RemoveLoc(w.locs["c"], 0) }, []string{"c", "b", "a", "0"})
	})
	t.Run("the NEXT (dynamic) loc is removed: the walk ends", func(t *testing.T) {
		run(t, []string{"a", "b", "c"}, func(w *world) { w.s.RemoveLoc(w.locs["b"], 0) }, []string{"c", "0"})
	})
	t.Run("a loc further on is removed: skipped", func(t *testing.T) {
		run(t, []string{"a", "b", "c"}, func(w *world) { w.s.RemoveLoc(w.locs["a"], 0) }, []string{"c", "b", "0"})
	})
	t.Run("a loc is added during the loop: not visited", func(t *testing.T) {
		run(t, []string{"a", "b"}, func(w *world) {
			w.s.AddLoc(entitypkg.NewLoc(0, 3203, 3200, 1, 1, entitypkg.LifecycleDespawn, 101, 10, 0), 100)
		}, []string{"b", "a", "0"})
	})
}
