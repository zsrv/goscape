package script

import (
	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/objtype"
)

// PlayerIteratorMode mirrors NpcIteratorMode but for the player iterator
// family. Currently only HuntAll mode has a script-VM consumer
// (HUNTNEXT, NAI-35-T5). Distance and Zone modes are deferred per
// NAI-35-D2 to avoid speculative dead-API.
type PlayerIteratorMode int

const (
	PlayerIteratorHuntAll PlayerIteratorMode = iota
)

// PlayerIterator is the script-VM iterator state for the player
// iterator family (HUNTALL only at NAI-35). Lifetime: single-tick.
// Created by HUNTALL (stored in the typed s.playerIterator); consumed by
// HUNTNEXT.
//
// Mirrors NpcIterator template (pkg/script/npc_iterator.go) closely:
// same lazy zone-walking shape, same Stale check, same exhaustion
// semantics. PlayerLookup.ZonePlayerCursor provides the live per-zone walk.
//
// Equivalence note (254 pin-advance 2e3bcf43): PlayerIterator is the Go
// equivalent of TS's PlayerHuntAllCommandIterator (ScriptIterators.ts:
// 174-230 @2e3bcf43 — the same scan the 244-era HuntIterator PLAYER branch
// performed). Both perform the same descending zone scan, same
// getAllPlayersSafe(true), same player-as-src LoS argument order. The
// 244-era untyped shared s.huntIterator is gone — TS restored the typed
// ScriptState.playerIterator field (ScriptState.ts:124 @2e3bcf43).
type PlayerIterator struct {
	mode          PlayerIteratorMode
	creationTick  int
	lookup        PlayerLookup
	lineValidator LineValidator

	level    int
	x, z     int
	distance int
	huntvis  int

	minZoneX, maxZoneX int
	minZoneZ, maxZoneZ int
	curZoneX, curZoneZ int
	started            bool

	// zone is the live walk over the player list of the zone at
	// (curZoneX, curZoneZ); nil between zones. See NpcIterator.
	zone ZoneCursor[ActivePlayer]
	done bool
}

// Stale reports whether the iterator was created in a prior tick (strictly
// greater, ScriptIterators.ts:208). Next applies it only when it has a next
// valid player in hand; see ErrOldIterator.
func (it *PlayerIterator) Stale(currentTick int) bool {
	return currentTick > it.creationTick
}

// passesFilter applies the per-player filter chain. HuntAll mode only:
// distance + huntvis (LoS/LoW). Distance and Zone modes are not yet
// implemented (NAI-35-D2). NAI-35-T3 NpcIterator analogue: per-mode
// branching is absent because PlayerIterator supports HuntAll exclusively.
func (it *PlayerIterator) passesFilter(p ActivePlayer) bool {
	if coordgrid.DistanceToSW(it.x, it.z, p.X(), p.Z()) > it.distance {
		return false
	}
	switch it.huntvis {
	case objtype.HuntVisOff:
		return true
	case objtype.HuntVisLineOfSight:
		if it.lineValidator == nil {
			return true
		}
		// TS-faithful: PlayerHuntAllCommandIterator passes player-as-src,
		// iterator-as-dest (ScriptIterators.ts:216) — REVERSE of NPC variant
		// at line 284. The TS asymmetry is intentional; RayCast direction
		// sensitivity (linevalidator.go:42-160) makes the swap observable.
		return it.lineValidator.HasLineOfSight(it.level, p.X(), p.Z(), it.x, it.z, 1, 1, 1, 0)
	case objtype.HuntVisLineOfWalk:
		if it.lineValidator == nil {
			return true
		}
		// TS-faithful: see HuntVisLineOfSight comment.
		return it.lineValidator.HasLineOfWalk(it.level, p.X(), p.Z(), it.x, it.z, 1, 1, 1, 0)
	}
	return true
}

// NewHuntAllPlayerIterator constructs a HuntAll-mode iterator. Mirrors
// NewHuntAllNpcIterator bounds-math (centerX = x>>3, radius = 1+distance/8,
// cursor at maxZone). NAI-35-T4.
func NewHuntAllPlayerIterator(lookup PlayerLookup, lv LineValidator, tick, level, x, z, distance, huntvis int) *PlayerIterator {
	centerX := x >> 3
	centerZ := z >> 3
	radius := 1 + distance/8
	return &PlayerIterator{
		mode:          PlayerIteratorHuntAll,
		creationTick:  tick,
		lookup:        lookup,
		lineValidator: lv,
		level:         level,
		x:             x,
		z:             z,
		distance:      distance,
		huntvis:       huntvis,
		minZoneX:      centerX - radius,
		maxZoneX:      centerX + radius,
		minZoneZ:      centerZ - radius,
		maxZoneZ:      centerZ + radius,
		curZoneX:      centerX + radius,
		curZoneZ:      centerZ + radius,
	}
}

// Next resumes the scan and returns the next matching player, (nil, false,
// nil) when there are no more, or ErrOldIterator. now is World.currentTick at
// this call. Mirrors one next() of TS PlayerHuntAllCommandIterator.generator
// (ScriptIterators.ts:201-228): zones x descending then z descending, each
// zone's players walked live through getAllPlayersSafe(true), the tick check
// first and the distance / visibility filters after it.
func (it *PlayerIterator) Next(now int) (ActivePlayer, bool, error) {
	if it.done || it.lookup == nil {
		return nil, false, nil
	}
	for {
		if it.zone == nil {
			if !it.advanceZone() {
				it.done = true
				return nil, false, nil
			}
			it.zone = it.lookup.ZonePlayerCursor(it.level, it.curZoneX*8, it.curZoneZ*8)
		}
		p, ok := it.zone.Next()
		if !ok {
			it.zone = nil
			continue
		}
		if it.Stale(now) {
			it.Close()
			return nil, false, errOldIterator("HuntIterator") // PlayerHuntAllCommandIterator, ScriptIterators.ts:209 @1d25566c
		}
		if it.passesFilter(p) {
			return p, true, nil
		}
	}
}

// Close finishes the iterator and releases its open zone walk. Idempotent;
// nil-safe.
func (it *PlayerIterator) Close() {
	if it == nil {
		return
	}
	it.done = true
	if it.zone != nil {
		it.zone.Close()
		it.zone = nil
	}
}

// advanceZone walks outer-X-desc / inner-Z-desc per the NpcIterator
// reference impl. Returns false on exhaustion.
func (it *PlayerIterator) advanceZone() bool {
	if !it.started {
		it.started = true
		return true
	}
	it.curZoneZ--
	if it.curZoneZ < it.minZoneZ {
		it.curZoneZ = it.maxZoneZ
		it.curZoneX--
		if it.curZoneX < it.minZoneX {
			return false
		}
	}
	return true
}
