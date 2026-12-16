package script

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/zone"
)

// This file pins the script iterators to the TS ones as GENERATORS OVER LIVE
// ZONE STATE. Every expected sequence was produced under bun by a harness
// that takes, verbatim from the pinned Engine-TS: datastruct/{Linkable,
// DoublyLinkable,LinkList,DoublyLinkList}.ts, the Zone list methods
// (enter/leave, addStaticLoc, addLoc, changeLoc, removeLoc, getAll*Safe) and
// all of engine/script/ScriptIterators.ts; the entities are stubs carrying the
// real isValid bodies. One "pull" is the body of the *_FINDNEXT / HUNTNEXT
// handler: the entity's name, "0" for done, "THROW" for the stale error.
//
// The harness ran against the later pin the fix was written for. It applies
// @9aadcec4 unchanged: ScriptIterators.ts differs only in that HUNTALL's
// player scan is the PLAYER branch of HuntIterator (same body), LinkList.ts
// is the same code under util/, and Zone.ts keeps players and npcs on a
// LinkList here, whose all(reverse) is line for line the DoublyLinkList one
// the harness used (tail/prev, cursor saved across the yield).
//
// The fixtures below are built from the same parts as the production cursors
// in modules/world (PullCursor over a validity-filtered live walk; pkg/zone's
// DoublyLinkList for npcs and players, LinkListReverse over a slice for locs
// and objs), with the TS zone's list operations spelled out.

const liveX, liveZ = 3200, 3200

// ---- npcs: one DoublyLinkList per zone ------------------------------------

type liveNpc struct {
	*mockNpc
	name  string
	valid bool
	elem  *zone.Element[*liveNpc]
}

type liveNpcWorld struct {
	*mockNpcLookup
	zones map[[2]int]*zone.DoublyLinkList[*liveNpc]
	byN   map[string]*liveNpc
}

func newLiveNpcWorld() *liveNpcWorld {
	return &liveNpcWorld{mockNpcLookup: &mockNpcLookup{}, zones: map[[2]int]*zone.DoublyLinkList[*liveNpc]{}, byN: map[string]*liveNpc{}}
}

func (w *liveNpcWorld) list(x, z int) *zone.DoublyLinkList[*liveNpc] {
	k := [2]int{x >> 3, z >> 3}
	if w.zones[k] == nil {
		w.zones[k] = &zone.DoublyLinkList[*liveNpc]{}
	}
	return w.zones[k]
}

// addAt is Zone.enter: addTail.
func (w *liveNpcWorld) addAt(name string, x, z int) {
	n := &liveNpc{mockNpc: &mockNpc{x: x, z: z}, name: name, valid: true}
	n.elem = w.list(x, z).AddTail(n)
	w.byN[name] = n
}
func (w *liveNpcWorld) add(name string)           { w.addAt(name, liveX, liveZ) }
func (w *liveNpcWorld) setValid(n string, v bool) { w.byN[n].valid = v } // npc.delayed
// remove is Zone.leave (unlink2) of an npc taken out of the world.
func (w *liveNpcWorld) remove(name string) { w.byN[name].elem.Unlink(); w.byN[name].valid = false }

func (w *liveNpcWorld) ZoneNpcCursor(level, zoneX, zoneZ int) ZoneCursor[ActiveNpc] {
	return PullCursor(func(yield func(ActiveNpc) bool) {
		for n := range w.list(zoneX, zoneZ).All(true) {
			if n.valid && !yield(n) {
				return
			}
		}
	})
}

// ---- players --------------------------------------------------------------

type livePlayer struct {
	*mockPlayer
	name  string
	valid bool
	elem  *zone.Element[*livePlayer]
}

type livePlayerWorld struct {
	*mockPlayerLookup
	zones map[[2]int]*zone.DoublyLinkList[*livePlayer]
	byN   map[string]*livePlayer
}

func newLivePlayerWorld() *livePlayerWorld {
	return &livePlayerWorld{mockPlayerLookup: &mockPlayerLookup{}, zones: map[[2]int]*zone.DoublyLinkList[*livePlayer]{}, byN: map[string]*livePlayer{}}
}

func (w *livePlayerWorld) list(x, z int) *zone.DoublyLinkList[*livePlayer] {
	k := [2]int{x >> 3, z >> 3}
	if w.zones[k] == nil {
		w.zones[k] = &zone.DoublyLinkList[*livePlayer]{}
	}
	return w.zones[k]
}
func (w *livePlayerWorld) add(name string) {
	p := &livePlayer{mockPlayer: &mockPlayer{x: liveX, z: liveZ}, name: name, valid: true}
	p.elem = w.list(liveX, liveZ).AddTail(p)
	w.byN[name] = p
}
func (w *livePlayerWorld) setValid(n string, v bool) { w.byN[n].valid = v } // player.loggingOut
func (w *livePlayerWorld) remove(name string)        { w.byN[name].elem.Unlink(); w.byN[name].valid = false }

func (w *livePlayerWorld) ZonePlayerCursor(level, zoneX, zoneZ int) ZoneCursor[ActivePlayer] {
	return PullCursor(func(yield func(ActivePlayer) bool) {
		for p := range w.list(zoneX, zoneZ).All(true) {
			if p.valid && !yield(p) {
				return
			}
		}
	})
}

// ---- locs and objs: a slice in list order ---------------------------------

type liveLoc struct {
	fakeActiveLoc
	name   string
	valid  bool
	static bool // EntityLifeCycle.RESPAWN
}

type liveLocWorld struct {
	*fakeLocOps
	items []*liveLoc
	byN   map[string]*liveLoc
}

func newLiveLocWorld() *liveLocWorld {
	return &liveLocWorld{fakeLocOps: &fakeLocOps{}, byN: map[string]*liveLoc{}}
}
func (w *liveLocWorld) unlink(l *liveLoc) {
	if i := slices.Index(w.items, l); i >= 0 {
		w.items = slices.Delete(w.items, i, i+1)
	}
}
func (w *liveLocWorld) addTail(l *liveLoc) { w.unlink(l); w.items = append(w.items, l) }

// add is Zone.addStaticLoc.
func (w *liveLocWorld) add(name string) { w.addKind(name, true) }
func (w *liveLocWorld) addKind(name string, static bool) {
	l := &liveLoc{name: name, valid: true, static: static}
	w.byN[name] = l
	w.addTail(l)
}
func (w *liveLocWorld) setValid(n string, v bool) { w.byN[n].valid = v } // loc.isActive

// remove is Zone.removeLoc (Zone.ts:241-256): unlink; a static loc is
// re-appended at the tail; isActive = false.
func (w *liveLocWorld) remove(name string) {
	l := w.byN[name]
	w.unlink(l)
	if l.static {
		w.addTail(l)
	}
	l.valid = false
}

// change is Zone.changeLoc (Zone.ts:229-239): isActive = true; move to tail.
func (w *liveLocWorld) change(name string) {
	l := w.byN[name]
	l.valid = true
	w.addTail(l)
}

func (w *liveLocWorld) ZoneLocCursor(level, x, z int) ZoneCursor[ActiveLoc] {
	return PullCursor(func(yield func(ActiveLoc) bool) {
		for l := range LinkListReverse(func() []*liveLoc { return w.items }) {
			if l.valid && !yield(l) {
				return
			}
		}
	})
}

type liveObj struct {
	*mockActiveObj
	name  string
	valid bool
}

type liveObjWorld struct {
	*mockWorld
	items []*liveObj
	byN   map[string]*liveObj
}

func newLiveObjWorld() *liveObjWorld {
	return &liveObjWorld{mockWorld: newMockWorld(), byN: map[string]*liveObj{}}
}

// add is the list effect of Zone.addObj: addTail.
func (w *liveObjWorld) add(name string) {
	o := &liveObj{mockActiveObj: &mockActiveObj{count: 1}, name: name, valid: true}
	w.byN[name] = o
	w.items = append(w.items, o)
}
func (w *liveObjWorld) setValid(n string, v bool) { w.byN[n].valid = v } // obj.count < 1

// remove is a dynamic obj leaving the zone: unlink, isActive = false.
func (w *liveObjWorld) remove(name string) {
	o := w.byN[name]
	if i := slices.Index(w.items, o); i >= 0 {
		w.items = slices.Delete(w.items, i, i+1)
	}
	o.valid = false
}

func (w *liveObjWorld) ZoneObjCursor(level, zoneX, zoneZ int) ZoneCursor[ActiveObj] {
	return PullCursor(func(yield func(ActiveObj) bool) {
		for o := range LinkListReverse(func() []*liveObj { return w.items }) {
			if o.valid && !yield(o) {
				return
			}
		}
	})
}

// ---- one harness for the four kinds ---------------------------------------

// liveKind is a zone of one entity kind plus a way to make its script
// iterator. pull performs one FINDNEXT at tick `now`.
type liveKind struct {
	add      func(name string)
	setValid func(name string, valid bool)
	remove   func(name string)
	iterator func(tick int) (pull func(now int) string)
}

func pullResult(name string, ok bool, err error) string {
	switch {
	case errors.Is(err, ErrOldIterator):
		return "THROW"
	case err != nil:
		return "ERR:" + err.Error()
	case !ok:
		return "0"
	}
	return name
}

func liveKinds() map[string]func() liveKind {
	return map[string]func() liveKind{
		"npc": func() liveKind {
			w := newLiveNpcWorld()
			return liveKind{w.add, w.setValid, w.remove, func(tick int) func(int) string {
				it := NewZoneNpcIterator(w, tick, 0, liveX, liveZ)
				return func(now int) string {
					n, ok, err := it.Next(now)
					if !ok {
						return pullResult("", ok, err)
					}
					return n.(*liveNpc).name
				}
			}}
		},
		"player": func() liveKind {
			w := newLivePlayerWorld()
			return liveKind{w.add, w.setValid, w.remove, func(tick int) func(int) string {
				it := NewHuntAllPlayerIterator(w, nil, tick, 0, liveX, liveZ, 0, objtype.HuntVisOff)
				return func(now int) string {
					p, ok, err := it.Next(now)
					if !ok {
						return pullResult("", ok, err)
					}
					return p.(*livePlayer).name
				}
			}}
		},
		"loc": func() liveKind {
			w := newLiveLocWorld()
			return liveKind{w.add, w.setValid, w.remove, func(tick int) func(int) string {
				it := NewZoneLocIterator(w, tick, 0, liveX, liveZ)
				return func(now int) string {
					l, ok, err := it.Next(now)
					if !ok {
						return pullResult("", ok, err)
					}
					return l.(*liveLoc).name
				}
			}}
		},
		"obj": func() liveKind {
			w := newLiveObjWorld()
			return liveKind{w.add, w.setValid, w.remove, func(tick int) func(int) string {
				it := NewZoneObjIterator(w, tick, 0, liveX, liveZ)
				return func(now int) string {
					o, ok, err := it.Next(now)
					if !ok {
						return pullResult("", ok, err)
					}
					return o.(*liveObj).name
				}
			}}
		},
	}
}

// drain pulls until "0" or "THROW", inclusive.
func drain(pull func(int) string, now int) []string {
	var out []string
	for range 16 {
		v := pull(now)
		out = append(out, v)
		if v == "0" || v == "THROW" {
			break
		}
	}
	return out
}

// TestScriptIterators_LiveZone_TSVectors runs the same scenario against the
// npc, player, loc and obj iterators. In TS the four give the same answer
// except where noted (a removed STATIC loc is re-appended at the tail).
func TestScriptIterators_LiveZone_TSVectors(t *testing.T) {
	const tick = 100
	type scenario struct {
		name string
		run  func(k liveKind) []string
		want []string
		// wantLoc overrides want for the loc iterator.
		wantLoc []string
	}
	scenarios := []scenario{
		{name: "order is reverse insertion", want: []string{"c", "b", "a", "0"},
			run: func(k liveKind) []string { k.add("a"); k.add("b"); k.add("c"); return drain(k.iterator(tick), tick) }},

		// --- the stale check fires only when a next element exists ---
		{name: "exhausted, then used in a later tick: done, no throw", want: []string{"b", "a", "0", "0", "0"},
			run: func(k liveKind) []string {
				k.add("a")
				k.add("b")
				pull := k.iterator(tick)
				out := drain(pull, tick)
				return append(out, pull(tick+1), pull(tick+1))
			}},
		{name: "part consumed, later tick, an element is left: throw, then done", want: []string{"c", "THROW", "0"},
			run: func(k liveKind) []string {
				k.add("a")
				k.add("b")
				k.add("c")
				pull := k.iterator(tick)
				return []string{pull(tick), pull(tick + 1), pull(tick + 1)}
			}},
		{name: "part consumed, later tick, the rest went invalid: done, no throw", want: []string{"c", "0"},
			run: func(k liveKind) []string {
				k.add("a")
				k.add("b")
				k.add("c")
				pull := k.iterator(tick)
				first := pull(tick)
				k.setValid("a", false)
				k.setValid("b", false)
				return []string{first, pull(tick + 1)}
			}},
		{name: "never pulled, later tick, empty zone: done", want: []string{"0"},
			run: func(k liveKind) []string { return []string{k.iterator(tick)(tick + 1)} }},
		{name: "never pulled, later tick, non-empty zone: throw", want: []string{"THROW"},
			run: func(k liveKind) []string { k.add("a"); return []string{k.iterator(tick)(tick + 1)} }},

		// --- the zone is read live ---
		{name: "created over an empty zone, element added before the first pull: seen", want: []string{"a", "0"},
			run: func(k liveKind) []string { pull := k.iterator(tick); k.add("a"); return drain(pull, tick) }},
		{name: "a not-yet-reached element goes invalid: skipped", want: []string{"d", "c", "b", "0"},
			run: func(k liveKind) []string {
				k.add("a")
				k.add("b")
				k.add("c")
				k.add("d")
				pull := k.iterator(tick)
				first := pull(tick)
				k.setValid("a", false)
				return append([]string{first}, drain(pull, tick)...)
			}},
		{name: "a not-yet-reached element becomes valid: returned", want: []string{"b", "a", "0"},
			run: func(k liveKind) []string {
				k.add("a")
				k.add("b")
				k.setValid("a", false)
				pull := k.iterator(tick)
				first := pull(tick)
				k.setValid("a", true)
				return append([]string{first}, drain(pull, tick)...)
			}},
		{name: "the element just returned is removed: the walk carries on", want: []string{"c", "b", "a", "0"},
			run: func(k liveKind) []string {
				k.add("a")
				k.add("b")
				k.add("c")
				pull := k.iterator(tick)
				first := pull(tick)
				k.remove("c")
				return append([]string{first}, drain(pull, tick)...)
			}},
		// The saved cursor is removed: the walk ends there and never reaches
		// "a". A static loc is instead re-appended at the tail, inactive: the
		// walk follows it there, skips it, and comes back down over "c".
		{name: "the NEXT element is removed", want: []string{"c", "0"}, wantLoc: []string{"c", "c", "a", "0"},
			run: func(k liveKind) []string {
				k.add("a")
				k.add("b")
				k.add("c")
				pull := k.iterator(tick)
				first := pull(tick)
				k.remove("b")
				return append([]string{first}, drain(pull, tick)...)
			}},
		{name: "an element further on is removed: skipped", want: []string{"c", "b", "0"},
			run: func(k liveKind) []string {
				k.add("a")
				k.add("b")
				k.add("c")
				pull := k.iterator(tick)
				first := pull(tick)
				k.remove("a")
				return append([]string{first}, drain(pull, tick)...)
			}},
		{name: "an element is added during the loop: not visited", want: []string{"b", "a", "0"},
			run: func(k liveKind) []string {
				k.add("a")
				k.add("b")
				pull := k.iterator(tick)
				first := pull(tick)
				k.add("z")
				return append([]string{first}, drain(pull, tick)...)
			}},
	}

	for kindName, mk := range liveKinds() {
		for _, sc := range scenarios {
			t.Run(kindName+"/"+sc.name, func(t *testing.T) {
				want := sc.want
				if kindName == "loc" && sc.wantLoc != nil {
					want = sc.wantLoc
				}
				if got := sc.run(mk()); !slices.Equal(got, want) {
					t.Errorf("got %v, want %v", got, want)
				}
			})
		}
	}
}

// TestLocIterator_LiveZone_MovedLocs: Zone.changeLoc, and Zone.removeLoc of a
// static loc, move the loc to the tail of the zone's list, and the reverse
// walk follows its saved cursor there.
func TestLocIterator_LiveZone_MovedLocs(t *testing.T) {
	const tick = 100
	cases := []struct {
		name   string
		build  []string
		mutate func(w *liveLocWorld)
		want   []string
	}{
		{"the loc just returned is changed", []string{"a", "b", "c"}, func(w *liveLocWorld) { w.change("c") }, []string{"c", "b", "a", "0"}},
		{"the next loc is changed: returned, then the walk restarts from the old tail", []string{"a", "b", "c"}, func(w *liveLocWorld) { w.change("b") }, []string{"c", "b", "c", "a", "0"}},
		{"a loc further on is changed: it is now behind the walk", []string{"a", "b", "c", "d"}, func(w *liveLocWorld) { w.change("a") }, []string{"d", "c", "b", "0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newLiveLocWorld()
			for _, n := range c.build {
				w.add(n)
			}
			it := NewZoneLocIterator(w, tick, 0, liveX, liveZ)
			pull := func(now int) string {
				l, ok, err := it.Next(now)
				if !ok {
					return pullResult("", ok, err)
				}
				return l.(*liveLoc).name
			}
			first := pull(tick)
			c.mutate(w)
			if got := append([]string{first}, drain(pull, tick)...); !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}

	// A DYNAMIC loc that is the saved cursor is removed: unlinked for good,
	// so the walk ends (bun: ["c", "0"]).
	w := newLiveLocWorld()
	w.add("a")
	w.addKind("b", false)
	w.add("c")
	it := NewZoneLocIterator(w, tick, 0, liveX, liveZ)
	first, _, _ := it.Next(tick)
	w.remove("b")
	second, ok, err := it.Next(tick)
	if first.(*liveLoc).name != "c" || ok || err != nil {
		t.Errorf("dynamic next loc removed: got %v then (%v, %v, %v), want c then done", first.(*liveLoc).name, second, ok, err)
	}
}

// TestNpcIterator_Distance_LiveZone_TSVectors: the multi-zone scans. The tick
// check sits before the distance / visibility / type filters
// (ScriptIterators.ts:284-298, 271-289), so in a later tick ANY valid npc left
// in the scan throws — in range or not, in the current zone or a later one.
func TestNpcIterator_Distance_LiveZone_TSVectors(t *testing.T) {
	const tick = 100
	const x, z = liveX, liveZ
	type npcAt struct {
		name string
		x, z int
	}
	distance := func(w *liveNpcWorld, d int) func(int) string {
		it := NewDistanceNpcIterator(w, nil, tick, 0, x, z, d, objtype.HuntVisOff, -1)
		return func(now int) string {
			n, ok, err := it.Next(now)
			if !ok {
				return pullResult("", ok, err)
			}
			return n.(*liveNpc).name
		}
	}
	huntAll := func(w *liveNpcWorld, d int) func(int) string {
		it := NewHuntAllNpcIterator(w, nil, nil, tick, 0, x, z, d, objtype.HuntVisOff)
		return func(now int) string {
			n, ok, err := it.Next(now)
			if !ok {
				return pullResult("", ok, err)
			}
			return n.(*liveNpc).name
		}
	}
	cases := []struct {
		name string
		npcs []npcAt
		run  func(w *liveNpcWorld) []string
		want []string
	}{
		{"in range only", []npcAt{{"near", x + 1, z}, {"far", x + 7, z}},
			func(w *liveNpcWorld) []string { return drain(distance(w, 2), tick) }, []string{"near", "0"}},
		{"exhausted, later tick: done", []npcAt{{"near", x + 1, z}, {"far", x + 7, z}},
			func(w *liveNpcWorld) []string { p := distance(w, 2); return append(drain(p, tick), p(tick+1)) }, []string{"near", "0", "0"}},
		{"same tick, the one left is out of range: done", []npcAt{{"far", x + 7, z}, {"near", x + 1, z}},
			func(w *liveNpcWorld) []string { p := distance(w, 2); return []string{p(tick), p(tick)} }, []string{"near", "0"}},
		{"later tick, the one left is out of range: still throws", []npcAt{{"far", x + 7, z}, {"near", x + 1, z}},
			func(w *liveNpcWorld) []string { p := distance(w, 2); return []string{p(tick), p(tick + 1)} }, []string{"near", "THROW"}},
		{"later tick, a valid npc in a later zone of the scan: throws", []npcAt{{"near", x + 1, z}, {"otherZone", x - 8, z - 8}},
			func(w *liveNpcWorld) []string { p := distance(w, 2); return []string{p(tick), p(tick + 1)} }, []string{"near", "THROW"}},
		{"later tick, nothing left anywhere: done", []npcAt{{"near", x + 1, z}},
			func(w *liveNpcWorld) []string { p := distance(w, 2); return []string{p(tick), p(tick + 1)} }, []string{"near", "0"}},
		{"zones x descending then z descending, reverse insertion inside a zone",
			[]npcAt{{"z00a", x, z}, {"z00b", x + 1, z + 1}, {"zx-", x - 1, z}, {"zz-", x, z - 1}, {"zx+", x + 8, z}, {"zz+", x, z + 8}},
			func(w *liveNpcWorld) []string { return drain(distance(w, 9), tick) },
			[]string{"zx+", "zz+", "z00b", "z00a", "zz-", "zx-", "0"}},
		{"npc_huntall, later tick, the one left is out of range: still throws", []npcAt{{"far", x + 7, z}, {"near", x + 1, z}},
			func(w *liveNpcWorld) []string { p := huntAll(w, 2); return []string{p(tick), p(tick + 1)} }, []string{"near", "THROW"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newLiveNpcWorld()
			for _, n := range c.npcs {
				w.addAt(n.name, n.x, n.z)
			}
			if got := c.run(w); !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// TestFindNextHandlers_ExhaustedIteratorInLaterTick runs the four handlers
// themselves: an iterator the script has run dry is not an error in a later
// tick, where each handler used to abort the script on the tick alone.
func TestFindNextHandlers_ExhaustedIteratorInLaterTick(t *testing.T) {
	const tick = 100
	newState := func(now int) *ScriptState {
		mw := newMockWorld()
		mw.tick = now
		return &ScriptState{
			Script:      &ScriptFile{IntOperands: []int32{0}},
			World:       mw,
			IntStack:    make([]int, StackCapacity),
			StringStack: make([]string, StackCapacity),
		}
	}
	handlers := map[string]func(s *ScriptState, exhausted bool) func(*ScriptState) error{
		"NPC_FINDNEXT": func(s *ScriptState, exhausted bool) func(*ScriptState) error {
			w := newLiveNpcWorld()
			w.add("a")
			s.npcIterator = NewZoneNpcIterator(w, tick, 0, liveX, liveZ)
			if exhausted {
				drainAll(func() bool { _, ok, _ := s.npcIterator.Next(tick); return ok })
			}
			return handleNpcFindNext
		},
		"HUNTNEXT": func(s *ScriptState, exhausted bool) func(*ScriptState) error {
			w := newLivePlayerWorld()
			w.add("a")
			it := NewHuntAllPlayerIterator(w, nil, tick, 0, liveX, liveZ, 0, objtype.HuntVisOff)
			s.huntIterator = it
			if exhausted {
				drainAll(func() bool { _, ok, _ := it.Next(tick); return ok })
			}
			return handleHuntNext
		},
		// This pin's NPC_HUNTNEXT reads the same shared huntIterator
		// (ServerOps.ts:124-138 @9aadcec4).
		"NPC_HUNTNEXT": func(s *ScriptState, exhausted bool) func(*ScriptState) error {
			w := newLiveNpcWorld()
			w.add("a")
			it := NewHuntAllNpcIterator(w, nil, nil, tick, 0, liveX, liveZ, 0, objtype.HuntVisOff)
			s.huntIterator = it
			if exhausted {
				drainAll(func() bool { _, ok, _ := it.Next(tick); return ok })
			}
			return handleNpcHuntNext
		},
		"LOC_FINDNEXT": func(s *ScriptState, exhausted bool) func(*ScriptState) error {
			w := newLiveLocWorld()
			w.add("a")
			s.locIterator = NewZoneLocIterator(w, tick, 0, liveX, liveZ)
			if exhausted {
				drainAll(func() bool { _, ok, _ := s.locIterator.Next(tick); return ok })
			}
			return handleLocFindNext
		},
		"OBJ_FINDNEXT": func(s *ScriptState, exhausted bool) func(*ScriptState) error {
			w := newLiveObjWorld()
			w.add("a")
			s.objIterator = NewZoneObjIterator(w, tick, 0, liveX, liveZ)
			if exhausted {
				drainAll(func() bool { _, ok, _ := s.objIterator.Next(tick); return ok })
			}
			return handleObjFindNext
		},
	}
	for name, setup := range handlers {
		t.Run(name+"/exhausted", func(t *testing.T) {
			s := newState(tick + 1)
			h := setup(s, true)
			if err := h(s); err != nil {
				t.Fatalf("exhausted iterator in a later tick: unexpected error %v", err)
			}
			if got := s.PopInt(); got != 0 {
				t.Errorf("pushed %d, want 0", got)
			}
		})
		t.Run(name+"/element left", func(t *testing.T) {
			s := newState(tick + 1)
			h := setup(s, false)
			err := h(s)
			if !errors.Is(err, ErrOldIterator) {
				t.Fatalf("iterator with an element left in a later tick: got %v, want ErrOldIterator", err)
			}
			// the reference names its iterator class: HuntIterator for the
			// two hunts, else Npc / Loc / Obj Iterator
			class := map[string]string{"HUNTNEXT": "HuntIterator", "NPC_HUNTNEXT": "HuntIterator", "NPC_FINDNEXT": "NpcIterator", "LOC_FINDNEXT": "LocIterator", "OBJ_FINDNEXT": "ObjIterator"}[name]
			if want := fmt.Sprintf("[%s] tried to use an old iterator. Create a new iterator instead.", class); err.Error() != want {
				t.Errorf("error text: got %q, want %q", err.Error(), want)
			}
		})
	}
}

func drainAll(next func() bool) {
	for next() {
	}
}

// TestRelease_ClosesIterators: a finished script's iterators are closed, so
// the zone walks they hold suspended are released at once.
func TestRelease_ClosesIterators(t *testing.T) {
	nw, pw, lw, ow := newLiveNpcWorld(), newLivePlayerWorld(), newLiveLocWorld(), newLiveObjWorld()
	for _, n := range []string{"a", "b"} {
		nw.add(n)
		pw.add(n)
		lw.add(n)
		ow.add(n)
	}
	playerIt := NewHuntAllPlayerIterator(pw, nil, 0, 0, liveX, liveZ, 0, objtype.HuntVisOff)
	s := &ScriptState{
		npcIterator:  NewZoneNpcIterator(nw, 0, 0, liveX, liveZ),
		huntIterator: playerIt,
		locIterator:  NewZoneLocIterator(lw, 0, 0, liveX, liveZ),
		objIterator:  NewZoneObjIterator(ow, 0, 0, liveX, liveZ),
	}
	s.npcIterator.Next(0)
	playerIt.Next(0)
	s.locIterator.Next(0)
	s.objIterator.Next(0)

	Release(s)

	if _, ok, _ := s.npcIterator.Next(0); ok {
		t.Error("npc iterator still yields after Release")
	}
	if _, ok, _ := playerIt.Next(0); ok {
		t.Error("player iterator still yields after Release")
	}
	if _, ok, _ := s.locIterator.Next(0); ok {
		t.Error("loc iterator still yields after Release")
	}
	if _, ok, _ := s.objIterator.Next(0); ok {
		t.Error("obj iterator still yields after Release")
	}
	Release(s) // and again: a no-op

	// The shared hunt field holds an npc walk after NPC_HUNTALL.
	nw2 := newLiveNpcWorld()
	nw2.add("a")
	nw2.add("b")
	npcIt := NewHuntAllNpcIterator(nw2, nil, nil, 0, 0, liveX, liveZ, 0, objtype.HuntVisOff)
	s2 := &ScriptState{huntIterator: npcIt}
	npcIt.Next(0)
	Release(s2)
	if _, ok, _ := npcIt.Next(0); ok {
		t.Error("npc hunt iterator still yields after Release")
	}
}
