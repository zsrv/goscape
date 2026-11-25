package script

import "testing"

// locIterTestOps is a fakeLocOps wrapper that returns a fixed slice
// from AllLocsSafe (LocIterator's iteration source post-h-loc-4).
// Independent of fakeLocOps.inZone (the AllLocsInZone slice, shared
// across other tests for MAP_LOCADDUNSAFE-style consumers).
type locIterTestOps struct {
	*fakeLocOps
	zoneLocs    []ActiveLoc
	cursorCalls [][3]int // (level, x, z) of every ZoneLocCursor call
}

// AllLocsSafe returns the test fixture verbatim. The fixture is
// authored in the order the iterator should yield (i.e., the test
// pre-applies any reverse / IsActive transform expected of the
// production serverLocOps.AllLocsSafe implementation). Mirrors the
// fake-snapshot pattern from the pre-h-loc-4 AllLocsInZone version.
func (o *locIterTestOps) AllLocsSafe(level, x, z int, reverse bool) []ActiveLoc {
	o.allLocsSafeCalls = append(o.allLocsSafeCalls, allLocsSafeCall{level, x, z, reverse})
	return o.zoneLocs
}

// ZoneLocCursor is the iterator's source: a walk over the fixture, in the
// order given, read at the first Next.
func (o *locIterTestOps) ZoneLocCursor(level, x, z int) ZoneCursor[ActiveLoc] {
	o.cursorCalls = append(o.cursorCalls, [3]int{level, x, z})
	return lazySliceCursor(func() []ActiveLoc { return o.zoneLocs })
}

func newLocIterTestOps(locs []ActiveLoc) *locIterTestOps {
	return &locIterTestOps{
		fakeLocOps: &fakeLocOps{},
		zoneLocs:   locs,
	}
}

// TestNewZoneLocIteratorStoresFields pins the constructor: tick, level,
// x, z stored verbatim; nothing read from the zone yet.
func TestNewZoneLocIteratorStoresFields(t *testing.T) {
	ops := newLocIterTestOps(nil)
	it := NewZoneLocIterator(ops, 42, 0, 3200, 3300)
	if it.creationTick != 42 {
		t.Errorf("creationTick: got %d, want 42", it.creationTick)
	}
	if it.level != 0 {
		t.Errorf("level: got %d, want 0", it.level)
	}
	if it.x != 3200 {
		t.Errorf("x: got %d, want 3200", it.x)
	}
	if it.z != 3300 {
		t.Errorf("z: got %d, want 3300", it.z)
	}
	if it.started || it.done {
		t.Errorf("started=%v done=%v: want false, false before the first Next", it.started, it.done)
	}
	if it.zone != nil || len(ops.cursorCalls) != 0 {
		t.Error("the zone must not be opened before the first Next (a TS generator has not run yet)")
	}
}

// TestLocIteratorStaleAtSameTick pins the strict-greater-than semantics
// of TS ScriptIterators.ts:379 (currentTick > creationTick).
func TestLocIteratorStaleAtSameTick(t *testing.T) {
	it := NewZoneLocIterator(newLocIterTestOps(nil), 100, 0, 3200, 3300)
	if it.Stale(100) {
		t.Error("Stale(currentTick == creationTick): got true, want false")
	}
}

// TestLocIteratorStaleNextTick pins that any forward-tick advancement
// trips Stale().
func TestLocIteratorStaleNextTick(t *testing.T) {
	it := NewZoneLocIterator(newLocIterTestOps(nil), 100, 0, 3200, 3300)
	if !it.Stale(101) {
		t.Error("Stale(currentTick > creationTick): got false, want true")
	}
}

// TestLocIteratorYieldsAllZoneLocs pins that Next() drains the snapshot
// in slice order and exhausts cleanly.
func TestLocIteratorYieldsAllZoneLocs(t *testing.T) {
	loc1 := fakeActiveLoc{id: 100}
	loc2 := fakeActiveLoc{id: 101}
	loc3 := fakeActiveLoc{id: 102}
	ops := newLocIterTestOps([]ActiveLoc{loc1, loc2, loc3})
	it := NewZoneLocIterator(ops, 0, 0, 3200, 3300)

	got := []ActiveLoc{}
	for {
		loc, ok, _ := it.Next(noTick)
		if !ok {
			break
		}
		got = append(got, loc)
	}
	if len(got) != 3 {
		t.Fatalf("yield count: got %d, want 3", len(got))
	}
	if got[0].LocType() != 100 || got[1].LocType() != 101 || got[2].LocType() != 102 {
		t.Errorf("yield order: got [%d, %d, %d], want [100, 101, 102]",
			got[0].LocType(), got[1].LocType(), got[2].LocType())
	}
}

// TestLocIteratorEmptyZone pins that empty zones exhaust on first Next().
func TestLocIteratorEmptyZone(t *testing.T) {
	ops := newLocIterTestOps([]ActiveLoc{})
	it := NewZoneLocIterator(ops, 0, 0, 3200, 3300)
	if loc, ok, _ := it.Next(noTick); ok {
		t.Errorf("empty zone first Next: got (%v, true), want (nil, false)", loc)
	}
}

// TestLocIteratorExhaustionDoesNotClear pins TS NpcIterator parallel:
// after exhaustion subsequent Next() calls keep returning (nil, false)
// without panic. Iterator is NOT nilled (matches NPC family — see
// pkg/script/handlers_npc.go:769-771 doc comment).
func TestLocIteratorExhaustionDoesNotClear(t *testing.T) {
	loc1 := fakeActiveLoc{id: 100}
	ops := newLocIterTestOps([]ActiveLoc{loc1})
	it := NewZoneLocIterator(ops, 0, 0, 3200, 3300)

	// Drain.
	if _, ok, _ := it.Next(noTick); !ok {
		t.Fatal("first Next: expected hit")
	}
	if _, ok, _ := it.Next(noTick); ok {
		t.Fatal("second Next: expected exhaustion")
	}
	// Subsequent calls must continue to return (nil, false).
	for i := range 3 {
		if loc, ok, _ := it.Next(noTick); ok || loc != nil {
			t.Errorf("post-exhaustion Next #%d: got (%v, %v), want (nil, false)", i, loc, ok)
		}
	}
}

// TestLocIteratorNilOpsDegrades pins the NpcIterator.Next:238-240
// parallel: nil ops returns (nil, false) on first Next without panic.
func TestLocIteratorNilOpsDegrades(t *testing.T) {
	it := NewZoneLocIterator(nil, 0, 0, 3200, 3300)
	if loc, ok, _ := it.Next(noTick); ok || loc != nil {
		t.Errorf("nil ops first Next: got (%v, %v), want (nil, false)", loc, ok)
	}
}

// TestLocIteratorOpensZoneCursorOnce pins where LocIterator gets its locs:
// one LocOps.ZoneLocCursor for the iterator's own (level, x, z), opened on the
// first Next and walked from then on. (It used to pin a single
// AllLocsSafe(reverse=true) call — the snapshot the iterator no longer takes;
// rewritten. Order and validity are the cursor's job and are tested against
// the production one in modules/world.)
func TestLocIteratorOpensZoneCursorOnce(t *testing.T) {
	ops := newLocIterTestOps([]ActiveLoc{fakeActiveLoc{id: 100}, fakeActiveLoc{id: 101}})
	it := NewZoneLocIterator(ops, 0, 5, 3200, 3300)

	for {
		if _, ok, _ := it.Next(noTick); !ok {
			break
		}
	}
	it.Next(noTick)

	if got := len(ops.cursorCalls); got != 1 {
		t.Fatalf("ZoneLocCursor call count: got %d, want 1", got)
	}
	if call := ops.cursorCalls[0]; call != [3]int{5, 3200, 3300} {
		t.Errorf("ZoneLocCursor coords: got %v, want [5 3200 3300]", call)
	}
	if got := len(ops.allLocsSafeCalls); got != 0 {
		t.Errorf("AllLocsSafe call count: got %d, want 0 (no snapshot)", got)
	}
}
