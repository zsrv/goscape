package script

// ObjIterator is the script-VM iterator state for the OBJ_FIND iterator
// family (currently OBJ_FINDALLZONE only — single-mode like LocIterator,
// unlike NpcIterator's DISTANCE/ZONE/HuntAll). Mirrors TS ObjIterator at
// ScriptIterators.ts:329-349:
//
//	for (const Obj of World.gameMap.getZone(this.x, this.z, this.level).getAllObjsSafe(true)) {
//	    if (World.currentTick > this.tick) {
//	        throw new Error('[ObjIterator] tried to use an old iterator. Create a new iterator instead.');
//	    }
//	    yield Obj;
//	}
//
// It is a generator over the zone's LIVE obj list: the list is opened on the
// first Next and walked through a ZoneCursor, so an obj the script takes,
// deletes or drops between two obj_findnext calls is treated the way the TS
// linked-list walk treats it (see ZoneCursor and LinkListReverse). It used to
// copy the zone's valid objs on the first call and drain the copy.
//
// Lifetime: one tick, enforced the TS way — see ErrOldIterator.
//
// Ownership: held by ScriptState.objIterator. Nil = no active iterator.
type ObjIterator struct {
	creationTick int
	world        WorldVars
	level, x, z  int
	// zone is the live walk; nil until the first Next and again once done.
	zone    ZoneCursor[ActiveObj]
	started bool
	done    bool
}

// NewZoneObjIterator constructs a single-zone iterator for the zone
// containing (level, x, z). Mirrors TS ObjIterator constructor at
// ScriptIterators.ts:334-338. Nothing is read from the zone here; the
// constructor only stores center coords and tick.
func NewZoneObjIterator(world WorldVars, tick, level, x, z int) *ObjIterator {
	return &ObjIterator{
		creationTick: tick,
		world:        world,
		level:        level,
		x:            x,
		z:            z,
	}
}

// Stale reports whether the iterator was created in a prior tick. Mirrors TS
// strict-greater-than at ScriptIterators.ts:343 (World.currentTick >
// this.tick). Next applies it only when it has a next valid obj in hand; see
// ErrOldIterator.
func (it *ObjIterator) Stale(currentTick int) bool {
	return currentTick > it.creationTick
}

// Next returns the next valid obj of the zone, (nil, false, nil) when there
// are no more, or ErrOldIterator. now is World.currentTick at this call.
//
// Nil-world degrades to immediate exhaustion (test stub or pre-wiring).
func (it *ObjIterator) Next(now int) (ActiveObj, bool, error) {
	if it.done {
		return nil, false, nil
	}
	if !it.started {
		it.started = true
		if it.world == nil {
			it.done = true
			return nil, false, nil
		}
		it.zone = it.world.ZoneObjCursor(it.level, it.x, it.z)
	}
	obj, ok := it.zone.Next()
	if !ok {
		it.zone = nil
		it.done = true
		return nil, false, nil
	}
	if it.Stale(now) {
		it.Close()
		return nil, false, errOldIterator("ObjIterator")
	}
	return obj, true, nil
}

// Close finishes the iterator and releases its zone walk. Idempotent;
// nil-safe.
func (it *ObjIterator) Close() {
	if it == nil {
		return
	}
	it.done = true
	if it.zone != nil {
		it.zone.Close()
		it.zone = nil
	}
}
