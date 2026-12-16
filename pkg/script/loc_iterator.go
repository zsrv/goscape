package script

// LocIterator is the script-VM iterator state for the LOC_FIND iterator
// family (currently LOC_FINDALLZONE only — the LOC iterator family is
// single-mode, unlike NpcIterator's DISTANCE/ZONE/HuntAll). Mirrors TS
// LocIterator at ScriptIterators.ts:307-327:
//
//	for (const loc of World.gameMap.getZone(this.x, this.z, this.level).getAllLocsSafe(true)) {
//	    if (World.currentTick > this.tick) {
//	        throw new Error('[LocIterator] tried to use an old iterator. Create a new iterator instead.');
//	    }
//	    yield loc;
//	}
//
// It is a generator over the zone's LIVE loc list: the list is opened on the
// first Next and walked through a ZoneCursor, so a loc the script removes,
// changes or adds between two loc_findnext calls is treated the way the TS
// linked-list walk treats it (see ZoneCursor and LinkListReverse). It used to
// copy the zone's valid locs on the first call and drain the copy.
//
// Lifetime: one tick, enforced the TS way — see ErrOldIterator.
//
// Ownership: held by ScriptState.locIterator. Nil = no active iterator.
type LocIterator struct {
	creationTick int
	ops          LocOps
	level, x, z  int
	// zone is the live walk; nil until the first Next and again once done.
	zone    ZoneCursor[ActiveLoc]
	started bool
	done    bool
}

// NewZoneLocIterator constructs a single-zone iterator for the zone
// containing (level, x, z). Mirrors TS LocIterator constructor at
// ScriptIterators.ts:312-316. Nothing is read from the zone here; the
// constructor only stores center coords and tick.
func NewZoneLocIterator(ops LocOps, tick, level, x, z int) *LocIterator {
	return &LocIterator{
		creationTick: tick,
		ops:          ops,
		level:        level,
		x:            x,
		z:            z,
	}
}

// Stale reports whether the iterator was created in a prior tick. Mirrors TS
// strict-greater-than at ScriptIterators.ts:321 (World.currentTick >
// this.tick). Next applies it only when it has a next valid loc in hand; see
// ErrOldIterator.
func (it *LocIterator) Stale(currentTick int) bool {
	return currentTick > it.creationTick
}

// Next returns the next valid loc of the zone, (nil, false, nil) when there
// are no more, or ErrOldIterator. now is World.currentTick at this call.
//
// Nil-ops degrades to immediate exhaustion (test stub or pre-wiring).
func (it *LocIterator) Next(now int) (ActiveLoc, bool, error) {
	if it.done {
		return nil, false, nil
	}
	if !it.started {
		it.started = true
		if it.ops == nil {
			it.done = true
			return nil, false, nil
		}
		it.zone = it.ops.ZoneLocCursor(it.level, it.x, it.z)
	}
	loc, ok := it.zone.Next()
	if !ok {
		it.zone = nil
		it.done = true
		return nil, false, nil
	}
	if it.Stale(now) {
		it.Close()
		return nil, false, errOldIterator("LocIterator")
	}
	return loc, true, nil
}

// Close finishes the iterator and releases its zone walk. Idempotent;
// nil-safe.
func (it *LocIterator) Close() {
	if it == nil {
		return
	}
	it.done = true
	if it.zone != nil {
		it.zone.Close()
		it.zone = nil
	}
}
