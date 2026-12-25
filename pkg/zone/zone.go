package zone

import (
	"iter"
	"slices"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/rsbuf"
)

// PlayerLike is the minimum surface Zone needs from a player-like entity.
// Defined here (rather than imported from modules/world) to avoid a cyclic
// import — modules/world imports pkg/zone, not the reverse.
//
// Mirrors TS Player's role inside Zone.enter / Zone.leave at Zone.ts:80-83
// (only IsValid + identity are needed; richer accessors stay in modules/world).
type PlayerLike interface {
	IsValid() bool
	Slot() int
}

// NpcLike is the minimum surface Zone needs from an npc-like entity.
// Same cyclic-import rationale as PlayerLike.
//
// Mirrors TS Npc's role inside Zone.enter / Zone.leave at Zone.ts:84-87.
type NpcLike interface {
	IsValid() bool
	Nid() int
}

// Zone is an 8×8 tile region of the world. It owns the active dynamic
// entities inside the region, a per-tick event queue, and a composed
// shared buffer of every Enclosed event (built by ComputeShared).
//
// All state except Locs and Objs is per-tick; Reset clears it between ticks.
// Locs and Objs persist until the entities are explicitly removed.
type Zone struct {
	Index       int
	X, Z, Level int // X and Z in zone units (tile >> 3)

	Locs []*entity.Loc
	Objs []*entity.Obj

	events       []ZoneEvent
	entityEvents map[*entity.NonPathing][]int // entity pointer → indexes into events

	shared []byte

	// PathingEntity subscription lists. Per TS Zone.ts:47-48, players and
	// npcs are tracked separately. Reset does NOT clear these — subscription
	// persists across ticks until LeaveX is called explicitly.
	players DoublyLinkList[PlayerLike]
	npcs    DoublyLinkList[NpcLike]
}

// New constructs a zone for the given packed index and (level, zoneX, zoneZ).
// Callers typically reach Zones through ZoneMap.Get rather than calling this.
func New(index, level, x, z int) *Zone {
	return &Zone{
		Index:        index,
		X:            x,
		Z:            z,
		Level:        level,
		entityEvents: make(map[*entity.NonPathing][]int),
	}
}

// Reset clears per-tick state: events, entityEvents, shared. Called from
// processCleanup at the end of each tick. Locs and Objs persist. The
// players/npcs subscription lists also persist — they are managed via
// EnterX/LeaveX, not per-tick (mirrors TS Zone.reset at Zone.ts:197-201).
func (z *Zone) Reset() {
	z.events = z.events[:0]
	clear(z.entityEvents)
	z.shared = nil
}

// Shared returns the composed Enclosed-event buffer for the current tick,
// or nil if ComputeShared hasn't been called or no Enclosed events exist.
func (z *Zone) Shared() []byte { return z.shared }

// Events returns the per-tick event queue (read-only view; callers that
// need per-player Follows iteration read from this slice directly).
func (z *Zone) Events() []ZoneEvent { return z.events }

// HasEvents is TS `this.events.size !== 0` (Zone.ts:208 @1d25566c): whether
// any event queued this tick is still standing. TS deletes an entity's
// events from the set when the entity is removed (clearQueuedEvents);
// goscape tombstones them in place, so the tombstones do not count.
func (z *Zone) HasEvents() bool {
	for i := range z.events {
		if z.events[i].Bytes != nil {
			return true
		}
	}
	return false
}

// ComputeShared concatenates the Bytes of every non-tombstoned Enclosed
// event into z.shared. Must be called once per tick before any per-player
// delivery pass. Safe on a zone with zero Enclosed events — sets shared
// to nil.
func (z *Zone) ComputeShared() {
	// First pass: compute total size to size the buffer exactly once.
	total := 0
	for i := range z.events {
		e := &z.events[i]
		if e.Type != ZoneEventEnclosed || e.Bytes == nil {
			continue
		}
		total += len(e.Bytes)
	}
	if total == 0 {
		z.shared = nil
		return
	}
	buf := make([]byte, 0, total)
	for i := range z.events {
		e := &z.events[i]
		if e.Type != ZoneEventEnclosed || e.Bytes == nil {
			continue
		}
		buf = append(buf, e.Bytes...)
	}
	z.shared = buf
}

// queueEvent appends an event and records its index under np so
// clearQueuedEvents can purge it if the entity is removed this same tick.
func (z *Zone) queueEvent(np *entity.NonPathing, e ZoneEvent) {
	idx := len(z.events)
	z.events = append(z.events, e)
	if np != nil {
		z.entityEvents[np] = append(z.entityEvents[np], idx)
	}
}

// UpdatedThisTick reports whether this tick already queued an obj event that
// makes the obj's state ambiguous for the viewer, in which case a full-zone
// refresh must skip it and let the queued event speak instead. viewerHash64
// is the viewer's hash64 (TS `player.hash64`), the key ReceiverID holds.
//
// Ports TS Zone.updatedThisTick (Zone.ts:124-146 @1d25566c). Engine-TS
// 8139461a introduced it to replace a plain `obj.lastLifecycleTick ===
// currentTick` test, which was too coarse: an obj added and removed within the
// same tick, or one whose add targeted a different player, was misjudged
// because the lifecycle tick says only "something happened", not what or to
// whom.
//
// The three arms, and note the deliberate polarity flip on the last one:
//
//	ObjDel                                    -> always ambiguous
//	ObjAdd    to everyone, or to this viewer  -> ambiguous
//	ObjReveal to anyone OTHER than this viewer -> ambiguous
//
// The event kind is read from Bytes[0]: encodeNested writes the rsbuf zone
// opcode as the first byte of every queued event. Tombstoned events (nil
// Bytes, from clearQueuedEvents) are skipped.
func (z *Zone) UpdatedThisTick(obj *entity.Obj, viewerHash64 int) bool {
	if obj == nil {
		return false
	}
	idxs, ok := z.entityEvents[&obj.NonPathing]
	if !ok {
		return false
	}

	for _, idx := range idxs {
		e := z.events[idx]
		if len(e.Bytes) == 0 {
			continue
		}
		switch e.Bytes[0] {
		case rsbuf.ZoneOpObjDel:
			return true
		case rsbuf.ZoneOpObjAdd:
			if e.ReceiverID == PublicReceiver || e.ReceiverID == viewerHash64 {
				return true
			}
		case rsbuf.ZoneOpObjReveal:
			if e.ReceiverID != viewerHash64 {
				return true
			}
		}
	}
	return false
}

// clearQueuedEvents tombstones every event indexed by np. ComputeShared
// skips tombstones. Per-player Follows iteration must also skip nil-Bytes.
func (z *Zone) clearQueuedEvents(np *entity.NonPathing) {
	for _, idx := range z.entityEvents[np] {
		z.events[idx].Bytes = nil
	}
	delete(z.entityEvents, np)
}

// encodeNested builds [opcode, ...payload] by calling the rsbuf encoder
// into a fresh Packet. Returns a newly-owned byte slice.
func encodeNested(opcode byte, fn func(*packet.Packet)) []byte {
	buf := packet.NewPacket(nil)
	buf.P1(opcode)
	fn(buf)
	return append([]byte(nil), buf.Data...)
}

// ---- a mapsquare that changed under a running world ----

// StaticLocs returns the locs of the zone that come from the map, whether they
// are in the world at the moment or not. TS Zone.getStaticLocs (Zone.ts:240-248
// @fba2f4a3).
func (z *Zone) StaticLocs() []*entity.Loc {
	var locs []*entity.Loc
	for _, loc := range z.Locs {
		if loc.Lifecycle == entity.LifecycleRespawn {
			locs = append(locs, loc)
		}
	}
	return locs
}

// RemoveStaticLoc takes a loc of the map out of the zone for good. No event is
// queued: the players who saw it are about to be logged out for the new map.
// TS Zone.removeStaticLoc.
func (z *Zone) RemoveStaticLoc(loc *entity.Loc, currentTick int) {
	z.clearQueuedEvents(&loc.NonPathing)
	z.locsUnlink(loc)
	loc.IsActive = false
	loc.SetLifeCycle(-1, currentTick, nil)
}

// StaticObj finds a ground obj of the map, or nil. TS Zone.getStaticObj.
func (z *Zone) StaticObj(x, zCoord, typ, count int) *entity.Obj {
	for _, obj := range z.Objs {
		if obj.Lifecycle == entity.LifecycleRespawn && obj.X == x && obj.Z == zCoord && obj.Type == typ && obj.Count == count {
			return obj
		}
	}
	return nil
}

// RevealStaticObj shows the players in the zone an obj that AddStaticObj has
// just put there. TS Zone.revealStaticObj.
func (z *Zone) RevealStaticObj(obj *entity.Obj) {
	coord := coordgrid.PackZoneCoord(obj.X, obj.Z)
	z.queueEvent(&obj.NonPathing, ZoneEvent{
		Type:       ZoneEventEnclosed,
		ReceiverID: PublicReceiver,
		Bytes: encodeNested(rsbuf.ZoneOpObjAdd, func(buf *packet.Packet) {
			rsbuf.EncodeObjAdd(buf, coord, obj.Type, obj.Count)
		}),
	})
}

// RemoveStaticObj takes an obj of the map out of the zone for good, and off
// the players' screens if it is there now. TS Zone.removeStaticObj.
func (z *Zone) RemoveStaticObj(obj *entity.Obj, currentTick int) {
	z.clearQueuedEvents(&obj.NonPathing)
	if obj.IsActive {
		coord := coordgrid.PackZoneCoord(obj.X, obj.Z)
		z.queueEvent(&obj.NonPathing, ZoneEvent{
			Type:       ZoneEventEnclosed,
			ReceiverID: PublicReceiver,
			Bytes: encodeNested(rsbuf.ZoneOpObjDel, func(buf *packet.Packet) {
				rsbuf.EncodeObjDel(buf, coord, obj.Type)
			}),
		})
	}
	if i := slices.Index(z.Objs, obj); i >= 0 {
		z.Objs = slices.Delete(z.Objs, i, i+1)
	}
	obj.IsActive = false
	obj.SetLifeCycle(-1, currentTick, nil)
}

// ---- loc mutations ----

// AddStaticLoc appends a static (LifecycleRespawn) loc to z.Locs WITHOUT
// queuing a zone event. Statics are delivered to clients via the mapsquare
// download (sub-spec 5b), not via zone events. Called once per loc during
// world init.
func (z *Zone) AddStaticLoc(loc *entity.Loc) {
	// A plain append: world init adds each static loc once, and there are
	// too many of them to search the list for every one.
	z.Locs = append(z.Locs, loc)
	loc.IsActive = true
}

// locsUnlink takes loc out of z.Locs, keeping the order of the rest; it
// does nothing if loc is not there. TS `loc.unlink()` (Linkable.ts:6-15).
func (z *Zone) locsUnlink(loc *entity.Loc) {
	if i := slices.Index(z.Locs, loc); i >= 0 {
		z.Locs = append(z.Locs[:i], z.Locs[i+1:]...)
	}
}

// locsAddTail puts loc at the end of z.Locs, moving it there if it is
// already in the list. TS `this.locs.addTail(loc)`: LinkList.addTail
// unlinks a node that is linked before appending it (LinkList.ts:13-23).
//
// The order of z.Locs is the order TS's linked list has, and it shows: a
// zone replay sends locs in it (Zone.ts:174), and a lookup by tile and
// type returns the first match (Zone.ts:283-290).
func (z *Zone) locsAddTail(loc *entity.Loc) {
	z.locsUnlink(loc)
	z.Locs = append(z.Locs, loc)
}

// AddLoc activates a loc and queues a LOC_ADD_CHANGE Enclosed event. For
// dynamic (Despawn-lifecycle) locs the pointer is appended to z.Locs so
// the full-follows replay in 4b-4 can iterate active dynamics.
//
// zone-sub-1: TS Zone.addLoc (Zone.ts:225) calls `loc.revert()` before
// the queueEvent — TS Loc.revert (Loc.ts:50-52) restores
// `currentInfo = baseInfo`, so the LocAddChange emits the BASE
// type/shape/angle (Loc.ts getters read currentInfo). Mirror that
// ordering: Despawn-append → Revert → IsActive=true → encode → queue.
// goscape previously captured the encoded bytes from the (possibly
// mutated) CurrentInfo before any state change and never called
// Revert(), so a Loc that had been mutated by Change() retained the
// changed render fields through AddLoc and emitted the changed values.
func (z *Zone) AddLoc(loc *entity.Loc) {
	coord := coordgrid.PackZoneCoord(loc.X, loc.Z)
	if loc.Lifecycle == entity.LifecycleDespawn {
		z.locsAddTail(loc)
	}
	loc.Revert()
	loc.IsActive = true
	bytes := encodeNested(rsbuf.ZoneOpLocAddChange, func(buf *packet.Packet) {
		rsbuf.EncodeLocAddChange(buf, coord, loc.Shape(), loc.Angle(), loc.Type())
	})
	z.queueEvent(&loc.NonPathing, ZoneEvent{
		Type:       ZoneEventEnclosed,
		ReceiverID: PublicReceiver,
		Bytes:      bytes,
	})
}

// ChangeLoc emits a LOC_ADD_CHANGE for a loc whose type/shape/angle
// changed, marks it active, and moves it to the end of z.Locs. TS
// Zone.changeLoc (Zone.ts:254-264 @1d25566c):
//
//	loc.isActive = true;
//	// Move the Loc to the end of the list
//	loc.unlink();
//	this.locs.addTail(loc);
//
// As in TS, a loc that is not in the list ends up in it.
func (z *Zone) ChangeLoc(loc *entity.Loc) {
	loc.IsActive = true
	z.locsAddTail(loc)
	coord := coordgrid.PackZoneCoord(loc.X, loc.Z)
	bytes := encodeNested(rsbuf.ZoneOpLocAddChange, func(buf *packet.Packet) {
		rsbuf.EncodeLocAddChange(buf, coord, loc.Shape(), loc.Angle(), loc.Type())
	})
	z.queueEvent(&loc.NonPathing, ZoneEvent{
		Type:       ZoneEventEnclosed,
		ReceiverID: PublicReceiver,
		Bytes:      bytes,
	})
}

// RemoveLoc takes a loc out of z.Locs, tombstones its pending events, and
// queues a LOC_DEL Enclosed event. A static (Respawn) loc stays in the
// zone, inactive, but goes to the end of the list. TS Zone.removeLoc
// (Zone.ts:266-281 @1d25566c):
//
//	loc.unlink();
//	// If it's a static loc, re-append it to the end of the list
//	if (loc.lifecycle === EntityLifeCycle.RESPAWN) {
//	    this.locs.addTail(loc);
//	} else {
//	    this.locsCount--;
//	}
func (z *Zone) RemoveLoc(loc *entity.Loc) {
	coord := coordgrid.PackZoneCoord(loc.X, loc.Z)
	z.locsUnlink(loc)
	if loc.Lifecycle == entity.LifecycleRespawn {
		z.Locs = append(z.Locs, loc)
	}
	z.clearQueuedEvents(&loc.NonPathing)
	loc.IsActive = false
	bytes := encodeNested(rsbuf.ZoneOpLocDel, func(buf *packet.Packet) {
		rsbuf.EncodeLocDel(buf, coord, loc.Shape(), loc.Angle())
	})
	z.queueEvent(&loc.NonPathing, ZoneEvent{
		Type:       ZoneEventEnclosed,
		ReceiverID: PublicReceiver,
		Bytes:      bytes,
	})
}

// AnimLoc queues a LOC_ANIM event. Does not modify Locs.
func (z *Zone) AnimLoc(loc *entity.Loc, seq int) {
	coord := coordgrid.PackZoneCoord(loc.X, loc.Z)
	bytes := encodeNested(rsbuf.ZoneOpLocAnim, func(buf *packet.Packet) {
		rsbuf.EncodeLocAnim(buf, coord, loc.Shape(), loc.Angle(), seq)
	})
	z.queueEvent(&loc.NonPathing, ZoneEvent{
		Type:       ZoneEventEnclosed,
		ReceiverID: PublicReceiver,
		Bytes:      bytes,
	})
}

// MergeLoc queues a LOC_MERGE event. east/south/west/north are absolute
// tile coordinates; the encoder stores deltas relative to srcX/srcZ.
func (z *Zone) MergeLoc(
	loc *entity.Loc,
	playerSlot, startCycle, endCycle int,
	east, south, west, north int,
) {
	coord := coordgrid.PackZoneCoord(loc.X, loc.Z)
	bytes := encodeNested(rsbuf.ZoneOpLocMerge, func(buf *packet.Packet) {
		rsbuf.EncodeLocMerge(buf, coord,
			loc.Shape(), loc.Angle(), loc.Type(),
			startCycle, endCycle, playerSlot,
			east-loc.X, south-loc.Z, west-loc.X, north-loc.Z)
	})
	z.queueEvent(&loc.NonPathing, ZoneEvent{
		Type:       ZoneEventEnclosed,
		ReceiverID: PublicReceiver,
		Bytes:      bytes,
	})
}

// ---- obj mutations ----

// AddStaticObj appends a static (LifecycleRespawn) obj to z.Objs WITHOUT
// queuing a zone event. Statics are delivered to clients via the
// FullFollows replay on zone entry (modules/world/player_zone.go:42-58),
// not via Enclosed/Follows events. Called once per obj during world init.
// Mirrors LostCityRS/Engine-TS/src/engine/zone/Zone.ts:211-215. NAI-151.
func (z *Zone) AddStaticObj(obj *entity.Obj) {
	z.Objs = append(z.Objs, obj)
	obj.IsActive = true
}

// MaxObjs is the per-zone obj cap. Mirrors TS Zone.OBJS = (SIZE<<1)+1 with
// SIZE = 8*8 (Zone.ts:38-39) → 129. When a despawn obj is added to a full
// zone the oldest despawn obj is evicted first; that eviction lives in
// Server.AddObj (the world layer, which owns obj removal / respawn).
const MaxObjs = ((8 * 8) << 1) + 1

// TotalObjs returns the number of objs currently tracked in the zone (static
// respawn + dynamic despawn). Mirrors TS Zone.totalObjs.
func (z *Zone) TotalObjs() int { return len(z.Objs) }

// FirstDespawnObj returns the oldest despawn-lifecycle obj in the zone, or nil
// if none. z.Objs is append-ordered (oldest first), matching TS
// Zone.getAllObjsUnsafe head→tail iteration for cap eviction.
func (z *Zone) FirstDespawnObj() *entity.Obj {
	for _, o := range z.Objs {
		if o.Lifecycle == entity.LifecycleDespawn {
			return o
		}
	}
	return nil
}

// AddObj appends a dynamic obj to z.Objs and queues an OBJ_ADD event.
// Enclosed if receiverID == PublicReceiver; Follows otherwise, addressed to
// the hash64 in receiverID. The per-zone obj cap (MaxObjs) is enforced by
// the caller (Server.AddObj) before this.
func (z *Zone) AddObj(obj *entity.Obj, receiverID int, dropperAccountID int64) {
	// Unconditional assignment is correct today: all respawn-lifecycle
	// callers pass dropperAccountID=0 because respawn objs are engine-
	// spawned (no human dropper). If a future change ever re-adds a
	// player-dropped obj via the respawn path, this would silently lose
	// the dropper id — guard at that point.
	obj.SetDropperAccountID(dropperAccountID)
	coord := coordgrid.PackZoneCoord(obj.X, obj.Z)
	if obj.Lifecycle == entity.LifecycleDespawn {
		z.Objs = append(z.Objs, obj)
	}
	obj.IsActive = true
	bytes := encodeNested(rsbuf.ZoneOpObjAdd, func(buf *packet.Packet) {
		rsbuf.EncodeObjAdd(buf, coord, obj.Type, obj.Count)
	})
	evType := ZoneEventEnclosed
	if receiverID != PublicReceiver {
		evType = ZoneEventFollows
	}
	z.queueEvent(&obj.NonPathing, ZoneEvent{
		Type:       evType,
		ReceiverID: receiverID,
		Bytes:      bytes,
	})
}

// ChangeObj updates obj.Count + LastChange and queues a FOLLOWS OBJ_COUNT
// event routed to the obj's current receiver.
func (z *Zone) ChangeObj(obj *entity.Obj, oldCount, newCount, currentTick int) {
	obj.Count = newCount
	obj.LastChange = currentTick
	coord := coordgrid.PackZoneCoord(obj.X, obj.Z)
	bytes := encodeNested(rsbuf.ZoneOpObjCount, func(buf *packet.Packet) {
		rsbuf.EncodeObjCount(buf, coord, obj.Type, oldCount, newCount)
	})
	z.queueEvent(&obj.NonPathing, ZoneEvent{
		Type:       ZoneEventFollows,
		ReceiverID: obj.ReceiverID,
		Bytes:      bytes,
	})
}

// RemoveObj removes a dynamic obj from z.Objs, tombstones pending events,
// and queues an OBJ_DEL event — unless this same tick already transitioned
// the obj's lifecycle (matches TS's lastLifecycleTick === currentTick check).
func (z *Zone) RemoveObj(obj *entity.Obj, currentTick int) {
	coord := coordgrid.PackZoneCoord(obj.X, obj.Z)
	if obj.Lifecycle == entity.LifecycleDespawn {
		for i, o := range z.Objs {
			if o == obj {
				z.Objs = append(z.Objs[:i], z.Objs[i+1:]...)
				break
			}
		}
	}
	obj.IsActive = false
	z.clearQueuedEvents(&obj.NonPathing)
	if obj.LastLifecycleTick == currentTick {
		return
	}
	bytes := encodeNested(rsbuf.ZoneOpObjDel, func(buf *packet.Packet) {
		rsbuf.EncodeObjDel(buf, coord, obj.Type)
	})
	evType := ZoneEventEnclosed
	receiver := PublicReceiver
	if obj.Lifecycle == entity.LifecycleDespawn && obj.ReceiverID != PublicReceiver {
		evType = ZoneEventFollows
		receiver = obj.ReceiverID
	}
	z.queueEvent(&obj.NonPathing, ZoneEvent{
		Type:       evType,
		ReceiverID: receiver,
		Bytes:      bytes,
	})
}

// RevealObj transitions a private drop to public and queues an ENCLOSED
// OBJ_REVEAL event. The tradeable/members gate from TS Zone.revealObj
// (Zone.ts:309-312) lives at the caller (*Server).RevealObj (M9), which has
// ObjType-config and world-members access; this low-level method assumes the
// reveal has already been authorized.
//
// The event is queued with the obj's ORIGINAL receiver, as TS does
// (Zone.ts:339-346 @1d25566c):
//
//	const initialReceiver = obj.receiver64;
//	obj.receiver64 = Obj.NO_RECEIVER;
//	...
//	this.queueEvent(obj, new ZoneEvent(ZoneEventType.ENCLOSED, initialReceiver, new ObjReveal(...)));
//
// Being ENCLOSED it still reaches everyone through the shared buffer; the
// receiver only matters to UpdatedThisTick, which decides whether a player
// who ENTERS the zone on this tick is also sent the obj by the full replay
// (`ObjReveal && event.receiver64 !== player.hash64` → skip the replay,
// Zone.ts:141-143). The client ignores an OBJ_REVEAL addressed to its own
// slot — it already has the obj — so the original receiver must get it
// from the replay instead, and with their hash64 on the event they do.
// goscape queued the event as public, so the replay skipped the obj for
// EVERY newcomer: an owner who walked into the zone on the tick their drop
// went public saw nothing there.
func (z *Zone) RevealObj(obj *entity.Obj, receiverSlot int) {
	initialReceiver := obj.ReceiverID
	obj.ReceiverID = PublicReceiver
	obj.Reveal = -1
	obj.LastChange = -1
	coord := coordgrid.PackZoneCoord(obj.X, obj.Z)
	bytes := encodeNested(rsbuf.ZoneOpObjReveal, func(buf *packet.Packet) {
		rsbuf.EncodeObjReveal(buf, coord, obj.Type, obj.Count, receiverSlot)
	})
	z.queueEvent(&obj.NonPathing, ZoneEvent{
		Type:       ZoneEventEnclosed,
		ReceiverID: initialReceiver,
		Bytes:      bytes,
	})
}

// ---- non-entity events ----

// AnimMap queues a MAP_ANIM event at (x, zCoord).
func (z *Zone) AnimMap(x, zCoord, spotanim, height, delay int) {
	coord := coordgrid.PackZoneCoord(x, zCoord)
	bytes := encodeNested(rsbuf.ZoneOpMapAnim, func(buf *packet.Packet) {
		rsbuf.EncodeMapAnim(buf, coord, spotanim, height, delay)
	})
	z.queueEvent(nil, ZoneEvent{
		Type:       ZoneEventEnclosed,
		ReceiverID: PublicReceiver,
		Bytes:      bytes,
	})
}

// MapProjAnim queues a MAP_PROJANIM event for a projectile traveling
// (srcX, srcZ) → (dstX, dstZ).
func (z *Zone) MapProjAnim(
	srcX, srcZ, dstX, dstZ int,
	target, spotanim, srcHeight, dstHeight int,
	startDelay, endDelay, peak, arc int,
) {
	coord := coordgrid.PackZoneCoord(srcX, srcZ)
	bytes := encodeNested(rsbuf.ZoneOpMapProjAnim, func(buf *packet.Packet) {
		rsbuf.EncodeMapProjAnim(buf, coord,
			dstX-srcX, dstZ-srcZ,
			target, spotanim,
			srcHeight, dstHeight,
			startDelay, endDelay,
			peak, arc)
	})
	z.queueEvent(nil, ZoneEvent{
		Type:       ZoneEventEnclosed,
		ReceiverID: PublicReceiver,
		Bytes:      bytes,
	})
}

// ---- PathingEntity subscription (NAI-28) ----

// EnterPlayer adds p to z.players and returns the *Element for caller storage.
// If z's player count transitions 0→1, grid.Flag(z.X, z.Z) fires.
//
// Mirrors TS Zone.enter Player branch at Zone.ts:80-83.
func (z *Zone) EnterPlayer(p PlayerLike, grid *ZoneGrid) *Element[PlayerLike] {
	wasEmpty := z.players.Size() == 0
	e := z.players.AddTail(p)
	if wasEmpty && grid != nil {
		grid.Flag(z.X, z.Z)
	}
	return e
}

// LeavePlayer removes the element from z.players. If z's player count
// transitions 1→0, grid.Unflag(z.X, z.Z) fires. Caller must null its
// stored *Element after this call.
//
// Mirrors TS Zone.leave Player branch at Zone.ts:90-96.
func (z *Zone) LeavePlayer(p PlayerLike, e *Element[PlayerLike], grid *ZoneGrid) {
	if e == nil {
		return
	}
	e.Unlink()
	if z.players.Size() == 0 && grid != nil {
		grid.Unflag(z.X, z.Z)
	}
}

// EnterNpc adds n to z.npcs and returns the *Element for caller storage.
// NPC entries do NOT touch the grid (only player entries do).
//
// Mirrors TS Zone.enter Npc branch at Zone.ts:84-87.
func (z *Zone) EnterNpc(n NpcLike) *Element[NpcLike] {
	return z.npcs.AddTail(n)
}

// LeaveNpc removes the element from z.npcs.
//
// Mirrors TS Zone.leave Npc branch at Zone.ts:97-99.
func (z *Zone) LeaveNpc(n NpcLike, e *Element[NpcLike]) {
	if e == nil {
		return
	}
	e.Unlink()
}

// PlayersSafe yields players that pass IsValid(). reverse=true iterates
// in reverse insertion order. Mirrors TS Zone.getAllPlayersSafe at Zone.ts:387-393.
func (z *Zone) PlayersSafe(reverse bool) iter.Seq[PlayerLike] {
	return func(yield func(PlayerLike) bool) {
		for p := range z.players.All(reverse) {
			if !p.IsValid() {
				continue
			}
			if !yield(p) {
				return
			}
		}
	}
}

// NpcsSafe yields npcs that pass IsValid(). Mirrors TS Zone.getAllNpcsSafe
// at Zone.ts:399-405.
func (z *Zone) NpcsSafe(reverse bool) iter.Seq[NpcLike] {
	return func(yield func(NpcLike) bool) {
		for n := range z.npcs.All(reverse) {
			if !n.IsValid() {
				continue
			}
			if !yield(n) {
				return
			}
		}
	}
}

// PlayersCount returns the number of players currently subscribed.
// Mirrors TS Zone.playersCount field at Zone.ts:51.
func (z *Zone) PlayersCount() int { return z.players.Size() }

// NpcsCount returns the number of npcs currently subscribed.
// Mirrors TS Zone.npcsCount field at Zone.ts:52.
func (z *Zone) NpcsCount() int { return z.npcs.Size() }
